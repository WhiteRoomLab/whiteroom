package publish

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"sync"
	"time"

	"github.com/WhiteRoomLab/whiteroom/internal/audit"
	"github.com/WhiteRoomLab/whiteroom/internal/build"
	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/edit"
	"github.com/WhiteRoomLab/whiteroom/internal/store"
	"github.com/WhiteRoomLab/whiteroom/internal/theme"
)

// Reason is why a Request was made.
type Reason string

const (
	ReasonStart     Reason = "start"     // the Publisher has started
	ReasonOperation Reason = "operation" // an operation of the Editor, whose result the Request has
	ReasonRebuild   Reason = "rebuild"   // Rebuild
	ReasonResume    Reason = "resume"    // Resume
)

// ErrRollbackRunning is the error of a Rollback that finds another one running.
var ErrRollbackRunning = errors.New("another rollback is running")

// Options are the options of New.
type Options struct {
	Store  *store.Store     // the store to publish, which the Publisher does not close
	Schema content.SiteFile // the schema file of the site, named as in a site directory (site/schema.yaml)
	Theme  fs.FS            // the files of the theme, which every build reads again
	// Out, CacheDir, Memory, Workers and URL are those of build.Options. URL is also the Editor's (Editor.SetURL), and New
	// checks it.
	Out, CacheDir string
	Memory        int64
	Workers       int
	URL           string
	Now           func() time.Time // the clock of the Publisher and of its Editor, for several goroutines; nil is time.Now
	// Retry is the wait before a scheduled publish that has failed is tried again; 0 is one minute.
	Retry time.Duration
	// OnRecordError is called, from any goroutine, with the action and the error of a record that stands alone and cannot be
	// written: that of a build, and the second of a Rollback that has failed. The build or the Rollback is as it would be
	// with the record. Nil drops them.
	OnRecordError func(audit.Action, error)
}

// Request asks for a build.
type Request struct {
	At     time.Time   // when it was made
	Reason Reason      // why it was made
	Result edit.Result // of the operation, if the reason is ReasonOperation
}

// Build is a build of the site of the store. While it runs, only Started and Requests are set.
type Build struct {
	Started, Ended time.Time
	Requests       []Request // those that the build covers
	// Result is what the build published, also if it failed after publishing; nil if it failed before.
	Result *build.Result
	// Err is why the build failed: content.Errors, as build.Build returns them, for the problems of the site.
	Err error
}

// Status is the state of the builds of a Publisher.
type Status struct {
	Running *Build // nil if no build runs
	Pending bool   // requests wait for a build to take them, also while the builds are paused
	// Paused is true while no build may start: after a Rollback until Resume, and while a Rollback runs.
	Paused bool
	Last   *Build // the build that ended last, nil if none has
	// Schedules are the scheduled publishes that failed at the last step of the scheduler, in the order of the schedules,
	// whose entries stay scheduled; or the one failure to read the schedules, which has no entry.
	Schedules []ScheduleFailure
}

// Publisher builds the site of a store into Options.Out whenever what is published may have changed, one build at a
// time (4.4).
//
// The builds are asked for by requests: the start of the Publisher, which New records; each operation of its Editor
// whose Result has Publishes; Rebuild; and Resume. Run takes all the requests that no build has taken into one build, as
// soon as none runs and the builds are not paused, and that build reads a Snapshot of the store and builds it. The
// requests are taken before the snapshot, so the build sees the change that each of them stands for. A request that comes
// while a build runs is not covered by it, even if its snapshot sees the change: one more build covers all that came
// meanwhile, when that one ends.
//
// A build that fails neither undoes the operations, which stay in the store, nor changes the site that is published,
// which stays as the last successful build left it (4.2). The failure is in Status. The running build and the last one are
// kept in memory only: Status is empty in every new Publisher, whose start builds the store again.
//
// Each build is recorded in the activity log (7.4) as the system's when it ends, with its result or its failure: if the
// record cannot be written, the build is as it was and Options.OnRecordError is told. Rebuild, Rollback and Resume are
// recorded as the user's who asks, before they do anything: if their record cannot be written, they do nothing.
//
// Run also publishes the entries that are scheduled when their times come (Editor.PublishScheduled), as the users who
// scheduled them, in steps that it takes between the builds: when it starts, before the first build, so that this covers
// the schedules that are overdue; at the earliest time of a schedule, by one timer; and after each operation of the Editor
// that sets the state of an entry, and after Rebuild. A scheduled publish asks for a build as any publish does, also while
// the builds are paused. One that fails leaves the entry scheduled, and is in Status.Schedules until the entry is published
// or no longer scheduled; it is tried again at every step, so after Options.Retry and after each change of the state of an
// entry. A step waits for the build that runs, as a build waits for a step.
type Publisher struct {
	o     Options
	ed    *edit.Editor
	now   func() time.Time
	retry time.Duration // the wait before a scheduled publish that failed is tried again

	// beforeBuild, if not nil, is called by Run with the options of a build after its snapshot is taken and before it is
	// built; for the tests.
	beforeBuild func(build.Options)

	// afterFunc makes the timer of the scheduler, and beforePublish, if not nil, is called by a step of it before it
	// publishes an entry; for the tests, which fire the timers and change the entries by themselves.
	afterFunc     func(d time.Duration, f func()) stopper
	beforePublish func(entry string)
	timer         stopper // the timer that Run has armed, which only the goroutine of Run uses

	// mu guards the state below. Each change of it closes changed and replaces it, which is how Run, Wait and Rollback
	// learn of the change.
	mu        sync.Mutex
	changed   chan struct{}
	started   bool              // Run has been called
	wanted    []Request         // the requests that no build has taken
	running   *Build            // the build that runs, if any
	last      *Build            // the build that ended last
	paused    bool              // a Rollback has paused the builds, until Resume
	rolling   bool              // a Rollback runs, so that no build may start
	reread    bool              // a step of the scheduler is due: the schedules are to be read again
	stepping  bool              // a step of the scheduler runs
	recording bool              // Run is writing the record of the build that has ended
	failures  []ScheduleFailure // the scheduled publishes that failed at the last step that read the schedules

	// resumeGate has room for one Resume at a time, so that the record of each tells whether the builds were paused for it.
	resumeGate chan struct{}
}

// New returns a Publisher of o.Store that has not started: it wants a build and a step of the scheduler, which Run makes.
// It loads the theme for the Editor, and fails if it does not load, or if the store, the output directory, the cache
// directory or the theme is missing, or Memory, Workers or Retry is negative, or URL is not "" and not a URL of the site
// (content.CheckSiteURL).
func New(o Options) (*Publisher, error) {
	switch {
	case o.Store == nil:
		return nil, errors.New("no store")
	case o.Out == "":
		return nil, errors.New("no output directory")
	case o.CacheDir == "":
		return nil, errors.New("no cache directory")
	case o.Theme == nil:
		return nil, errors.New("no theme")
	case o.Memory < 0:
		return nil, fmt.Errorf("memory %d is out of range (0 or more)", o.Memory)
	case o.Workers < 0:
		return nil, fmt.Errorf("workers %d is out of range (0 or more)", o.Workers)
	case o.Retry < 0:
		return nil, fmt.Errorf("retry %v is out of range (0 or more)", o.Retry)
	}
	if o.URL != "" {
		if err := content.CheckSiteURL(o.URL); err != nil {
			return nil, fmt.Errorf("invalid site URL: %w", err)
		}
	}
	th, err := theme.Load(o.Theme)
	if err != nil {
		return nil, themeErrors(err)
	}
	p := &Publisher{
		o: o, now: o.Now, retry: o.Retry, afterFunc: startTimer, changed: make(chan struct{}), resumeGate: make(chan struct{}, 1),
	}
	if p.now == nil {
		p.now = time.Now
	}
	if p.retry == 0 {
		p.retry = defaultRetry
	}
	p.ed = edit.New(o.Store, o.Schema, th)
	p.ed.SetClock(p.now)
	p.ed.SetURL(o.URL)
	p.ed.Notify(p.notify)
	p.request(ReasonStart, edit.Result{}, true)
	return p, nil
}

// themeErrors puts the files of the problems of the theme in theme/, as the build does.
func themeErrors(err error) error {
	var es content.Errors
	if !errors.As(err, &es) {
		return err
	}
	return es.InDir(content.ThemeDir)
}

// Editor returns the Editor whose operations the Publisher follows. Its clock is Options.Now.
func (p *Publisher) Editor() *edit.Editor { return p.ed }

// Store returns Options.Store, the store that the Publisher builds from and records in.
func (p *Publisher) Store() *store.Store { return p.o.Store }

// notify is the Notify function of the Editor, which its operations call in their own goroutines. A Result of an entry
// that has a Status is a change of the state of an entry, which can add, change or cancel a schedule.
func (p *Publisher) notify(res edit.Result) {
	step := res.Kind == content.RefEntry && res.Status != ""
	switch {
	case res.Publishes:
		res.Warnings = slices.Clone(res.Warnings) // the caller of the operation gets the same result
		p.request(ReasonOperation, res, step)
	case step:
		p.wake()
	}
}

// request records a request for a build, and for a step of the scheduler if step.
func (p *Publisher) request(reason Reason, res edit.Result, step bool) {
	r := Request{At: p.now(), Reason: reason, Result: res}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.wanted = append(p.wanted, r)
	p.reread = p.reread || step
	p.changeLocked()
}

// changeLocked wakes those who wait for a change of the state, with mu held.
func (p *Publisher) changeLocked() {
	close(p.changed)
	p.changed = make(chan struct{})
}

// Run makes the builds, and the steps of the scheduler before them, until ctx ends, and returns nil then. It cancels the
// build that runs as build.Build is canceled, and returns when that has stopped: a build that has switched the site by
// then ends its publish. The builds that are wanted then are not made. Run can be called only once.
func (p *Publisher) Run(ctx context.Context) error {
	p.mu.Lock()
	started := p.started
	p.started = true
	p.mu.Unlock()
	if started {
		return errors.New("the publisher has run already")
	}
	defer p.arm(0, false)
	for ctx.Err() == nil {
		step, b, changed := p.next()
		switch {
		case step:
			p.step(ctx)
		case b != nil:
			res, err := p.build(ctx)
			p.finish(ctx, b, res, err)
		default:
			select {
			case <-changed:
			case <-ctx.Done():
			}
		}
	}
	return nil
}

// blocked reports whether no build may start, with mu held: a Rollback has paused the builds or runs.
func (p *Publisher) blocked() bool { return p.paused || p.rolling }

// due reports whether a build will start as soon as none runs, with mu held.
func (p *Publisher) due() bool { return len(p.wanted) > 0 && !p.blocked() }

// next decides what Run does now, and starts it, if no build runs. A step of the scheduler that is due comes first, and
// next makes it the one that runs: whatever asks for a step while it runs asks for another, after it. Else, if a build is
// due, next takes the requests into a new build, which it sets as the one that runs. Else it returns the channel that is
// closed at the next change of the state. All of it is one critical section, so that no change is missed between what Run
// decides and what it waits for.
func (p *Publisher) next() (step bool, b *Build, changed <-chan struct{}) {
	at := p.now()
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.running != nil:
		return false, nil, p.changed
	case p.reread:
		p.reread, p.stepping = false, true
		return true, nil, nil
	case !p.due():
		return false, nil, p.changed
	}
	b = &Build{Started: at, Requests: p.wanted}
	p.wanted, p.running = nil, b
	p.changeLocked()
	return false, b, nil
}

// build reads a snapshot of the store and builds it. Its result is what build.Build returns.
func (p *Publisher) build(ctx context.Context) (*build.Result, error) {
	src, err := Snapshot(ctx, p.o.Store, p.o.Schema, p.o.Theme)
	if err != nil {
		return nil, fmt.Errorf("reading the store: %w", err)
	}
	opts := build.Options{
		Source: src, Out: p.o.Out, CacheDir: p.o.CacheDir, Memory: p.o.Memory, Workers: p.o.Workers, URL: p.o.URL,
	}
	if p.beforeBuild != nil {
		p.beforeBuild(opts)
	}
	return build.Build(ctx, opts)
}

// end records that b has ended with res and err.
func (p *Publisher) end(b *Build, res *build.Result, err error) {
	ended := p.now()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.last = &Build{Started: b.Started, Ended: ended, Requests: b.Requests, Result: res, Err: err}
	p.running = nil
	p.changeLocked()
}

// finish ends b, and then writes its record in the activity log without mu, so that Status does not wait for the store.
// Wait returns only when the record is written, or has failed.
func (p *Publisher) finish(ctx context.Context, b *Build, res *build.Result, err error) {
	p.mu.Lock()
	p.recording = true
	p.mu.Unlock()
	p.end(b, res, err)
	p.recordEnded(ctx, buildRecord(b.Requests, res, err))
	p.mu.Lock()
	defer p.mu.Unlock()
	p.recording = false
	p.changeLocked()
}

// Rebuild asks for a build of the store as it is, and for a step of the scheduler that reads the schedules again, also if
// no operation of the Editor has asked for them: after a change that it does not see, such as an import or a save with
// the store's own API. by is the ID of the user who asks. The request is recorded first, in the activity log, within ctx:
// if that fails Rebuild asks for nothing, and returns the error. check, if it is not nil, is the caller's check of who may
// ask, which Rebuild calls in the Update that records the request, before the record: if it returns an error Rebuild asks
// for nothing, records nothing, and returns that error as it is.
func (p *Publisher) Rebuild(ctx context.Context, by string, check func(*store.Tx) error) error {
	if err := content.CheckID(content.RefUser, by); err != nil {
		return err
	}
	rec := audit.Record{Log: audit.ActivityLog, Actor: by, Action: audit.BuildRebuild}
	if err := p.recordRequest(ctx, rec, check); err != nil {
		return err
	}
	p.request(ReasonRebuild, edit.Result{}, true)
	return nil
}

// Status returns the state of the builds. It is a copy.
func (p *Publisher) Status() Status {
	p.mu.Lock()
	defer p.mu.Unlock()
	return Status{
		Running:   p.running.clone(),
		Pending:   len(p.wanted) > 0,
		Paused:    p.blocked(),
		Last:      p.last.clone(),
		Schedules: slices.Clone(p.failures),
	}
}

// clone returns a copy of b, which is nil if b is.
func (b *Build) clone() *Build {
	if b == nil {
		return nil
	}
	c := *b
	c.Requests = slices.Clone(b.Requests)
	for i := range c.Requests {
		c.Requests[i].Result.Warnings = slices.Clone(c.Requests[i].Result.Warnings)
	}
	if b.Result != nil {
		r := *b.Result
		r.Warnings = slices.Clone(r.Warnings)
		c.Result = &r
	}
	return &c
}

// Wait returns when no build runs and none is due (none is wanted, or the builds are paused), the record of the build that
// ended last is written, and no step of the scheduler is due or runs, which may ask for a build. It returns the error of
// ctx if that ends first. Before Run starts and after it has returned, Wait waits for a build or a step that is due until
// ctx ends.
func (p *Publisher) Wait(ctx context.Context) error {
	return p.wait(ctx, func() bool {
		return p.running == nil && !p.recording && !p.due() && !p.reread && !p.stepping
	})
}

// wait returns when cond, which is called with mu held, is true, or with the error of ctx if that ends first.
func (p *Publisher) wait(ctx context.Context, cond func() bool) error {
	for {
		p.mu.Lock()
		ok, changed := cond(), p.changed
		p.mu.Unlock()
		if ok {
			return nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Releases returns the releases in the output directory and the one that is published (build.ListReleases), which is an
// error that wraps fs.ErrNotExist before the first build has made the directory.
func (p *Publisher) Releases() (build.Releases, error) { return build.ListReleases(p.o.Out) }

// Rollback publishes the release, one of those that Releases lists, instead of the one that is published, at once
// (build.Rollback), and pauses the builds until Resume, so that the next build does not undo it. While they are
// paused the operations are saved as before, and the builds they ask for wait. No build starts from the call on; Rollback
// waits for the one that runs to end, which publishes its release before the rollback does.
//
// If Rollback fails, as build.Rollback does for a release that does not exist, or ctx ends while it waits, the published
// release and the pause are as they were. Only one Rollback can run at a time.
//
// by is the ID of the user who asks. The request is recorded first, in the activity log, within ctx, with the release that
// is published then, which a build that Rollback waits for may change: if that fails Rollback does nothing, and returns the
// error. A Rollback that fails after that is recorded once more as failed, whatever ctx. check is the caller's check of who
// may ask, as that of Rebuild: it is called in the Update of the first record, before it, and not for the second.
func (p *Publisher) Rollback(ctx context.Context, by, release string, check func(*store.Tx) error) error {
	if err := content.CheckID(content.RefUser, by); err != nil {
		return err
	}
	if err := p.recordRequest(ctx, rollbackRecord(by, release, p.published()), check); err != nil {
		return err
	}
	err := p.rollback(ctx, release)
	if err != nil {
		failed := rollbackRecord(by, release, "")
		failed.Result = resultFailed
		failed.Detail["error"] = audit.Truncate(err.Error(), audit.MaxDetailValue)
		p.recordEnded(ctx, failed)
	}
	return err
}

// rollback is Rollback after its request is recorded.
func (p *Publisher) rollback(ctx context.Context, release string) error {
	p.mu.Lock()
	if p.rolling {
		p.mu.Unlock()
		return ErrRollbackRunning
	}
	p.rolling = true
	p.changeLocked()
	p.mu.Unlock()

	err := p.wait(ctx, func() bool { return p.running == nil })
	if err == nil {
		_, err = build.Rollback(p.o.Out, release)
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.rolling = false
	if err == nil {
		p.paused = true
	}
	p.changeLocked()
	return err
}

// Resume ends the pause of a Rollback and asks for a build of the store as it is. It does nothing if the builds are not
// paused.
//
// by is the ID of the user who asks. The request is recorded first, in the activity log, within ctx, as changed if the
// builds are paused: if that fails Resume does nothing, and returns the error. Resumes go one at a time, so that of two
// that come together only one finds the builds paused. check is the caller's check of who may ask, as that of Rebuild.
func (p *Publisher) Resume(ctx context.Context, by string, check func(*store.Tx) error) error {
	if err := content.CheckID(content.RefUser, by); err != nil {
		return err
	}
	select {
	case p.resumeGate <- struct{}{}:
		defer func() { <-p.resumeGate }()
	case <-ctx.Done():
		return ctx.Err()
	}
	// Only a Resume ends a pause, and this one is alone, so that the builds stay paused until it ends it.
	p.mu.Lock()
	paused := p.paused
	p.mu.Unlock()
	rec := audit.Record{Log: audit.ActivityLog, Actor: by, Action: audit.BuildResume, Changed: paused}
	if err := p.recordRequest(ctx, rec, check); err != nil {
		return err
	}
	if !paused {
		return nil
	}
	r := Request{At: p.now(), Reason: ReasonResume}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.paused = false
	p.wanted = append(p.wanted, r)
	p.changeLocked()
	return nil
}

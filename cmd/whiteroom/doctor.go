package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/WhiteRoomLab/whiteroom/internal/audit"
	"github.com/WhiteRoomLab/whiteroom/internal/build"
	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/publish"
	"github.com/WhiteRoomLab/whiteroom/internal/store"
)

const doctorUsage = `Usage: whiteroom doctor [flags] [SITE]

Look for what is wrong in the store of the daemon whiteroom-db whose sockets are in
the directory of -db, and print each problem on a line of the standard output,
which starts with the part that it is in:

  open      the daemon cannot be reached, or the store cannot be read; nothing else
            is checked
  engine    the log and the objects of the storage engine
  index     the rows of the index, against the documents
  history   the rows of the documents against the last versions of their histories,
            the objects of every version and revision, and the lists of revisions
  original  the originals that the media refer to, in every version
  audit     the chains of the audit logs, and the heads given with -heads
  heads     a line of the file of -heads that is not a head, or no head in it
  site      what is published, which a build checks first: the published documents
            against the schema, and the paths of the outputs (with SITE)

The last line tells how many problems there are, or that the command stopped after
1000 of them. The exit code is 0 if there are none, 1 if there are some or a check
could not be made (what could not be made is on the standard error), and 2 for a
usage error.

What is no problem but worth knowing goes to the standard error as a line that
starts with "whiteroom doctor: note:", and is not counted: that the oldest records
of the login history have been deleted (whiteroom-db compact), that records of an
audit log were lost and dropped by whiteroom-db repair (a hole), that objects and
originals that rows point at are lost, which whiteroom accept-loss has accepted (the
number of each), and that a break of the chain of an audit log, or a gap in it, was
accepted (whiteroom-db accept-break).

The store is read through the daemon as a reader: nothing is written in it, nothing
is repaired, and a whiteroom serve admin may run on it. An object that whiteroom-db
repair has dropped, and an original that is missing, are restored from a copy by
whiteroom recover; what no copy has is a problem until whiteroom accept-loss accepts
it, and then a note. The command does not look at drafts, at the templates of the
pages and the images (what a build does after the checks), and at the accounts and
the sessions; to check those, build with -db into other -out and -cache
directories. The engine area shows its first problem only: whiteroom-db check shows
them all, on a data directory that no daemon has open. To check a copy that
whiteroom backup has made, run whiteroom-db check on it, then a whiteroom-db serve
on it with another directory of sockets, and give that directory.

With SITE, or site in the config file, the published documents are checked as a
build from the store checks them: from SITE it reads only the schema file
site/schema.yaml and the theme. Without SITE, the command says on the standard
error that it has not checked them.

With -url, or url in the config file, the published documents are checked with URL
as the url of the site settings, for the site of another environment, such as
https://staging.example.com; the settings are not changed. URL is checked as the
url of the settings is, and is used with SITE only.

-heads reads the heads of the audit logs that whiteroom-db serve has written to its
standard error, or whiteroom backup to its standard output, which were kept
outside the store: the lines that have "audit head " are used, the others
skipped, so that a log can be given as it is. Each must be the hash of the record
of its number. A head of the login history that names a record that a deletion has
removed cannot be checked, but for the one of the record before the first that is
left; a note counts them. After a restore, give the heads that whiteroom backup
printed, not those that the daemon wrote after the copy was taken.

With -config, the items db, site, theme and url of the YAML file give what -db,
SITE, -theme and -url leave out; the other items are checked and not used: one file
may be shared with whiteroom-db. Without it, no config file is read.

Flags:
`

// maxDoctorProblems is the most problems that whiteroom doctor looks for.
const maxDoctorProblems = 1000

// maxHeadLine is the most bytes of a line of the file of -heads that is read; a line with more is not a head.
const maxHeadLine = 1 << 20

// headMarker is what a line of the heads of the audit logs has before the head.
const headMarker = "audit head "

// runDoctor runs whiteroom doctor with args, those after doctor.
func runDoctor(ctx context.Context, args []string, e env) int {
	return doctor(ctx, args, e, maxDoctorProblems)
}

// doctor runs whiteroom doctor, which stops when it has found limit problems.
func doctor(ctx context.Context, args []string, e env, limit int) int {
	flags := flag.NewFlagSet("whiteroom doctor", flag.ContinueOnError)
	flags.SetOutput(e.stderr)
	flags.Usage = func() {
		printf(flags.Output(), "%s", doctorUsage)
		flags.PrintDefaults()
	}
	var configFile, dbDir, headsFile, themeDir, urlFlag string
	flags.StringVar(&configFile, "config", "", "read the settings from the YAML file `FILE`; the flags and SITE override them")
	flags.StringVar(&dbDir, "db", "", "check the store of the daemon whose sockets are in the directory `DIR` (default db of the config "+
		"file)")
	flags.StringVar(&headsFile, "heads", "", "compare the audit logs with the heads in the file `FILE`, \"-\" for the standard input")
	flags.StringVar(&themeDir, "theme", "", "use the theme in the directory `DIR` instead of SITE/theme (default theme of the config file)")
	flags.StringVar(&urlFlag, "url", "", "check as if the url of the site settings were `URL`, with SITE only (default url of the config "+
		"file)")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() > 1 {
		return usageError(flags, "too many arguments: give at most one SITE, after the flags")
	}
	cfg, err := loadConfig(configFile)
	if err != nil {
		printConfigError(e.stderr, flags.Name(), err)
		return 2
	}
	db := cmp.Or(dbDir, cfg.db)
	if db == "" {
		return usageError(flags, errNoDB)
	}
	// Not ".": a site is checked only when it is asked for.
	site := cmp.Or(flags.Arg(0), cfg.site)
	if themeDir != "" && site == "" {
		return usageError(flags, "-theme is for SITE: give the directory SITE of the site to check, or site in the config file")
	}
	if urlFlag != "" && site == "" {
		return usageError(flags, "-url is for SITE: give the directory SITE of the site to check, or site in the config file")
	}
	theme, override := "", ""
	if site != "" {
		theme = cmp.Or(themeDir, cfg.theme)
		var ok bool
		if override, ok = siteURLOverride(e.stderr, flags.Name(), urlFlag, cfg); !ok {
			return 2
		}
	}
	p := errorPrinter{w: e.stderr, command: flags.Name(), site: site, theme: theme, stored: true}
	fail := func(err error) int {
		p.printError(ctx, err)
		return 1
	}

	// What cannot be read here is no problem of the store: the command stops before it connects to the daemon.
	var heads []audit.Head
	var headProblems []string
	if headsFile != "" {
		if heads, headProblems, err = readHeads(e.stdin, headsFile, limit); err != nil {
			return fail(err)
		}
	}
	var schema content.SiteFile
	var themeFS fs.FS
	if site != "" {
		var closeSite func()
		if schema, themeFS, closeSite, err = openDeveloperFiles(site, theme); err != nil {
			return fail(err)
		}
		defer closeSite()
	}

	rep := &report{w: e.stdout, limit: limit}
	st, err := store.OpenReader(ctx, dbDialer(db))
	if err != nil {
		if ctx.Err() != nil {
			return fail(err)
		}
		rep.add("open: " + err.Error())
		return rep.finish(db)
	}
	defer func() { _ = st.Close() }()
	// What whiteroom accept-loss has accepted is no problem: it is counted, and told as a note.
	var acceptedObjects, acceptedOriginals int
	err = st.Check(ctx, func(pr store.Problem) bool {
		switch {
		case !pr.Accepted:
			return rep.add(pr.String())
		case pr.Area == store.AreaOriginal:
			acceptedOriginals++
		default:
			acceptedObjects++
		}
		return true
	})
	if err != nil {
		return fail(err)
	}
	if !rep.full() {
		note := func(text string) { printf(e.stderr, "%s: note: %s\n", flags.Name(), text) }
		if err := st.VerifyAuditNotes(ctx, heads, note); err != nil {
			if ctx.Err() != nil || errors.Is(err, store.ErrUnavailable) {
				return fail(err)
			}
			rep.add("audit: " + err.Error())
		}
		if acceptedObjects+acceptedOriginals > 0 {
			note(fmt.Sprintf("%s and %s that rows point at are lost, and whiteroom accept-loss has accepted the loss",
				count(acceptedObjects, "object"), count(acceptedOriginals, "original")))
		}
	}
	for _, line := range headProblems {
		if !rep.add(line) {
			break
		}
	}
	switch {
	case rep.full():
	case site == "":
		printf(e.stderr, "%s: note: no SITE, so the published documents are not checked against the schema file and the "+
			"theme; give SITE, or site in the config file\n", flags.Name())
	default:
		if err := checkSite(ctx, st, schema, themeFS, override, p, rep); err != nil {
			return fail(err)
		}
	}
	return rep.finish(db)
}

// checkSite checks what is published in st, as a build from it with the site URL url ("" for that of the settings) does
// before it writes a release, and reports each problem to rep. The error is that of a check that cannot be made.
func checkSite(ctx context.Context, st *store.Store, schema content.SiteFile, theme fs.FS, url string, p errorPrinter, rep *report) error {
	src, err := publish.Snapshot(ctx, st, schema, theme)
	if err != nil {
		return err
	}
	// Not left to Check, which returns this error as it is, with those that a failing source has.
	if _, _, err := src.Settings(); errors.Is(err, fs.ErrNotExist) {
		rep.add("site: the store has no site settings")
		return nil
	}
	var es content.Errors
	switch err := build.Check(ctx, src, url); {
	case err == nil:
	case errors.As(err, &es):
		for _, e := range es {
			c := *e
			if c.File != "" {
				c.File = p.path(c.File)
			}
			if !rep.add("site: " + c.Error()) {
				break
			}
		}
	default:
		return err
	}
	return nil
}

// report writes the problems that whiteroom doctor finds on w, a line each, up to limit of them.
type report struct {
	w        io.Writer
	limit, n int
}

var oneLine = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ")

// add writes the problem, unless the report is full, and reports whether the check goes on: it does not when the report
// is full, and so when this is the last problem that it takes.
func (r *report) add(problem string) bool {
	if r.full() {
		return false
	}
	r.n++
	printf(r.w, "%s\n", oneLine.Replace(problem))
	return !r.full()
}

func (r *report) full() bool { return r.n >= r.limit }

// finish writes the last line, which tells how many problems there are in the store of the daemon whose sockets are in the
// directory db, and returns the exit code.
func (r *report) finish(db string) int {
	switch {
	case r.full():
		printf(r.w, "stopped after %s in %s\n", count(r.n, "problem"), db)
	case r.n == 0:
		printf(r.w, "no problems found in %s\n", db)
		return 0
	default:
		printf(r.w, "%s found in %s\n", count(r.n, "problem"), db)
	}
	return 1
}

// readHeads reads the heads of the audit logs from the file, "-" for stdin: the lines that have "audit head ", of which
// the last such part is the head, as audit.ParseHead reads it, the others skipped. A line that has that and no head is a
// problem, and so is a file without such a line; the problems, at most limit of them, name the file and the line, and have
// nothing of the line.
func readHeads(stdin io.Reader, file string, limit int) (heads []audit.Head, problems []string, err error) {
	r := stdin
	if file != "-" {
		f, err := os.Open(file)
		if err != nil {
			return nil, nil, err
		}
		defer func() { _ = f.Close() }()
		r = f
	}
	br := bufio.NewReader(r)
	found := false
	for n := 1; ; n++ {
		line, err := nextHeadLine(br)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("reading %s: %w", file, err)
		}
		if !bytes.Contains(line, []byte(headMarker)) {
			continue
		}
		found = true
		h, err := audit.ParseHead(string(line))
		switch {
		case err == nil:
			heads = append(heads, h)
		case len(problems) < limit:
			problems = append(problems, fmt.Sprintf("heads: %s:%d: %v", file, n, err))
		}
	}
	if !found && len(problems) < limit {
		problems = append(problems, "heads: "+file+": no line with a head of an audit log")
	}
	return heads, problems, nil
}

// nextHeadLine reads the next line of r, without its line break; it is nil if the line has more than maxHeadLine bytes,
// the rest of which is read and dropped. The error is io.EOF after the last line.
func nextHeadLine(r *bufio.Reader) ([]byte, error) {
	var line []byte
	long, read := false, false
	for {
		part, more, err := r.ReadLine()
		switch {
		case errors.Is(err, io.EOF) && read:
			return line, nil
		case err != nil:
			return nil, err
		}
		read = true
		if len(line)+len(part) > maxHeadLine {
			line, long = nil, true
		} else if !long {
			line = append(line, part...)
		}
		if !more {
			return line, nil
		}
	}
}

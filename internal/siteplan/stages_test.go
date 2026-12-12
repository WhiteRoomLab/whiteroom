package siteplan

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
)

const (
	pageA = "ent_01JF0000000000000000000001"
	pageB = "ent_01JF0000000000000000000002"
	rdrID = "rdr_01JF0000000000000000000001"
	rdrFn = "redirects/" + rdrID + ".json"
	medID = "med_01JF0000000000000000000001"
)

// recorder runs RunStages and records what it calls.
type recorder struct {
	events   []string
	problems map[Stage][]string
	warnings []string
	plans    map[Stage]*Plan
	stopAt   Stage // 0: never
	st       Stages
}

func newRecorder(mediaPath func(string) (string, error)) *recorder {
	rec := &recorder{problems: make(map[Stage][]string), plans: make(map[Stage]*Plan)}
	line := func(f content.SiteFile, pointer, msg string) string { return f.Name + ": " + pointer + ": " + msg }
	rec.st = Stages{
		Problems: func(stage Stage) Report {
			rec.events = append(rec.events, "problems "+string(rune('0'+int(stage))))
			return func(f content.SiteFile, pointer, msg string) {
				rec.problems[stage] = append(rec.problems[stage], line(f, pointer, msg))
			}
		},
		Warnings: func(f content.SiteFile, pointer, msg string) {
			rec.warnings = append(rec.warnings, line(f, pointer, msg))
		},
		MediaPath: mediaPath,
		Done: func(stage Stage, p *Plan) bool {
			rec.events = append(rec.events, "done "+string(rune('0'+int(stage))))
			rec.plans[stage] = p
			return stage != rec.stopAt
		},
	}
	return rec
}

func discard(content.SiteFile, string, string) {}

func addRedirect(s *Site, from, to string) {
	s.Redirects[rdrID] = &Doc[content.Redirect]{
		File: content.SiteFile{Name: rdrFn},
		V:    content.Redirect{ID: rdrID, From: from, To: to, Status: 301},
	}
}

func TestRunStagesOrder(t *testing.T) {
	s := smallSite(t, "x", "y")
	rec := newRecorder(nil)
	rs := s.RunStages(rec.st)
	want := []string{"problems 6", "done 6", "problems 7", "done 7", "problems 8", "done 8"}
	if !slices.Equal(rec.events, want) {
		t.Errorf("RunStages called %v, want %v", rec.events, want)
	}
	if rec.plans[StageAcross] != nil || rec.plans[StagePlan] == nil || rec.plans[StageOutputs] != rec.plans[StagePlan] {
		t.Errorf("Done got the plans %v, want nil, then the plan, then the same plan", rec.plans)
	}
	if len(rec.problems) != 0 || len(rec.warnings) != 0 {
		t.Errorf("RunStages reported %v and warned %v", rec.problems, rec.warnings)
	}
	// The generated redirects are the only ones of this site.
	plan := s.Plan(discard)
	if want := s.ResolveRedirects(plan, func(id string) (string, error) { return content.MediaDir(id), nil },
		discard, discard); !reflect.DeepEqual(rs, want) {
		t.Errorf("RunStages() = %+v, want %+v", rs, want)
	}
}

func TestRunStagesStops(t *testing.T) {
	s := smallSite(t, "x", "x")
	rec := newRecorder(nil)
	rec.stopAt = StageAcross
	if rs := s.RunStages(rec.st); rs != nil {
		t.Errorf("RunStages() = %+v, want nil after Done stopped it", rs)
	}
	if want := []string{"problems 6", "done 6"}; !slices.Equal(rec.events, want) {
		t.Errorf("RunStages called %v, want %v", rec.events, want)
	}
	want := []string{"revisions/rev_01JF0000000000000000000002.json: /slug: slug \"x\" is also used by " +
		"revisions/rev_01JF0000000000000000000001.json"}
	if got := rec.problems[StageAcross]; !slices.Equal(got, want) {
		t.Errorf("StageAcross problems = %v, want %v", got, want)
	}

	rec = newRecorder(nil)
	rec.stopAt = StagePlan
	s = smallSite(t, "x", "y")
	if rs := s.RunStages(rec.st); rs != nil {
		t.Errorf("RunStages() = %+v, want nil after Done stopped it", rs)
	}
	if want := []string{"problems 6", "done 6", "problems 7", "done 7"}; !slices.Equal(rec.events, want) {
		t.Errorf("RunStages called %v, want %v", rec.events, want)
	}
}

func TestRunStagesOutputProblems(t *testing.T) {
	s := smallSite(t, "x", "y")
	addRedirect(s, "/x/", pageB)
	rec := newRecorder(nil)
	rs := s.RunStages(rec.st)
	if len(rec.problems) != 1 || len(rec.problems[StageOutputs]) != 1 ||
		!strings.HasPrefix(rec.problems[StageOutputs][0], rdrFn+": /from: ") {
		t.Errorf("RunStages reported %v, want one problem of the redirect in StageOutputs", rec.problems)
	}
	if len(rs) != 1 || rs[0].From != "/x/" || rs[0].To != "/y/" {
		t.Errorf("RunStages() = %+v, want the redirect from /x/ to /y/", rs)
	}
}

func TestRunStagesMedia(t *testing.T) {
	s := smallSite(t, "x", "y")
	addRedirect(s, "/old/", medID)
	var asked []string
	rec := newRecorder(func(id string) (string, error) {
		asked = append(asked, id)
		return "/files/m.png", nil
	})
	rs := s.RunStages(rec.st)
	if !slices.Equal(asked, []string{medID}) || len(rs) != 1 || rs[0].To != "/files/m.png" {
		t.Errorf("MediaPath was asked for %v, RunStages() = %+v", asked, rs)
	}

	rec = newRecorder(nil)
	rs = s.RunStages(rec.st)
	if len(rs) != 1 || rs[0].To != content.MediaDir(medID) {
		t.Errorf("RunStages() without MediaPath = %+v, want a redirect to %q", rs, content.MediaDir(medID))
	}

	rec = newRecorder(func(string) (string, error) { return "", errors.New("no path") })
	s.RunStages(rec.st)
	if got := rec.problems[StageOutputs]; len(got) != 1 || got[0] != rdrFn+": /to: cannot make the path: no path" {
		t.Errorf("StageOutputs problems = %v", got)
	}
}

func TestRunStagesWarnings(t *testing.T) {
	s := smallSite(t, "x", "y")
	const draft = "ent_01JF0000000000000000000009"
	s.Entries[draft] = &Entry{
		File: content.SiteFile{Name: "entries/" + draft + ".json"},
		E: content.Entry{
			ID: draft, Number: 9, Type: content.TypePage, Language: "ja", TranslationGroup: "tg_01JF0000000000000000000009",
			Status: content.StatusDraft, CreatedAt: "2026-10-25T10:00:00+09:00",
		},
	}
	addRedirect(s, "/old/", draft)
	rec := newRecorder(nil)
	rs := s.RunStages(rec.st)
	want := []string{rdrFn + `: /to: entry "` + draft + `" is not published; the redirect is left out`}
	if !slices.Equal(rec.warnings, want) || len(rs) != 0 || len(rec.problems) != 0 {
		t.Errorf("warnings = %v, redirects = %+v, problems = %v; want %v, none, none", rec.warnings, rs, rec.problems, want)
	}
}

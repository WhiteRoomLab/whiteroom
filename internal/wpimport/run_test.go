package wpimport

import (
	"context"
	"errors"
	"testing"
)

// runSampleSettings gives the corrected settings of the sample site, as another import proposes them.
func runSampleSettings(t *testing.T) *Settings {
	t.Helper()
	proposed, err := sampleImport(t, true).ProposeSettings(sampleDefs(t))
	if err != nil {
		t.Fatal(err)
	}
	return proposed
}

func TestRunEmitError(t *testing.T) {
	defs := sampleDefs(t)
	copyOfUploads := make(map[string][]byte)
	for name, img := range sampleImages {
		copyOfUploads["2026/10/"+name] = img.data
	}
	want := errors.New("emit failed")
	imp := sampleImport(t, true)
	calls := 0
	docs, err := imp.Run(context.Background(), RunOptions{Settings: runSampleSettings(t), Defs: defs,
		Media: MediaOptions{Files: filesDir(t), Uploads: uploads(copyOfUploads)}, By: mediaTestBy},
		func(*EntryDoc) error { calls++; return want })
	if !errors.Is(err, want) || err.Error() != want.Error() {
		t.Errorf("Run = %v, want the error of emit as it is", err)
	}
	if docs != nil {
		t.Errorf("Run gave %+v with the error, want nil", docs)
	}
	if calls != 1 {
		t.Errorf("emit was called %d times, want once: Run stops at its first error", calls)
	}
}

func TestRunNeedsSettings(t *testing.T) {
	imp := sampleImport(t, true)
	before := len(imp.Report.Notes())
	docs, err := imp.Run(context.Background(), RunOptions{By: mediaTestBy}, func(*EntryDoc) error {
		t.Error("emit was called with no settings")
		return nil
	})
	if err == nil {
		t.Error("Run with no settings gave no error")
	}
	if docs != nil {
		t.Errorf("Run gave %+v with the error, want nil", docs)
	}
	if got := len(imp.Report.Notes()); got != before {
		t.Errorf("the report has %d notes after Run, want the %d from before", got, before)
	}
}

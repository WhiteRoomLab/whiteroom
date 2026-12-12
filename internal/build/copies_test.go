//go:build darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd

package build

import (
	"bytes"
	"encoding/json/v2"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// contentTestdata holds the examples that internal/content checks, among them those of the sample site.
const contentTestdata = "../content/testdata"

// sampleCopies are the documents of the sample site that are copies of the examples in contentTestdata, by the names
// there: the same bytes.
var sampleCopies = map[string]string{
	"about-page-entry.json":       "entries/ent_01JB8W2N5KD3F6H9J1M4P7R2T5.json",
	"about-page-revision.json":    "revisions/rev_01JB8X9Y3ZE5G8K1N4Q7S2V6W9.json",
	"author-profile.json":         "authors/aut_01JBA4C7N9Q3T6W9Z3C6F9H2K5.json",
	"contact-form.json":           "forms/frm_01JB8Z3K5VP1D4G7J2M5Q8T3W6.json",
	"event-tag-en.json":           "terms/trm_01JBA4C7H5K8N3Q6S9V3X6Z9C2.json",
	"event-tag-ja.json":           "terms/trm_01JBA4C7G4J7M1P4R7T1W4Y7B1.json",
	"example-site-schema.yaml":    "site/schema.yaml",
	"example-site-settings.json":  "site/settings.json",
	"footer-menu-ja.json":         "menus/mnu_01JBD2M5N6P7Q8R9S0T1V2W3X4.json",
	"header-menu-ja.json":         "menus/mnu_01JBD2A3B4C5D6E7F8G9H0J1K2.json",
	"news-category.json":          "terms/trm_01JBA4C7E2G5J8K1M4P7R2T5W8.json",
	"news-post-entry.json":        "entries/ent_01JB8Y6T2WT6X9C3E6G9J2K5M8.json",
	"news-post-revision.json":     "revisions/rev_01JBG3N6R0T3W6Y9C2E5G8J1K4.json",
	"press-release-category.json": "terms/trm_01JBA4C7F3H6K9N2Q5S8V1X4Z7.json",
	"wordpress-p-redirect.json":   "redirects/rdr_01JBD3A4B5C6D7E8F9G0H1J2K3.json",
	"works-revision.json":         "revisions/rev_01JC0000000000000000000002.json",
}

// sampleMediaCopies are the media documents of the sample site that gen/main.go writes as copies of the examples in
// contentTestdata: the same but for the hash, the size and the dimensions, which are those of its originals.
var sampleMediaCopies = map[string]string{
	"office-image.json":      "media/med_01JB8Z3K5QH2V6T9C4R7Y1E8B5.json",
	"company-guide-pdf.json": "media/med_01JB8Z3K5TM8A1C5F9V3J6K2N7.json",
}

// TestSampleCopies checks that the sample site has the examples of internal/content unchanged: an example is changed in
// both, and in the concept by hand.
func TestSampleCopies(t *testing.T) {
	for name, site := range sampleCopies {
		want := readCopy(t, filepath.Join(contentTestdata, name))
		got := readCopy(t, filepath.Join(sampleSite, site))
		if !bytes.Equal(got, want) {
			t.Errorf("%s/%s differs from its copy %s/%s: change both", sampleSite, site, contentTestdata, name)
		}
	}
	for name, site := range sampleMediaCopies {
		want := mediaWithoutOriginal(t, filepath.Join(contentTestdata, name))
		got := mediaWithoutOriginal(t, filepath.Join(sampleSite, site))
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s/%s differs from %s/%s besides the hash, the size and the dimensions: change gen/main.go, "+
				"and run go generate ./internal/build", sampleSite, site, contentTestdata, name)
		}
	}
}

// TestSampleCopiesListed checks that each document of the sample site that has the ID of an example in contentTestdata is
// in sampleCopies or sampleMediaCopies.
func TestSampleCopiesListed(t *testing.T) {
	// The YAML and the revisions have no ID of their own: the tables alone pair them.
	listed := maps.Clone(sampleCopies)
	maps.Insert(listed, maps.All(sampleMediaCopies))
	site := map[string][]string{}
	err := filepath.WalkDir(sampleSite, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".json") {
			return err
		}
		if id := topID(t, p); id != "" {
			rel, err := filepath.Rel(sampleSite, p)
			site[id] = append(site[id], filepath.ToSlash(rel))
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	examples, err := os.ReadDir(contentTestdata)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, e := range examples {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		for _, p := range site[topID(t, filepath.Join(contentTestdata, e.Name()))] {
			found++
			if listed[e.Name()] != p {
				t.Errorf("%s/%s has the ID of %s/%s, and sampleCopies and sampleMediaCopies do not pair them",
					sampleSite, p, contentTestdata, e.Name())
			}
		}
	}
	if found == 0 {
		t.Error("no document of the sample site has the ID of an example")
	}
}

func readCopy(t *testing.T, p string) []byte {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// mediaWithoutOriginal returns the members of the media document at p but those that the original decides.
func mediaWithoutOriginal(t *testing.T, p string) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(readCopy(t, p), &doc); err != nil {
		t.Fatalf("%s: %v", p, err)
	}
	for _, k := range []string{"hash", "size", "width", "height"} {
		delete(doc, k)
	}
	return doc
}

// topID returns the member id of the object that the file at p holds, or "" if it holds something else.
func topID(t *testing.T, p string) string {
	t.Helper()
	var v any
	if err := json.Unmarshal(readCopy(t, p), &v); err != nil {
		t.Fatalf("%s: %v", p, err)
	}
	obj, _ := v.(map[string]any)
	id, _ := obj["id"].(string)
	return id
}

package outdir

import "testing"

// TestIsReleaseName checks the names that are those of releases.
func TestIsReleaseName(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{
		"0123456789abcdef":  true,
		"ffffffffffffffff":  true,
		"0000000000000000":  true,
		"":                  false,
		"0123456789abcde":   false,
		"0123456789abcdef0": false,
		"0123456789ABCDEF":  false,
		"0123456789abcdeg":  false,
		"g123456789abcdef":  false,
		"0123456789:abcde":  false, // after the digits
		"0123456789`abcde":  false, // before the letters
		"/123456789abcdef":  false, // before the digits
		"0123456789abcdé":   false,
	} {
		if got := IsReleaseName(name); got != want {
			t.Errorf("IsReleaseName(%q) = %v, want %v", name, got, want)
		}
	}
}

// TestReleaseOf checks the targets of current that point to releases.
func TestReleaseOf(t *testing.T) {
	t.Parallel()
	for target, want := range map[string]string{
		"releases/0123456789abcdef":        "0123456789abcdef",
		"":                                 "",
		"releases/":                        "",
		"0123456789abcdef":                 "",
		"releases/0123456789ABCDEF":        "",
		"releases/0123456789abcdef/":       "",
		"releases/.tmp-0123456789abcdef":   "",
		"/releases/0123456789abcdef":       "",
		"./releases/0123456789abcdef":      "",
		"release/0123456789abcdef":         "",
		"releases/0123456789abcdef/public": "",
	} {
		if got, ok := ReleaseOf(target); got != want || ok != (want != "") {
			t.Errorf("ReleaseOf(%q) = %q, %v, want %q", target, got, ok, want)
		}
	}
}

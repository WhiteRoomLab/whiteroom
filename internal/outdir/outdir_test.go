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

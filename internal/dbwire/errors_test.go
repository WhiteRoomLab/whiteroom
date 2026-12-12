package dbwire

import (
	"math"
	"strings"
	"testing"
)

func TestOriginalTooLarge(t *testing.T) {
	hash := strings.Repeat("ab", 32)
	name := "files/ab/" + hash
	if got, want := OriginalTooLarge(name, 70000000, 67108864), name+": too large: 70000000 bytes (max 67108864)"; got != want {
		t.Errorf("OriginalTooLarge() = %q, want %q", got, want)
	}
	for _, size := range []int64{0, 1, 67108865, math.MaxInt64} {
		if got, ok := ParseOriginalTooLarge(OriginalTooLarge(name, size, 1024)); !ok || got != size {
			t.Errorf("ParseOriginalTooLarge(%d) = %d, %v", size, got, ok)
		}
	}
	if got, ok := ParseOriginalTooLarge(name + ": too large: 99999999999999999999 bytes (max 5)"); !ok || got != math.MaxInt64 {
		t.Errorf("ParseOriginalTooLarge(past int64) = %d, %v, want MaxInt64, true", got, ok)
	}
	tail := ": too large: 5 bytes (max 4)"
	for why, text := range map[string]string{
		"another prefix":  "originals/ab/" + hash + tail,
		"one digit dir":   "files/a/" + hash + tail,
		"three digit dir": "files/abc/" + hash + tail,
		"upper case":      "files/AB/" + strings.ToUpper(hash) + tail,
		"63 digits":       "files/ab/" + hash[1:] + tail,
		"65 digits":       "files/ab/" + hash + "a" + tail,
		"no max":          name + ": too large: 5 bytes",
		"trailing text":   name + tail + " ",
		"at least":        name + ": too large: at least 5 bytes (max 4)",
		"empty":           "",
	} {
		if got, ok := ParseOriginalTooLarge(text); ok {
			t.Errorf("%s: ParseOriginalTooLarge(%q) = %d, true, want false", why, text, got)
		}
	}
}

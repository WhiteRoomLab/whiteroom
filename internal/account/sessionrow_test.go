package account

import (
	"bytes"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// sessTestRow is a session row with every key set.
func sessTestRow() sessionRow {
	return sessionRow{
		Account: testUserID, CreatedAt: testTime, AuthenticatedAt: testTime.Add(time.Minute), LastSeenAt: testTime.Add(2 * time.Minute),
		CredentialsChangedAt: testTime.Add(-time.Hour), Factors: []Factor{FactorPassword},
	}
}

// sessTestJSON is what encodeSession writes for sessTestRow.
const sessTestJSON = `{"account":"` + testUserID + `","createdAt":"2026-11-08T01:02:03.456789Z","authenticatedAt":"2026-11-08T01:03:03.456789Z",` +
	`"lastSeenAt":"2026-11-08T01:04:03.456789Z","credentialsChangedAt":"2026-11-08T00:02:03.456789Z","factors":["password"]}`

// sameSessionRow compares two rows by the instants of their times, which two decodings of one instant may write in
// other zones.
func sameSessionRow(a, b sessionRow) bool {
	return a.Account == b.Account && a.CreatedAt.Equal(b.CreatedAt) && a.AuthenticatedAt.Equal(b.AuthenticatedAt) &&
		a.LastSeenAt.Equal(b.LastSeenAt) && a.CredentialsChangedAt.Equal(b.CredentialsChangedAt) && slices.Equal(a.Factors, b.Factors)
}

func sessInvalid(key string) string {
	return `sessions "` + key + `": invalid value`
}

func TestEncodeSession(t *testing.T) {
	jst := time.FixedZone("JST", 9*3600)
	zone := sessTestRow()
	zone.CreatedAt, zone.AuthenticatedAt = zone.CreatedAt.In(jst), zone.AuthenticatedAt.In(jst)
	zone.LastSeenAt, zone.CredentialsChangedAt = zone.LastSeenAt.In(jst), zone.CredentialsChangedAt.In(jst)
	noChange := sessTestRow()
	noChange.CredentialsChangedAt = time.Time{}
	fractions := sessTestRow()
	fractions.CreatedAt = time.Date(2026, 11, 8, 1, 2, 3, 100000000, time.UTC)
	fractions.AuthenticatedAt = time.Date(2026, 11, 8, 1, 2, 4, 0, time.UTC)
	fractions.LastSeenAt = time.Date(2026, 11, 8, 1, 2, 5, 123456789, time.UTC)
	factors := sessTestRow()
	factors.Factors = []Factor{FactorPassword, "totp"}
	tests := []struct {
		name string
		row  sessionRow
		want string
	}{
		{"every key", sessTestRow(), sessTestJSON},
		{"times in another zone", zone, sessTestJSON},
		{"credentials of no time", noChange, strings.Replace(sessTestJSON, `"credentialsChangedAt":"2026-11-08T00:02:03.456789Z",`, "", 1)},
		{"the fraction of a second to its last digit", fractions,
			`{"account":"` + testUserID + `","createdAt":"2026-11-08T01:02:03.1Z","authenticatedAt":"2026-11-08T01:02:04Z",` +
				`"lastSeenAt":"2026-11-08T01:02:05.123456789Z","credentialsChangedAt":"2026-11-08T00:02:03.456789Z","factors":["password"]}`},
		{"two factors", factors, strings.Replace(sessTestJSON, `["password"]`, `["password","totp"]`, 1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := encodeSession(tt.row)
			if err != nil || string(got) != tt.want {
				t.Errorf("encodeSession() =\n%s, %v\nwant\n%s", got, err, tt.want)
			}
		})
	}

	for name, bad := range map[string]func(s *sessionRow){
		"a year that RFC 3339 does not have": func(s *sessionRow) { s.LastSeenAt = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC) },
		"invalid UTF-8":                      func(s *sessionRow) { s.Factors = []Factor{"a\xffb"} },
	} {
		s := sessTestRow()
		bad(&s)
		if got, err := encodeSession(s); err == nil {
			t.Errorf("encodeSession() of %s = %s, want an error", name, got)
		}
	}
}

func TestDecodeSessionAccepts(t *testing.T) {
	key := sessKey("row")
	backslash := "\\"
	with := func(f func(s *sessionRow)) sessionRow {
		s := sessTestRow()
		f(&s)
		return s
	}
	json := func(old, new string) string { return replaceOnce(t, sessTestJSON, old, new) }
	tests := []struct {
		name string
		data string
		want sessionRow
	}{
		{"the form that is written", sessTestJSON, sessTestRow()},
		{"no credentials", json(`"credentialsChangedAt":"2026-11-08T00:02:03.456789Z",`, ""), with(func(s *sessionRow) { s.CredentialsChangedAt = time.Time{} })},
		{"null credentials", json(`"2026-11-08T00:02:03.456789Z"`, `null`), with(func(s *sessionRow) { s.CredentialsChangedAt = time.Time{} })},
		{"another order of the keys", `{"factors":["password"],"lastSeenAt":"2026-11-08T01:04:03.456789Z","credentialsChangedAt":"2026-11-08T00:02:03.456789Z",` +
			`"authenticatedAt":"2026-11-08T01:03:03.456789Z","createdAt":"2026-11-08T01:02:03.456789Z","account":"` + testUserID + `"}`, sessTestRow()},
		{"spaces and line breaks", " \n" + strings.ReplaceAll(sessTestJSON, ",", ",\n  ") + "\n", sessTestRow()},
		{"times in another zone", json(`"2026-11-08T01:02:03.456789Z"`, `"2026-11-08T10:02:03.456789+09:00"`), sessTestRow()},
		{"times without a fraction", json(`"2026-11-08T01:02:03.456789Z"`, `"2026-11-08T01:02:03Z"`),
			with(func(s *sessionRow) { s.CreatedAt = time.Date(2026, 11, 8, 1, 2, 3, 0, time.UTC) })},
		{"an escape in the account", json(`"usr_`, `"`+backslash+`u0075sr_`), sessTestRow()},
		{"another factor", json(`["password"]`, `["totp"]`), with(func(s *sessionRow) { s.Factors = []Factor{"totp"} })},
		{"two factors", json(`["password"]`, `["password","totp"]`), with(func(s *sessionRow) { s.Factors = []Factor{FactorPassword, "totp"} })},
		{"the first year", json(`"2026-11-08T01:02:03.456789Z"`, `"0000-01-01T00:00:00Z"`), with(func(s *sessionRow) { s.CreatedAt = time.Date(0, 1, 1, 0, 0, 0, 0, time.UTC) })},
		{"the last year", json(`"2026-11-08T01:04:03.456789Z"`, `"9999-12-31T23:59:59.999999999Z"`),
			with(func(s *sessionRow) { s.LastSeenAt = time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.UTC) })},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeSession(key, []byte(tt.data))
			if err != nil || !sameSessionRow(got, tt.want) {
				t.Errorf("decodeSession() = %+v, %v, want %+v", got, err, tt.want)
			}
		})
	}
}

func TestDecodeSessionRejects(t *testing.T) {
	key := sessKey("row")
	json := func(old, new string) string { return replaceOnce(t, sessTestJSON, old, new) }
	dropped := func(key string) string {
		start := strings.Index(sessTestJSON, `"`+key+`":`)
		end := start + strings.IndexAny(sessTestJSON[start:], ",}") + 1
		if sessTestJSON[end-1] == '}' {
			return strings.Replace(sessTestJSON[:start-1]+"}", ",}", "}", 1)
		}
		return sessTestJSON[:start] + sessTestJSON[end:]
	}
	id := func(v string) string { return json(testUserID, v) }
	zero := `"0001-01-01T00:00:00Z"`
	beyond := `"9999-12-31T23:59:59-01:00"` // the year 10000 in UTC
	before := `"0000-01-01T00:00:00+01:00"` // the year -1 in UTC
	tests := []struct{ name, data string }{
		{"not JSON", "not json"},
		{"nothing", ""},
		{"null", "null"},
		{"an array", "[]"},
		{"an empty object", "{}"},
		{"a string", `"` + testUserID + `"`},
		{"an unknown key", json(`"factors"`, `"extra":1,"factors"`)},
		{"a key in another case", json(`"account"`, `"Account"`)},
		{"a duplicate key", json(`"account"`, `"account":"`+testUserID+`","account"`)},
		{"an account that is a number", json(`"`+testUserID+`"`, `5`)},
		{"a time that is a number", json(`"2026-11-08T01:02:03.456789Z"`, `5`)},
		{"a time that is no time", json(`"2026-11-08T01:02:03.456789Z"`, `"yesterday"`)},
		{"credentials that are no time", json(`"2026-11-08T00:02:03.456789Z"`, `"x"`)},
		{"factors that are a string", json(`["password"]`, `"password"`)},
		{"a factor that is a number", json(`["password"]`, `[1]`)},
		{"invalid UTF-8", json(`["password"]`, "[\"\xff\"]")},
		{"data after the row", sessTestJSON + " x"},
		{"two rows", sessTestJSON + sessTestJSON},
		{"no account", dropped("account")},
		{"an empty account", id("")},
		{"an account that is no ID", id("usr_x")},
		{"an account in lower case", id(strings.ToLower(testUserID))},
		{"the ID of an author profile", id("aut_01JBA4C7N9Q3T6W9Z3C6F9H2K5")},
		{"an account with a space", id(" " + testUserID)},
		{"no creation", dropped("createdAt")},
		{"no authentication", dropped("authenticatedAt")},
		{"no last request", dropped("lastSeenAt")},
		{"a creation of no time", json(`"2026-11-08T01:02:03.456789Z"`, zero)},
		{"an authentication of no time", json(`"2026-11-08T01:03:03.456789Z"`, zero)},
		{"a last request of no time", json(`"2026-11-08T01:04:03.456789Z"`, zero)},
		{"a creation that is null", json(`"2026-11-08T01:02:03.456789Z"`, `null`)},
		{"no factors", dropped("factors")},
		{"factors that are null", json(`["password"]`, `null`)},
		{"an empty list of factors", json(`["password"]`, `[]`)},
		{"an empty factor", json(`["password"]`, `[""]`)},
		{"an empty factor after a factor", json(`["password"]`, `["password",""]`)},
		{"a creation after the year 9999", json(`"2026-11-08T01:02:03.456789Z"`, beyond)},
		{"an authentication after the year 9999", json(`"2026-11-08T01:03:03.456789Z"`, beyond)},
		{"a last request after the year 9999", json(`"2026-11-08T01:04:03.456789Z"`, beyond)},
		{"credentials after the year 9999", json(`"2026-11-08T00:02:03.456789Z"`, beyond)},
		{"a creation before the year 0", json(`"2026-11-08T01:02:03.456789Z"`, before)},
		{"credentials before the year 0", json(`"2026-11-08T00:02:03.456789Z"`, before)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeSession(key, []byte(tt.data))
			if err == nil || err.Error() != sessInvalid(key) || !reflect.DeepEqual(got, sessionRow{}) {
				t.Errorf("decodeSession() = %+v, %v, want only the error %q", got, err, sessInvalid(key))
			}
		})
	}
}

// TestSessionRowPrinting checks that fmt prints nothing of a session row but its account.
func TestSessionRowPrinting(t *testing.T) {
	s := sessTestRow()
	stored := storedSession{key: sessKey("row"), sessionRow: s}
	want := `session row of "` + testUserID + `"`
	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		for _, v := range []any{s, &s, stored, &stored} {
			if got := fmt.Sprintf(verb, v); got != want && got != "&"+want {
				t.Errorf("Sprintf(%q) of a %T = %q, want %q", verb, v, got, want)
			}
		}
	}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
		got := fmt.Sprintf(verb, []sessionRow{s})
		if strings.Contains(got, "2026") || strings.Contains(got, "password") || !strings.Contains(got, testUserID) {
			t.Errorf("Sprintf(%q) of a list of rows = %q, want the account and nothing more", verb, got)
		}
	}
}

// FuzzDecodeSession checks that every error is the one text, and that a row that is read can be written again in the one
// form, which reads as the same row.
func FuzzDecodeSession(f *testing.F) {
	for _, s := range []string{
		sessTestJSON, "", "null", "{}", "[]", sessTestJSON + "\n", " " + sessTestJSON,
		strings.Replace(sessTestJSON, `"account"`, `"account":"`+testUserID+`","account"`, 1),
		strings.Replace(sessTestJSON, `"factors"`, `"extra":1,"factors"`, 1),
		strings.Replace(sessTestJSON, `["password"]`, `[]`, 1),
		strings.Replace(sessTestJSON, `["password"]`, `["password","totp"]`, 1),
		strings.Replace(sessTestJSON, `"2026-11-08T01:02:03.456789Z"`, `"2026-11-08T10:02:03.456789+09:00"`, 1),
		strings.Replace(sessTestJSON, `"2026-11-08T01:02:03.456789Z"`, `"9999-12-31T23:59:59-01:00"`, 1),
		strings.Replace(sessTestJSON, `"credentialsChangedAt":"2026-11-08T00:02:03.456789Z",`, "", 1),
	} {
		f.Add([]byte(s))
	}
	key := sessKey("fuzz")
	f.Fuzz(func(t *testing.T, data []byte) {
		s, err := decodeSession(key, data)
		if err != nil {
			if err.Error() != sessInvalid(key) {
				t.Fatalf("decodeSession() = %v, want %q", err, sessInvalid(key))
			}
			return
		}
		enc, err := encodeSession(s)
		if err != nil {
			t.Fatalf("encodeSession() of the row read from %q = %v", data, err)
		}
		again, err := decodeSession(key, enc)
		if err != nil {
			t.Fatalf("decodeSession() of %q, which encodeSession wrote for the row read from %q = %v", enc, data, err)
		}
		if !sameSessionRow(again, s) {
			t.Fatalf("the row read from %q and the row read from %q differ", data, enc)
		}
		if enc2, err := encodeSession(again); err != nil || !bytes.Equal(enc, enc2) {
			t.Fatalf("encodeSession() writes %q and then %q, %v, want one form", enc, enc2, err)
		}
	})
}

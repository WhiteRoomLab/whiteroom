package account

import (
	"encoding/json/v2"
	"fmt"
	"slices"
	"time"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
)

// sessionRow is the value of a session in the table sessions of the store, under the key that sessionKey makes of its
// token: JSON that encodeSession writes in one form and decodeSession reads in any form that has the same keys, types
// and values. It holds no token, and nothing of the request that made the session. Its keys are the stored format,
// which changes only with a new schema of the table (dbschema.TableVersion).
type sessionRow struct {
	Account         string    `json:"account"`
	CreatedAt       time.Time `json:"createdAt"`
	AuthenticatedAt time.Time `json:"authenticatedAt"`
	LastSeenAt      time.Time `json:"lastSeenAt"`
	// CredentialsChangedAt is the value of the account when the session was made, which the session ends without.
	CredentialsChangedAt time.Time `json:"credentialsChangedAt,omitzero"`
	Factors              []Factor  `json:"factors"`
}

// String and GoString keep what fmt prints of a row to the account.
func (s sessionRow) String() string {
	return fmt.Sprintf("session row of %q", s.Account)
}

func (s sessionRow) GoString() string {
	return s.String()
}

// encodeSession writes s in the one form that the operations write, with its times in UTC.
func encodeSession(s sessionRow) ([]byte, error) {
	s.CreatedAt = s.CreatedAt.UTC()
	s.AuthenticatedAt = s.AuthenticatedAt.UTC()
	s.LastSeenAt = s.LastSeenAt.UTC()
	s.CredentialsChangedAt = s.CredentialsChangedAt.UTC()
	return json.Marshal(s)
}

// decodeSession reads the row of the session with the key. Unknown and duplicate keys, a value of the wrong type,
// invalid UTF-8 and data after the row fail it, and so does a row that check refuses. Its error shows nothing of data.
func decodeSession(key string, data []byte) (sessionRow, error) {
	var s sessionRow
	if err := json.Unmarshal(data, &s, json.RejectUnknownMembers(true)); err != nil || !s.check() {
		return sessionRow{}, fmt.Errorf("sessions %q: invalid value", key)
	}
	return s, nil
}

// check reports whether s has the stored format: the ID of a user, three times that are set, at least one factor and no
// factor that is empty, and times in the years that encodeSession can write, so that a row that is read can be written
// again. What the factors are, and whether the account exists, are for the operations to see.
func (s sessionRow) check() bool {
	if content.CheckID(content.RefUser, s.Account) != nil {
		return false
	}
	if s.CreatedAt.IsZero() || s.AuthenticatedAt.IsZero() || s.LastSeenAt.IsZero() {
		return false
	}
	if len(s.Factors) == 0 || slices.Contains(s.Factors, "") {
		return false
	}
	return inYears(s.CreatedAt) && inYears(s.AuthenticatedAt) && inYears(s.LastSeenAt) && inYears(s.CredentialsChangedAt)
}

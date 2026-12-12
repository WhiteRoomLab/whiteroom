package dbserver

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/dbwire"
	"github.com/WhiteRoomLab/whiteroom/internal/logdb"
)

func TestSafeText(t *testing.T) {
	pe := &fs.PathError{Op: "sync", Path: "data/logdb/log/0000000000000001-0000000000000001.log", Err: syscall.EIO}
	le := &os.LinkError{Op: "rename", Old: "data/logdb/objects/ab/.tmp-1", New: "data/logdb/objects/ab/abcd", Err: syscall.EXDEV}
	ce := &logdb.CorruptError{Path: "data/logdb/log/x.log", Offset: 12, Reason: "bad CRC"}
	ve := &logdb.VersionError{Path: "data/logdb/head", Version: 9, Known: 1}
	objectText := "object " + strings.Repeat("ab", 32) + ": the data has the hash " + strings.Repeat("cd", 32)
	he := &logdb.HashError{Hash: filled(0xab), Got: filled(0xcd)}
	tl := &logdb.TooLargeError{Size: 300000000, Max: 268435446}
	mf := &logdb.MissingFileError{Path: "data/logdb/objects/ab/" + strings.Repeat("ab", 32)}
	sd := &logdb.StateDiffError{Name: "data/logdb", Detail: `table 2, key "` + secret + `": "` + secret + `" in the log`}
	tooLarge := "the transaction is too large: 300000000 bytes (max 268435446)"
	missing := "data/logdb/objects/ab/" + strings.Repeat("ab", 32) + ": missing file"
	differs := "data/logdb: the state in memory differs from the log"
	cut := differs + " (the detail is not sent: it may hold values of rows)"
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"nothing", nil, ""},
		{"a path error", pe, pe.Error()},
		{"a path error that something wraps", fmt.Errorf("key %q: %w", secret, pe), pe.Error()},
		{"a link error", le, le.Error()},
		{"a damaged file", ce, ce.Error()},
		{"a damaged file that something wraps", fmt.Errorf("%s: %w", secret, ce), ce.Error()},
		{"a file of a newer format", ve, ve.Error()},
		{"a file of an object that a repair drops", &logdb.CorruptError{Path: "data/logdb/objects/ab/" + strings.Repeat("ab", 32), Offset: -1,
			Reason: objectText + "; a repair drops it"}, "data/logdb/objects/ab/" + strings.Repeat("ab", 32) + ": corrupt: " + objectText +
			"; a repair drops it"},
		{"a sync that failed", fmt.Errorf("%w: %w", logdb.ErrFailed, pe), pe.Error()},
		{"a sync that failed, with a cause that is not known", fmt.Errorf("%w: %w", logdb.ErrFailed, errors.New(secret)), "the engine failed"},
		{"an object that has not its hash", he, objectText},
		{"an object that has not its hash, that something wraps", fmt.Errorf("%s: %w", secret, he), objectText},
		{"the sentence of an object that has not its hash, as plain text", errors.New(objectText), "the engine failed"},
		{"the size of a transaction", tl, tooLarge},
		{"the size of a transaction, that something wraps", fmt.Errorf("%s: %w", secret, tl), tooLarge},
		{"the sentence of the size, as plain text", errors.New(tooLarge), "the engine failed"},
		{"a file of an object that is gone", mf, missing},
		{"a file of an object that is gone, that something wraps", fmt.Errorf("%s: %w", secret, mf), missing},
		{"the sentence of a file that is gone, as plain text", errors.New(missing), "the engine failed"},
		{"a state that differs from the log", sd, cut},
		{"a state that differs from the log, that something wraps", fmt.Errorf("%s: %w", secret, sd), cut},
		{"a state that differs, a difference of the objects",
			&logdb.StateDiffError{Name: "data/logdb", Detail: "object ab: at 4 of segment 1"}, cut},
		{"the sentence of a state that differs, as plain text", errors.New(differs + ": table 2, key " + secret), "the engine failed"},
		{"an error of the engine before an error of the OS", errors.Join(pe, he), objectText},
		{"an error that nothing knows", errors.New("table 2, key " + secret), "the engine failed"},
		{"a joined error", errors.Join(errors.New(secret), pe), pe.Error()},
		{"the error of a failed sync alone", logdb.ErrFailed, "the engine failed"},
		{"an error that is not of a context", fmt.Errorf("%s: %w", secret, errors.ErrUnsupported), "the engine failed"},
		{"a sentence of the daemon's own", &refusal{dbwire.CodeFailed, "a sentence"}, "a sentence"},
		{"the same that something wraps", fmt.Errorf("%s: %w", secret, &refusal{dbwire.CodeFailed, "a sentence"}), "a sentence"},
		{"the end of a context", fmt.Errorf("%s: %w", secret, context.Canceled), "context canceled"},
		{"the time of a context", fmt.Errorf("%s: %w", secret, context.DeadlineExceeded), "context deadline exceeded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := safeText(tc.err)
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
			if strings.Contains(got, secret) {
				t.Errorf("the text holds the secret: %q", got)
			}
		})
	}
}

func filled(b byte) [32]byte {
	var h [32]byte
	for i := range h {
		h[i] = b
	}
	return h
}

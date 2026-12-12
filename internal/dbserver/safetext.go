package dbserver

import (
	"context"
	"errors"
	"io/fs"
	"os"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb"
)

// safeText returns the text of err for a reply or a log line. It is the text of an error of the engine that names only
// paths, hashes and numbers: an object whose data has another hash, a transaction that is too large, a file of the
// engine that is gone; the text of an error of the OS, of a damaged file or of a file of a format version that the
// engine does not read, which name paths, sizes and offsets; of a sync that failed, the same for its cause; or the
// sentence of the engine's Verify for a state that differs from the log, whose detail, which may hold values of rows,
// is cut; or a sentence of the daemon's own (a refusal), or the end of a context. Any other error becomes a fixed
// sentence.
func safeText(err error) string {
	if err == nil {
		return ""
	}
	var (
		he *logdb.HashError
		tl *logdb.TooLargeError
		mf *logdb.MissingFileError
		sd *logdb.StateDiffError
	)
	switch {
	case errors.As(err, &he):
		return he.Error()
	case errors.As(err, &tl):
		return tl.Error()
	case errors.As(err, &mf):
		return mf.Error()
	case errors.As(err, &sd):
		return sd.WithoutDetail() + " (the detail is not sent: it may hold values of rows)"
	}
	var (
		pe *fs.PathError
		le *os.LinkError
		ce *logdb.CorruptError
		ve *logdb.VersionError
		rf *refusal
	)
	switch {
	case errors.As(err, &rf): // a sentence of the daemon's own
		return rf.msg
	case errors.Is(err, context.Canceled):
		return context.Canceled.Error()
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded.Error()
	case errors.As(err, &ce):
		return ce.Error()
	case errors.As(err, &ve):
		return ve.Error()
	case errors.As(err, &pe):
		return pe.Error()
	case errors.As(err, &le):
		return le.Error()
	}
	return "the engine failed"
}

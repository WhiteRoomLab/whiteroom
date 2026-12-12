package logdb

import (
	"errors"
	"fmt"
)

// CorruptError reports damage in a file of the engine. Offset is that of the record in a segment, or -1 when the
// problem is in a whole file or its header.
type CorruptError struct {
	Path   string
	Offset int64
	Reason string
}

func (e *CorruptError) Error() string {
	if e.Offset < 0 {
		return e.Path + ": corrupt: " + e.Reason
	}
	return fmt.Sprintf("%s: corrupt at offset %d: %s", e.Path, e.Offset, e.Reason)
}

// VersionError reports a file of a format version that this program does not read: newer than Known, or older than the
// version before Known. The engine refuses it without changing a file.
type VersionError struct {
	Path           string
	Version, Known uint32
}

func (e *VersionError) Error() string {
	if e.Version < e.Known {
		return fmt.Sprintf("%s: format version %d, older than this program reads (%d and %d)",
			e.Path, e.Version, e.Known-1, e.Known)
	}
	return fmt.Sprintf("%s: format version %d, newer than this program knows (%d)", e.Path, e.Version, e.Known)
}

var (
	// ErrFailed is the error of every Update after a Sync of the engine failed, and of Open when one of its Syncs
	// fails. The page cache may then show changes that never reach the disk, which a store opened again
	// before a restart of the machine would take as durable.
	ErrFailed   = errors.New("the store has stopped after a sync failed; restart the machine before opening it again")
	ErrReadOnly = errors.New("read-only transaction")

	errEnded  = errors.New("the transaction has ended")
	errClosed = errors.New("the store is closed")
)

// TooLargeError reports a transaction over the limit of a commit.
type TooLargeError struct {
	Size, Max int
}

func (e *TooLargeError) Error() string {
	return fmt.Sprintf("the transaction is too large: %d bytes (max %d)", e.Size, e.Max)
}

// MissingFileError reports a file of the engine that is gone. It is damage, so it does not wrap fs.ErrNotExist.
type MissingFileError struct {
	Path string
}

func (e *MissingFileError) Error() string {
	return e.Path + ": missing file"
}

// HashError reports an object whose data has another hash than its name.
type HashError struct {
	Hash, Got [32]byte
}

func (e *HashError) Error() string {
	return fmt.Sprintf("object %x: the data has the hash %x", e.Hash[:], e.Got[:])
}

const stateDiffText = "the state in memory differs from the log"

// StateDiffError reports that the state in memory differs from the log. Detail may hold keys and values of rows.
type StateDiffError struct {
	Name, Detail string
}

func (e *StateDiffError) Error() string {
	return e.WithoutDetail() + ": " + e.Detail
}

// WithoutDetail is the text of the error without Detail.
func (e *StateDiffError) WithoutDetail() string {
	return e.Name + ": " + stateDiffText
}

func tooLarge(n int) error {
	return &TooLargeError{Size: n, Max: maxCommit()}
}

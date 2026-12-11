package logdb

import "strings"

// WriterLock is the lock that the writer holds, relative to the directory of a store.
const WriterLock = "lock/writer"

// CheckpointFile is the checkpoint, relative to the directory of a store.
const CheckpointFile = "checkpoint"

const checkpointTempPrefix = ".tmp-checkpoint-"

// IsCheckpointFile reports whether name, relative to the directory of a store, is the checkpoint or a temporary file
// of one, which only the checkpoint writes.
func IsCheckpointFile(name string) bool {
	return name == CheckpointFile || strings.HasPrefix(name, checkpointTempPrefix)
}

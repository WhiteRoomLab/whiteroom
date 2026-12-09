package logdb

import "github.com/WhiteRoomLab/whiteroom/internal/logdb/vfs"

// reader holds what reading the files of a store needs: Verify, Inspect and Salvage read through it, with no DB.
type reader struct {
	fsys    vfs.FS
	codec   codec // of the impl that the store runs
	handles *handles
}

package logdb

import (
	"errors"
	"fmt"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/vfs"
)

// headWriter writes the file head, for Inspect: a slot for each update, in turn, with WriteAt and no Sync.
type headWriter struct {
	c       codec
	f       vfs.File
	counter uint64 // of the next slot
	both    bool   // the file has no valid slot, or a slot of the previous version: both are written
}

func headOf(st *state, counter uint64) headSlot {
	return headSlot{version: currentVersion(), counter: counter, gen: st.gen, seg: st.seg, end: st.end, seq: st.seq,
		crc: st.lastCRC}
}

func (h *headWriter) write(st *state) error {
	if h.both {
		if err := h.f.Truncate(headSize); err != nil {
			return err
		}
		// The counters go on, so that a check that sees one new slot and one old one takes the new one.
		first, second := headOf(st, h.counter), headOf(st, h.counter+1)
		if h.counter%2 == 1 {
			first, second = second, first
		}
		if err := writeAt(h.f, h.c.appendHeadSlot(h.c.appendHeadSlot(nil, first), second), 0); err != nil {
			return err
		}
		h.counter, h.both = h.counter+2, false
		return nil
	}
	// After a failed write the same slot is written again, so that the other one stays valid.
	if err := writeAt(h.f, h.c.appendHeadSlot(nil, headOf(st, h.counter)), int64(h.counter%2)*headSlotSize); err != nil {
		return err
	}
	h.counter++
	return nil
}

// readHead returns the valid slot with the larger counter of the file head at path, open in f, and whether a slot of
// it is of the version before this program's.
func readHead(c codec, f vfs.File, path string) (headSlot, bool, error) {
	info, err := f.Stat()
	if err != nil {
		return headSlot{}, false, err
	}
	b := make([]byte, min(info.Size(), headSize))
	if err := readAt(f, b, 0, path); err != nil {
		return headSlot{}, false, err
	}
	s, older, err := c.parseHead(path, b)
	var ve *VersionError
	if info.Size() != int64(len(b)) && !errors.As(err, &ve) {
		return headSlot{}, older, corruptFile(path, fmt.Sprintf("has %d bytes, want %d", info.Size(), headSize))
	}
	return s, older, err
}

// atHead reports whether the last record of st is the one that the slot h of head names.
func atHead(st *state, h headSlot) bool {
	return st.gen == h.gen && st.seq == h.seq && st.seg == h.seg && st.end == h.end && st.lastCRC == h.crc
}

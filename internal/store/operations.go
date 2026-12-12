package store

import (
	"errors"
	"fmt"
)

// maxOperationID is the largest ID of an operation, in bytes.
const maxOperationID = 256

func checkOperationID(id string) error {
	switch {
	case id == "":
		return errors.New("invalid operation ID: it is empty")
	case len(id) > maxOperationID:
		return fmt.Errorf("invalid operation ID: it has %d bytes (max %d)", len(id), maxOperationID)
	}
	return nil
}

// Operation returns the data that PutOperation has saved for the operation id, and whether there are any. The store
// keeps them for the save operations, which record what they have done to answer a retry; their ID and data are theirs.
func (t *Tx) Operation(id string) ([]byte, bool, error) {
	if err := t.check(false); err != nil {
		return nil, false, err
	}
	if err := checkOperationID(id); err != nil {
		return nil, false, err
	}
	data, ok, err := t.b.rowGet(rowOperations, []byte(id))
	if err != nil || !ok {
		return nil, false, err
	}
	return append([]byte{}, data...), true, nil
}

// PutOperation saves data for the operation id, in place of what it had.
func (t *Tx) PutOperation(id string, data []byte) error {
	if err := t.check(true); err != nil {
		return err
	}
	if err := checkOperationID(id); err != nil {
		return err
	}
	return t.b.rowPut(rowOperations, []byte(id), data)
}

// Operations calls fn with the ID and the data of each operation that PutOperation has saved, in the order of the IDs,
// until fn returns false. It works in a View too. The data are a copy that fn may keep, and fn may call DeleteOperation:
// the scan sees the operations as they were when it began. A key that is not an operation ID fails it. The store does not
// read the data: the caller that wrote them decides which operations to delete.
func (t *Tx) Operations(fn func(id string, data []byte) bool) error {
	if err := t.check(false); err != nil {
		return err
	}
	var rerr error
	if err := t.b.rowScan(rowOperations, nil, func(key, value []byte) bool {
		id := string(key)
		if checkOperationID(id) != nil {
			rerr = invalidKey(rowOperations, key)
			return false
		}
		return fn(id, append([]byte{}, value...))
	}); err != nil {
		return err
	}
	return rerr
}

// DeleteOperation deletes the data of the operation id. If there are none, it does nothing.
func (t *Tx) DeleteOperation(id string) error {
	if err := t.check(true); err != nil {
		return err
	}
	if err := checkOperationID(id); err != nil {
		return err
	}
	if _, ok, err := t.b.rowGet(rowOperations, []byte(id)); err != nil || !ok {
		return err
	}
	return t.b.rowDelete(rowOperations, []byte(id))
}

package dbclient

import (
	"errors"
	"fmt"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/dbwire"
)

// TestAddOpTooLarge checks the two errors of an op that the transaction cannot take: each matches ErrTooLarge, has the
// sentence that internal/dbserver/limits.go looks for, and leaves the transaction as it was.
func TestAddOpTooLarge(t *testing.T) {
	op := dbwire.Op{Kind: dbwire.OpPut, Table: 2, Key: []byte("k"), Value: make([]byte, 100)}

	t.Run("bytes", func(t *testing.T) {
		tx := &Tx{commitMax: 2*op.Size() + 10}
		for i := range 2 {
			if err := tx.addOp(op); err != nil {
				t.Fatalf("addOp %d = %v, want nil", i, err)
			}
		}
		err := tx.addOp(op)
		want := fmt.Sprintf("the transaction is too large: %d bytes (max %d)", 3*op.Size(), tx.commitMax)
		if err == nil || err.Error() != want || !errors.Is(err, ErrTooLarge) {
			t.Errorf("addOp over the limit = %v, matches ErrTooLarge: %v, want the error %q that matches", err, errors.Is(err, ErrTooLarge), want)
		}
		if len(tx.ops) != 2 || tx.size != 2*op.Size() {
			t.Errorf("the transaction has %d ops and %d bytes, want 2 and %d", len(tx.ops), tx.size, 2*op.Size())
		}
	})

	t.Run("ops", func(t *testing.T) {
		tx := &Tx{commitMax: 1 << 40, ops: make([]dbwire.Op, dbwire.MaxCommitOps)}
		err := tx.addOp(op)
		want := fmt.Sprintf("the transaction has too many ops: more than %d", dbwire.MaxCommitOps)
		if err == nil || err.Error() != want || !errors.Is(err, ErrTooLarge) {
			t.Errorf("addOp over the most ops = %v, matches ErrTooLarge: %v, want the error %q that matches", err, errors.Is(err, ErrTooLarge), want)
		}
		if len(tx.ops) != dbwire.MaxCommitOps {
			t.Errorf("the transaction has %d ops, want %d", len(tx.ops), dbwire.MaxCommitOps)
		}
	})

	t.Run("other errors", func(t *testing.T) {
		if errors.Is(errors.New("the transaction is too large: 2 bytes (max 1)"), ErrTooLarge) {
			t.Error("an error that only has the text matches ErrTooLarge")
		}
		if errors.Is(ErrReadOnly, ErrTooLarge) || errors.Is(ErrUnavailable, ErrTooLarge) {
			t.Error("ErrReadOnly or ErrUnavailable matches ErrTooLarge")
		}
	})
}

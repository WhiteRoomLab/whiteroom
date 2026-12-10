package store

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// digest returns the SHA-256 of hash, which Version.Hash and Revision.Hash have.
func digest(hash string) ([sha256.Size]byte, error) {
	var d [sha256.Size]byte
	if err := checkHash(hash); err != nil {
		return d, err
	}
	_, err := hex.Decode(d[:], []byte(strings.TrimPrefix(hash, "sha256:")))
	return d, err
}

// hashText returns the hash of Version.Hash and Revision.Hash of the SHA-256 sum.
func hashText(sum []byte) string {
	return "sha256:" + hex.EncodeToString(sum)
}

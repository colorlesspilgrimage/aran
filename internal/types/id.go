package types

import (
	"crypto/rand"
	"encoding/base32"
)

// ID is a prefixed, URL-safe identifier: "<prefix>_<26 chars base32>".
type ID string

var idEnc = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

// NewID returns a random id with the given prefix (e.g. "inv").
func NewID(prefix string) ID {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("types: crypto/rand failed: " + err.Error())
	}
	return ID(prefix + "_" + idEnc.EncodeToString(b[:]))
}

func (id ID) String() string { return string(id) }
func (id ID) Valid() bool    { return len(id) > 4 }

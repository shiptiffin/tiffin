// Package ids makes sortable, prefixed identifiers like "chg_01J9Z3...".
//
// The body is a ULID: 48 bits of milliseconds then 80 random bits, in
// Crockford base32. IDs sort by creation time and are safe in URLs.
package ids

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"time"
)

const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// New returns prefix + "_" + a 26-char ULID.
func New(prefix string) string {
	return NewAt(prefix, time.Now())
}

// NewAt is New for a time the caller also records, so the ID and the
// record's time agree to the millisecond (and sort the same).
func NewAt(prefix string, t time.Time) string {
	return prefix + "_" + ulid(t)
}

// From is NewAt for something that must get the same ID whenever it is made
// again: the random part comes from seed.
func From(prefix string, t time.Time, seed string) string {
	h := sha256.Sum256([]byte(seed))
	return prefix + "_" + encode(t, h[:10])
}

func ulid(t time.Time) string {
	var r [10]byte
	_, _ = rand.Read(r[:])
	return encode(t, r[:])
}

func encode(t time.Time, rest []byte) string {
	var b [16]byte
	ms := uint64(t.UnixMilli())
	binary.BigEndian.PutUint16(b[0:2], uint16(ms>>32))
	binary.BigEndian.PutUint32(b[2:6], uint32(ms))
	copy(b[6:], rest)
	// 128 bits -> 26 base32 chars (the first char carries 3 bits).
	var out [26]byte
	var acc uint64
	var bits uint
	i := 25
	for j := 15; j >= 0; j-- {
		acc |= uint64(b[j]) << bits
		bits += 8
		for bits >= 5 && i >= 0 {
			out[i] = alphabet[acc&31]
			acc >>= 5
			bits -= 5
			i--
		}
	}
	if i >= 0 {
		out[i] = alphabet[acc&31]
	}
	return string(out[:])
}

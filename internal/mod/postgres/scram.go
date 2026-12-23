package postgres

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha256"
	"encoding/base64"
	"strconv"
	"strings"
)

// scramMatches reports whether a role's stored password (pg_authid's
// SCRAM-SHA-256$<iterations>:<salt>$<StoredKey>:<ServerKey>) is pw.
func scramMatches(stored, pw string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 3 || parts[0] != "SCRAM-SHA-256" {
		return false
	}
	iter, salt64, ok := strings.Cut(parts[1], ":")
	key64, _, ok2 := strings.Cut(parts[2], ":")
	n, err := strconv.Atoi(iter)
	salt, err2 := base64.StdEncoding.DecodeString(salt64)
	want, err3 := base64.StdEncoding.DecodeString(key64)
	if !ok || !ok2 || err != nil || err2 != nil || err3 != nil || n < 1 {
		return false
	}
	salted, err := pbkdf2.Key(sha256.New, pw, salt, n, sha256.Size)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, salted)
	mac.Write([]byte("Client Key"))
	got := sha256.Sum256(mac.Sum(nil))
	return hmac.Equal(got[:], want)
}

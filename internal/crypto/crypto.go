// Package crypto provides the primitive operations mdart needs:
// unguessable document ids, password hashing for the optional per-doc gate,
// and HMAC cookie signing for the unlock session.
package crypto

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	idBytes    = 16 // 128 bits -> 26-char base32 id
	maxIDLen   = 64
	argTime    = 1
	argMemory  = 64 * 1024 // 64 MiB
	argThreads = 4
	argKeyLen  = 32
)

// NewID returns a fresh unguessable document id: 128 random bits encoded as
// lowercase base32 (26 characters, no padding).
func NewID() (string, error) {
	b := make([]byte, idBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)), nil
}

// NormalizeID trims whitespace and lowercases an id for case-insensitive lookup.
func NormalizeID(id string) string {
	return strings.ToLower(strings.TrimSpace(id))
}

// ValidID reports whether id is a safe normalized document id:
// 1..64 chars, starting with [a-z0-9], remaining chars in [a-z0-9_-].
func ValidID(id string) bool {
	if len(id) == 0 || len(id) > maxIDLen {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		isAlnum := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if i == 0 && !isAlnum {
			return false
		}
		if !isAlnum && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

// EqualSecret compares two secrets in constant time without leaking length.
func EqualSecret(a, b string) bool {
	ha := sha256.Sum256([]byte(a))
	hb := sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(ha[:], hb[:]) == 1
}

// Fingerprint returns a short non-secret tag derived from s (used to bind unlock
// cookies to the document's current password hash).
func Fingerprint(s string) string {
	sum := sha256.Sum256([]byte(s))
	return base64.RawURLEncoding.EncodeToString(sum[:16])
}

// HashPassword returns a storable representation of pw using argon2id with
// fixed parameters: "saltB64:hashB64" (raw std base64, no padding).
func HashPassword(pw string) (string, error) {
	if pw == "" {
		return "", errors.New("password is empty")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(pw), salt, argTime, argMemory, argThreads, argKeyLen)
	enc := base64.RawStdEncoding
	return enc.EncodeToString(salt) + ":" + enc.EncodeToString(key), nil
}

// VerifyPassword reports whether pw matches a stored HashPassword value.
func VerifyPassword(stored, pw string) bool {
	saltB64, hashB64, ok := strings.Cut(stored, ":")
	if !ok {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(saltB64)
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(hashB64)
	if err != nil {
		return false
	}
	got := argon2.IDKey([]byte(pw), salt, argTime, argMemory, argThreads, argKeyLen)
	return subtle.ConstantTimeCompare(got, want) == 1
}

// Sign returns the HMAC-SHA256 of msg under secret, raw-url-base64 encoded.
func Sign(secret []byte, msg string) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(msg))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// Verify reports whether sig is the valid HMAC-SHA256 of msg under secret.
func Verify(secret []byte, msg, sig string) bool {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(msg))
	expected := mac.Sum(nil)
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil {
		return false
	}
	return hmac.Equal(expected, got)
}

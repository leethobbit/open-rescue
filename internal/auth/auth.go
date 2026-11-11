// Package auth holds password hashing, random tokens, setup codes and a small
// login rate limiter. Everything here is stdlib-only.
package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultIterations follows the OWASP recommendation for PBKDF2-HMAC-SHA256.
const DefaultIterations = 600_000

// MinPasswordLen is deliberately modest and has no composition rules: the
// users are volunteers, and length beats symbol rules (NIST SP 800-63B).
const MinPasswordLen = 8

var ErrMismatch = errors.New("password does not match")

// Hasher hashes and verifies passwords. Iterations is stored in each hash, so
// lowering it in tests does not affect verifying production hashes.
type Hasher struct {
	Iterations int
}

// Hash returns "pbkdf2-sha256$<iter>$<salt b64>$<key b64>".
func (h Hasher) Hash(password string) (string, error) {
	iter := h.Iterations
	if iter <= 0 {
		iter = DefaultIterations
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("reading salt: %w", err)
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, iter, 32)
	if err != nil {
		return "", fmt.Errorf("deriving key: %w", err)
	}
	enc := base64.RawStdEncoding
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", iter, enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

// Verify returns nil when password matches encoded, ErrMismatch when it does
// not, and another error when encoded is malformed.
func (h Hasher) Verify(encoded, password string) error {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return errors.New("unrecognized password hash format")
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter <= 0 {
		return errors.New("bad iteration count in password hash")
	}
	enc := base64.RawStdEncoding
	salt, err := enc.DecodeString(parts[2])
	if err != nil {
		return fmt.Errorf("decoding salt: %w", err)
	}
	want, err := enc.DecodeString(parts[3])
	if err != nil {
		return fmt.Errorf("decoding key: %w", err)
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iter, len(want))
	if err != nil {
		return fmt.Errorf("deriving key: %w", err)
	}
	if subtle.ConstantTimeCompare(got, want) != 1 {
		return ErrMismatch
	}
	return nil
}

// NewToken returns a URL-safe random token (256 bits) and the SHA-256 hex hash
// to store. Only the hash is ever written to the database.
func NewToken() (token, hash string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", fmt.Errorf("reading token bytes: %w", err)
	}
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, HashToken(token), nil
}

// HashToken hashes a session or invite token for storage and lookup.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// setupAlphabet omits look-alike characters (0/O, 1/I/L) because the setup code
// is read off a console window and typed by hand.
const setupAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

// NewSetupCode returns a code formatted "XXXX-XXXX".
func NewSetupCode() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("reading setup code bytes: %w", err)
	}
	out := make([]byte, 0, 9)
	for i, v := range b {
		if i == 4 {
			out = append(out, '-')
		}
		out = append(out, setupAlphabet[int(v)%len(setupAlphabet)])
	}
	return string(out), nil
}

// SetupCodeMatches compares codes ignoring case, spaces and dashes, in constant time.
func SetupCodeMatches(want, got string) bool {
	norm := func(s string) []byte {
		s = strings.ToUpper(s)
		s = strings.NewReplacer("-", "", " ", "").Replace(s)
		return []byte(s)
	}
	w, g := norm(want), norm(got)
	return len(w) > 0 && subtle.ConstantTimeCompare(w, g) == 1
}

// Limiter blocks a key (client IP) after Max failures within Window, until the
// window since the first failure has passed.
type Limiter struct {
	Max    int
	Window time.Duration

	mu    sync.Mutex
	fails map[string]failState
}

type failState struct {
	count int
	first time.Time
}

func NewLimiter(max int, window time.Duration) *Limiter {
	return &Limiter{Max: max, Window: window, fails: map[string]failState{}}
}

// Allowed reports whether key may attempt a login now.
func (l *Limiter) Allowed(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	st, ok := l.fails[key]
	if !ok {
		return true
	}
	if now.Sub(st.first) > l.Window {
		delete(l.fails, key)
		return true
	}
	return st.count < l.Max
}

// Fail records a failed attempt for key.
func (l *Limiter) Fail(key string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	st, ok := l.fails[key]
	if !ok || now.Sub(st.first) > l.Window {
		st = failState{first: now}
	}
	st.count++
	l.fails[key] = st
	if len(l.fails) > 10_000 { // bound memory under a spray attack
		for k, v := range l.fails {
			if now.Sub(v.first) > l.Window {
				delete(l.fails, k)
			}
		}
	}
}

// Reset clears failures for key after a successful login.
func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, key)
}

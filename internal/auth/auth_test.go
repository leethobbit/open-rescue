package auth

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestHashVerify(t *testing.T) {
	h := Hasher{Iterations: 1000}
	enc, err := h.Hash("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(enc, "pbkdf2-sha256$1000$") {
		t.Fatalf("unexpected encoding %q", enc)
	}
	if err := h.Verify(enc, "correct horse"); err != nil {
		t.Errorf("verify correct password: %v", err)
	}
	if err := h.Verify(enc, "wrong horse"); !errors.Is(err, ErrMismatch) {
		t.Errorf("verify wrong password: got %v, want ErrMismatch", err)
	}
	// A hasher with different iterations still verifies: the count is in the hash.
	if err := (Hasher{Iterations: 5}).Verify(enc, "correct horse"); err != nil {
		t.Errorf("cross-iteration verify: %v", err)
	}
	if err := h.Verify("bcrypt$whatever", "x"); err == nil || errors.Is(err, ErrMismatch) {
		t.Errorf("malformed hash: got %v, want a format error", err)
	}
}

func TestTokens(t *testing.T) {
	tok, hash, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if len(tok) < 40 || HashToken(tok) != hash {
		t.Errorf("token %q hash mismatch", tok)
	}
	tok2, _, _ := NewToken()
	if tok == tok2 {
		t.Error("tokens repeat")
	}
}

func TestSetupCode(t *testing.T) {
	code, err := NewSetupCode()
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != 9 || code[4] != '-' {
		t.Fatalf("bad code shape %q", code)
	}
	cases := []struct {
		got  string
		want bool
	}{
		{code, true},
		{strings.ToLower(code), true},
		{strings.ReplaceAll(code, "-", " "), true},
		{"", false},
		{"AAAA-AAAA", code == "AAAA-AAAA"},
	}
	for _, c := range cases {
		if got := SetupCodeMatches(code, c.got); got != c.want {
			t.Errorf("SetupCodeMatches(%q, %q) = %v, want %v", code, c.got, got, c.want)
		}
	}
	if SetupCodeMatches("", "") {
		t.Error("empty codes must never match")
	}
}

func TestLimiter(t *testing.T) {
	l := NewLimiter(3, time.Minute)
	now := time.Now()
	for i := 0; i < 3; i++ {
		if !l.Allowed("ip", now) {
			t.Fatalf("blocked too early at attempt %d", i)
		}
		l.Fail("ip", now)
	}
	if l.Allowed("ip", now) {
		t.Error("not blocked after 3 failures")
	}
	if !l.Allowed("other", now) {
		t.Error("other key blocked")
	}
	if !l.Allowed("ip", now.Add(2*time.Minute)) {
		t.Error("still blocked after window")
	}
	l.Fail("ip", now)
	l.Reset("ip")
	if !l.Allowed("ip", now) {
		t.Error("blocked after reset")
	}
}

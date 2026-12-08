// Package auth provides password hashing, session tokens and a login throttle.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const (
	SessionTTL = 14 * 24 * time.Hour
	bcryptCost = 12
)

func HashPassword(pw string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(pw), bcryptCost)
	return string(b), err
}

const (
	MinPasswordLen = 10
	MaxPasswordLen = 72 // bcrypt ignores/rejects anything beyond 72 bytes
)

// ValidateNewPassword enforces the password policy. current and email are
// used to reject trivially related choices.
func ValidateNewPassword(newPw, current, email string) error {
	switch {
	case len(newPw) < MinPasswordLen:
		return fmt.Errorf("la contraseña debe tener al menos %d caracteres", MinPasswordLen)
	case len(newPw) > MaxPasswordLen:
		return fmt.Errorf("la contraseña no puede superar %d bytes", MaxPasswordLen)
	case newPw == current:
		return errors.New("la nueva contraseña debe ser distinta de la actual")
	case strings.EqualFold(newPw, email):
		return errors.New("la contraseña no puede ser tu correo")
	}
	return nil
}

func CheckPassword(hash, pw string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) == nil
}

// dummyHash lets us spend the same time when the email is unknown,
// so response timing doesn't reveal which emails exist.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("compte-dummy"), bcryptCost)

func BurnTime(pw string) { bcrypt.CompareHashAndPassword(dummyHash, []byte(pw)) }

// NewToken returns a random cookie token and the hash to store in the DB.
func NewToken() (token, hash string, err error) {
	b := make([]byte, 32)
	if _, err = rand.Read(b); err != nil {
		return "", "", err
	}
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, HashToken(token), nil
}

func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Throttle limits failed logins per key (email+IP): max failures per window.
type Throttle struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	fails  map[string][]time.Time
	now    func() time.Time
}

func NewThrottle(max int, window time.Duration) *Throttle {
	return &Throttle{max: max, window: window, fails: map[string][]time.Time{}, now: time.Now}
}

func (t *Throttle) recent(key string) []time.Time {
	cut := t.now().Add(-t.window)
	kept := t.fails[key][:0]
	for _, f := range t.fails[key] {
		if f.After(cut) {
			kept = append(kept, f)
		}
	}
	if len(kept) == 0 {
		delete(t.fails, key)
	} else {
		t.fails[key] = kept
	}
	return kept
}

// Blocked reports whether key has reached the failure limit.
func (t *Throttle) Blocked(key string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.recent(key)) >= t.max
}

func (t *Throttle) Fail(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.recent(key)
	t.fails[key] = append(t.fails[key], t.now())
}

func (t *Throttle) Reset(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.fails, key)
}

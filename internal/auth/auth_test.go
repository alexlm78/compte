package auth

import (
	"testing"
	"time"
)

func TestPasswordAndToken(t *testing.T) {
	h, err := HashPassword("s3cret-pass")
	if err != nil || !CheckPassword(h, "s3cret-pass") || CheckPassword(h, "other") {
		t.Fatalf("password check failed: %v", err)
	}
	tok, hash, _ := NewToken()
	if tok == "" || HashToken(tok) != hash || tok == hash {
		t.Fatal("token hashing mismatch")
	}
}

func TestThrottle(t *testing.T) {
	th := NewThrottle(3, time.Minute)
	now := time.Now()
	th.now = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		if th.Blocked("k") {
			t.Fatal("blocked too early")
		}
		th.Fail("k")
	}
	if !th.Blocked("k") {
		t.Fatal("should be blocked")
	}
	now = now.Add(2 * time.Minute)
	if th.Blocked("k") {
		t.Fatal("window should have expired")
	}
	th.Fail("k")
	th.Reset("k")
	if th.Blocked("k") {
		t.Fatal("reset failed")
	}
}

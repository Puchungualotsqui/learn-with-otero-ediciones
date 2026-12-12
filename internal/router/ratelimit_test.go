package router

import (
	"testing"
	"time"
)

func TestLoginLimiterBlocksAndResetsAfterWindow(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	limiter := newLoginLimiter(2, time.Minute, 5*time.Minute)
	limiter.now = func() time.Time { return now }

	key := "user|127.0.0.1"
	if allowed, _ := limiter.allow(key); !allowed {
		t.Fatal("first attempt should be allowed")
	}
	limiter.failure(key)
	limiter.failure(key)

	if allowed, retry := limiter.allow(key); allowed {
		t.Fatal("expected blocked attempt")
	} else if retry <= 0 {
		t.Fatalf("expected positive retry duration, got %s", retry)
	}

	now = now.Add(5*time.Minute + time.Second)
	if allowed, _ := limiter.allow(key); !allowed {
		t.Fatal("expected attempt after block to be allowed")
	}

	limiter.failure(key)
	now = now.Add(2 * time.Minute)
	limiter.failure(key)
	if allowed, _ := limiter.allow(key); !allowed {
		t.Fatal("expected window reset to allow the attempt")
	}

	limiter.success(key)
	if allowed, _ := limiter.allow(key); !allowed {
		t.Fatal("success should clear the limiter entry")
	}
}

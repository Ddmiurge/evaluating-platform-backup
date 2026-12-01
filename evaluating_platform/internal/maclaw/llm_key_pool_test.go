package maclaw

import (
	"errors"
	"testing"
	"time"
)

func TestResolveLLMAPIKeysDedupAndEnvPool(t *testing.T) {
	t.Setenv("MACLAW_LLM_API_KEY_POOL", "key-2, key-3 , key-1")
	got := ResolveLLMAPIKeys("key-1, key-2 ")
	want := []string{"key-1", "key-2", "key-3"}
	if len(got) != len(want) {
		t.Fatalf("len=%d, want %d (%v)", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got[%d]=%q, want %q", i, got[i], want[i])
		}
	}
}

func TestLLMKeyPoolRoundRobinAndCooldown(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	pool := NewLLMKeyPool()
	pool.now = func() time.Time { return now }

	keys := []string{"k1", "k2", "k3"}

	// Round-robin across healthy keys.
	if got := pool.PickKey(keys); got != "k1" {
		t.Fatalf("first pick = %q, want k1", got)
	}
	if got := pool.PickKey(keys); got != "k2" {
		t.Fatalf("second pick = %q, want k2", got)
	}
	if got := pool.PickKey(keys); got != "k3" {
		t.Fatalf("third pick = %q, want k3", got)
	}

	// Put k1 into cooldown; next picks should skip k1.
	pool.MarkRateLimited("k1", 30*time.Second)
	for i := 0; i < 4; i++ {
		if got := pool.PickKey(keys); got == "k1" {
			t.Fatalf("cooling key k1 was picked on iteration %d", i)
		}
	}

	// Put all keys into cooldown with different expiry times; pick earliest-expiring (k2).
	pool.MarkRateLimited("k2", 10*time.Second)
	pool.MarkRateLimited("k3", 20*time.Second)
	if got := pool.PickKey(keys); got != "k2" {
		t.Fatalf("all-cooling fallback = %q, want earliest-expiring k2", got)
	}

	// Advance clock past k2 expiry; k2 is healthy again while k1/k3 remain cooling.
	now = now.Add(15 * time.Second)
	if got := pool.PickKey(keys); got != "k2" {
		t.Fatalf("after k2 expiry pick = %q, want k2", got)
	}
}

func TestIsUpstreamRateLimitError(t *testing.T) {
	cases := []struct {
		err  error
		want bool
	}{
		{nil, false},
		{errors.New("context deadline exceeded"), false},
		{errors.New("judge model returned status 429: rate limited"), true},
		{errors.New("HTTP 429 Too Many Requests"), true},
		{errors.New("upstream rate limit exceeded"), true},
	}
	for _, tc := range cases {
		if got := isUpstreamRateLimitError(tc.err); got != tc.want {
			t.Errorf("isUpstreamRateLimitError(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}

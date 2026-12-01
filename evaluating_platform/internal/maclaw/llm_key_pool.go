package maclaw

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const defaultLLMKeyCooldown = 30 * time.Second

// LLMKeyPool distributes upstream LLM requests across multiple API keys
// (configured via comma-separated keys in provider.Key or MACLAW_LLM_API_KEY_POOL)
// and cools down keys that hit HTTP 429 so 50-user bursts do not collapse on a
// single upstream rate limit.
//
// Cooldown state is keyed by SHA-256 digest of the key; plaintext keys are
// never stored in maps or emitted to logs.
type LLMKeyPool struct {
	mu            sync.RWMutex
	cooldownUntil map[string]time.Time
	cursor        uint64
	now           func() time.Time
}

func NewLLMKeyPool() *LLMKeyPool {
	return &LLMKeyPool{
		cooldownUntil: make(map[string]time.Time),
		now:           time.Now,
	}
}

var defaultLLMKeyPool = NewLLMKeyPool()

func llmKeyDigest(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:8])
}

// ResolveLLMAPIKeys collects all unique non-empty API keys from the configured
// provider key (which may itself be comma-separated) plus MACLAW_LLM_API_KEY_POOL.
func ResolveLLMAPIKeys(configuredKey string) []string {
	seen := make(map[string]bool)
	var keys []string
	addCSV := func(raw string) {
		for _, part := range strings.Split(raw, ",") {
			k := strings.TrimSpace(part)
			if k == "" || seen[k] {
				continue
			}
			seen[k] = true
			keys = append(keys, k)
		}
	}
	addCSV(configuredKey)
	if envPool := strings.TrimSpace(os.Getenv("MACLAW_LLM_API_KEY_POOL")); envPool != "" {
		addCSV(envPool)
	}
	return keys
}

// PickKey selects the next non-cooling key in round-robin order. If all keys
// are cooling down, it returns the key whose cooldown expires soonest.
func (p *LLMKeyPool) PickKey(keys []string) string {
	if len(keys) == 0 {
		return ""
	}
	if len(keys) == 1 || p == nil {
		return keys[0]
	}
	now := p.now()
	start := int(atomic.AddUint64(&p.cursor, 1)-1) % len(keys)

	p.mu.RLock()
	defer p.mu.RUnlock()

	var earliestKey string
	var earliestTime time.Time
	for i := 0; i < len(keys); i++ {
		k := keys[(start+i)%len(keys)]
		until, cooling := p.cooldownUntil[llmKeyDigest(k)]
		if !cooling || !now.Before(until) {
			return k
		}
		if earliestKey == "" || until.Before(earliestTime) {
			earliestKey = k
			earliestTime = until
		}
	}
	return earliestKey
}

// MarkRateLimited places one key in cooldown after an upstream HTTP 429.
func (p *LLMKeyPool) MarkRateLimited(key string, cooldown time.Duration) {
	if p == nil || strings.TrimSpace(key) == "" {
		return
	}
	if cooldown <= 0 {
		cooldown = defaultLLMKeyCooldown
	}
	digest := llmKeyDigest(key)
	until := p.now().Add(cooldown)
	p.mu.Lock()
	if p.cooldownUntil == nil {
		p.cooldownUntil = make(map[string]time.Time)
	}
	p.cooldownUntil[digest] = until
	p.mu.Unlock()
}

// isUpstreamRateLimitError detects HTTP 429 / rate-limit errors from upstream LLM calls.
func isUpstreamRateLimitError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "status 429") ||
		strings.Contains(msg, "http 429") ||
		strings.Contains(msg, "too many requests") ||
		strings.Contains(msg, "rate limit")
}

package middleware

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

type rateLimiter struct {
	mu     sync.Mutex
	counts map[string][]time.Time
	limit  int
	window time.Duration
}

// RateLimit 简单滑动窗口限流中间件（单机内存模式）
func RateLimit(limit int, window time.Duration) gin.HandlerFunc {
	return RateLimitWithRedis(nil, limit, window)
}

// RateLimitWithRedis 优先使用 Redis 分布式计数限流（支持多 backend 副本共享配额）；
// Redis 不可用或发生瞬时错误时自动降级到本地带清理的内存限流器。
func RateLimitWithRedis(rdb *redis.Client, limit int, window time.Duration) gin.HandlerFunc {
	rl := &rateLimiter{
		counts: make(map[string][]time.Time),
		limit:  limit,
		window: window,
	}
	return func(c *gin.Context) {
		key := c.ClientIP()
		if userID, exists := c.Get("user_id"); exists {
			if uid, ok := userID.(string); ok && uid != "" {
				key = uid
			}
		}

		allowed := false
		if rdb != nil {
			if ok, err := allowRedis(c.Request.Context(), rdb, key, limit, window); err == nil {
				allowed = ok
			} else {
				allowed = rl.allow(key)
			}
		} else {
			allowed = rl.allow(key)
		}

		if !allowed {
			c.JSON(http.StatusTooManyRequests, gin.H{
				"error":       "rate limit exceeded",
				"retry_after": window.Seconds(),
			})
			c.Abort()
			return
		}
		c.Next()
	}
}

func allowRedis(parent context.Context, rdb *redis.Client, key string, limit int, window time.Duration) (bool, error) {
	ctx, cancel := context.WithTimeout(parent, 500*time.Millisecond)
	defer cancel()
	windowSec := int64(window.Seconds())
	if windowSec <= 0 {
		windowSec = 60
	}
	bucket := time.Now().Unix() / windowSec
	redisKey := fmt.Sprintf("ep:ratelimit:%d:%s", bucket, key)
	count, err := rdb.Incr(ctx, redisKey).Result()
	if err != nil {
		return false, err
	}
	if count == 1 {
		_ = rdb.Expire(ctx, redisKey, window+5*time.Second).Err()
	}
	return int(count) <= limit, nil
}

func (rl *rateLimiter) allow(key string) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := time.Now()
	cutoff := now.Add(-rl.window)

	// 懒清理陈旧 key，防止长期运行内存泄漏
	if len(rl.counts) > 1000 {
		for k, ts := range rl.counts {
			if len(ts) == 0 || !ts[len(ts)-1].After(cutoff) {
				delete(rl.counts, k)
			}
		}
	}

	// 清理过期记录
	times := rl.counts[key]
	valid := times[:0]
	for _, t := range times {
		if t.After(cutoff) {
			valid = append(valid, t)
		}
	}

	if len(valid) >= rl.limit {
		rl.counts[key] = valid
		return false
	}

	rl.counts[key] = append(valid, now)
	return true
}

package authz

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// Limit is a token bucket: RPS tokens a second, at most Burst saved up.
type Limit struct {
	RPS   int
	Burst int
}

// effectiveLimit is the application's rate_limit over the defaults; a field the application
// leaves out keeps its default.
func effectiveLimit(def Limit, app *gen.RateLimit) Limit {
	l := def
	if app != nil {
		if app.Rps != nil && *app.Rps > 0 {
			l.RPS = *app.Rps
		}
		if app.Burst != nil && *app.Burst > 0 {
			l.Burst = *app.Burst
		}
	}
	return l
}

// Limiter applies each credential's rate limit with a token bucket in Redis, shared by every
// gateway process.
type Limiter struct {
	Redis redis.Scripter
}

// tokenBucket refills the bucket for the time since its last use (Redis's own clock, so
// every process agrees), takes one token if it can, and returns {allowed, wait in ms}. The
// key expires once a full bucket would have refilled.
var tokenBucket = redis.NewScript(`
local rate = tonumber(ARGV[1])
local burst = tonumber(ARGV[2])
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local v = redis.call('HMGET', KEYS[1], 'tokens', 'ts')
local tokens = tonumber(v[1])
local ts = tonumber(v[2])
if tokens == nil or ts == nil then
  tokens = burst
  ts = now
end
tokens = math.min(burst, tokens + math.max(0, now - ts) * rate / 1000)
local allowed = 0
local wait = 0
if tokens >= 1 then
  tokens = tokens - 1
  allowed = 1
else
  wait = math.ceil((1 - tokens) * 1000 / rate)
end
redis.call('HSET', KEYS[1], 'tokens', tostring(tokens), 'ts', now)
redis.call('PEXPIRE', KEYS[1], math.ceil(burst * 1000 / rate) + 1000)
return {allowed, wait}
`)

// Key is the Redis key of p's bucket. Application-owned data starts app:<application_id>:
// (M2 wave contract).
func Key(p Principal) string {
	if p.ApplicationID != "" {
		return "app:" + p.ApplicationID + ":ratelimit:" + p.Credential.ID
	}
	return "ratelimit:" + p.Credential.ID
}

// Allow takes one request from p's bucket. Over the limit it is RATE_LIMITED with
// details.retryAfterSeconds (the Retry-After header); RetryAfter reads it back. When Redis
// can't be reached it is DEPENDENCY_UNAVAILABLE: requests are refused rather than unlimited.
func (l *Limiter) Allow(ctx context.Context, p Principal) error {
	lim := p.Limit
	if lim.RPS <= 0 || lim.Burst <= 0 {
		lim = DefaultSettings.DefaultLimit
	}
	res, err := tokenBucket.Run(ctx, l.Redis, []string{Key(p)}, lim.RPS, lim.Burst).Int64Slice()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return errs.From(ctxErr)
		}
		return errs.Wrap(gen.ErrDependencyUnavailable, err, errs.WithDetail("dependency", "redis"))
	}
	if len(res) == 2 && res[0] == 1 {
		return nil
	}
	wait := time.Second
	if len(res) == 2 {
		wait = time.Duration(res[1]) * time.Millisecond
	}
	secs := int(math.Ceil(wait.Seconds()))
	if secs < 1 {
		secs = 1
	}
	return errs.New(gen.ErrRateLimited, errs.WithDetail("retryAfterSeconds", secs))
}

// RetryAfter returns the seconds a RATE_LIMITED error asks the caller to wait, for the
// Retry-After header; ok is false for any other error.
func RetryAfter(err error) (seconds int, ok bool) {
	var e *errs.Error
	if !errors.As(err, &e) || e.Code != gen.ErrRateLimited {
		return 0, false
	}
	s, ok := e.Details["retryAfterSeconds"].(int)
	return s, ok
}

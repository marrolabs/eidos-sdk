package eidos

import (
	"context"
	"math"
	"math/rand/v2"
	"net/http"
	"time"
)

// RetryPolicy bounds the automatic retries of one logical call. The wait
// between attempts is exponential with full jitter, rand(0, min(MaxDelay,
// BaseDelay*2^n)), unless the server sends Retry-After. The zero value turns
// retries off.
type RetryPolicy struct {
	MaxRetries    int           // retries after the first attempt
	BaseDelay     time.Duration // first backoff ceiling
	MaxDelay      time.Duration // backoff ceiling
	MaxRetryAfter time.Duration // a longer Retry-After is returned as an error instead of waited
}

// DefaultRetryPolicy is the policy a Client uses unless WithRetryPolicy says
// otherwise: reasonable values that may be tuned between versions, so read them
// from this function rather than copying them.
func DefaultRetryPolicy() RetryPolicy {
	return RetryPolicy{MaxRetries: 3, BaseDelay: 500 * time.Millisecond, MaxDelay: 8 * time.Second, MaxRetryAfter: 30 * time.Second}
}

// minInProgressWait is the least wait before repeating an issuance that Eidos
// still has in progress (its window is 60 s).
const minInProgressWait = time.Second

// backoffCeiling is min(MaxDelay, BaseDelay*2^n) without overflow.
func (p RetryPolicy) backoffCeiling(n int) time.Duration {
	d := min(max(p.BaseDelay, 0), p.MaxDelay)
	for i := 0; i < n && d < p.MaxDelay; i++ {
		if d > p.MaxDelay/2 {
			return p.MaxDelay
		}
		d *= 2
	}
	return max(d, 0)
}

const (
	maxRetriesLimit = 10
	maxPolicyDelay  = time.Hour
)

// normalized checks p and fills the zero delays of a policy that retries.
func (p RetryPolicy) normalized() (RetryPolicy, error) {
	if p.MaxRetries < 0 || p.MaxRetries > maxRetriesLimit {
		return p, invalid("MaxRetries debe estar entre 0 y %d", maxRetriesLimit)
	}
	for _, d := range []time.Duration{p.BaseDelay, p.MaxDelay, p.MaxRetryAfter} {
		if d < 0 || d > maxPolicyDelay {
			return p, invalid("las esperas de la política de reintentos deben estar entre 0 y 1 hora")
		}
	}
	if p.MaxRetries == 0 {
		return p, nil
	}
	def := DefaultRetryPolicy()
	if p.BaseDelay == 0 {
		p.BaseDelay = def.BaseDelay
		if p.MaxDelay > 0 {
			p.BaseDelay = min(p.BaseDelay, p.MaxDelay)
		}
	}
	if p.MaxDelay == 0 {
		p.MaxDelay = max(def.MaxDelay, p.BaseDelay)
	}
	if p.MaxRetryAfter == 0 {
		p.MaxRetryAfter = def.MaxRetryAfter
	}
	if p.BaseDelay > p.MaxDelay {
		return p, invalid("BaseDelay no puede superar MaxDelay")
	}
	return p, nil
}

func defaultSleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func defaultJitter(m time.Duration) time.Duration {
	if m <= 0 {
		return 0
	}
	if m == math.MaxInt64 {
		return time.Duration(rand.Int64N(math.MaxInt64))
	}
	return time.Duration(rand.Int64N(int64(m) + 1))
}

// retryable decides, per the spec's table, whether a failed attempt may be
// repeated for the class. The error is a *ConnectionError or an *Error.
type verdict int

const (
	giveUp verdict = iota
	repeat
	repeatInProgress // 409 idempotency_in_progress: a wait of at least one second
)

func classify(class retryClass, status int, code string, network bool) verdict {
	if network {
		if class == classRead || class == classEmission {
			return repeat
		}
		return giveUp
	}
	switch status {
	case http.StatusTooManyRequests:
		return repeat
	case http.StatusServiceUnavailable:
		if class == classUpload && code != "upload_busy" {
			return giveUp
		}
		return repeat
	case http.StatusBadGateway, http.StatusGatewayTimeout:
		if class == classRead || class == classEmission {
			return repeat
		}
	case http.StatusConflict:
		if class == classEmission && code == CodeIdempotencyInProgress {
			return repeatInProgress
		}
	}
	return giveUp
}

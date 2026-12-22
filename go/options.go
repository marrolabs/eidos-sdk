package eidos

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Option configures NewClient.
type Option func(*config)

type config struct {
	apiKey     string
	hasKey     bool
	keyFunc    func(ctx context.Context) (string, error)
	baseURL    string
	httpClient *http.Client
	timeout    time.Duration
	userAgent  string
	hasTimeout bool
	hasUA      bool
	hasHTTPCli bool
	hasBaseURL bool
	hasKeyFunc bool
	retry      RetryPolicy
	hasRetry   bool
}

// WithAPIKey sets a fixed API key (eid_test_… or eid_live_…).
func WithAPIKey(key string) Option {
	return func(c *config) { c.apiKey, c.hasKey = key, true }
}

// WithAPIKeyFunc sets a function called once per call to obtain the API key,
// for keys that rotate or live in a vault.
func WithAPIKeyFunc(f func(ctx context.Context) (string, error)) Option {
	return func(c *config) { c.keyFunc, c.hasKeyFunc = f, true }
}

// WithBaseURL sets the API address: https, or http only for 127.0.0.1, [::1]
// and localhost; no path, query, fragment or user.
func WithBaseURL(u string) Option {
	return func(c *config) { c.baseURL, c.hasBaseURL = u, true }
}

// WithHTTPClient sets the HTTP client. The SDK copies it: its redirect policy,
// Timeout and Jar are replaced (no redirects, no cookies, the per-attempt
// timeout is WithTimeout); its Transport is kept.
func WithHTTPClient(h *http.Client) Option {
	return func(c *config) { c.httpClient, c.hasHTTPCli = h, true }
}

// WithTimeout sets the time limit of each attempt (30 s by default).
func WithTimeout(d time.Duration) Option {
	return func(c *config) { c.timeout, c.hasTimeout = d, true }
}

// WithUserAgent appends a product (for example "miapp/1.0") to the User-Agent.
func WithUserAgent(product string) Option {
	return func(c *config) { c.userAgent, c.hasUA = product, true }
}

// WithRetryPolicy sets the retry limits (see RetryPolicy). RetryPolicy{} turns
// retries off. NewClient fails with ErrInvalidArgument when MaxRetries is not
// within 0..10, a duration is negative or above one hour, or BaseDelay is above
// MaxDelay; with MaxRetries above zero a zero duration takes its value from
// DefaultRetryPolicy.
func WithRetryPolicy(p RetryPolicy) Option {
	return func(c *config) { c.retry, c.hasRetry = p, true }
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidArgument, fmt.Sprintf(format, args...))
}

// validProduct accepts printable ASCII without spaces, up to 64 characters.
func validProduct(p string) bool {
	if p == "" || len(p) > 64 {
		return false
	}
	return !strings.ContainsFunc(p, func(r rune) bool { return r <= 0x20 || r >= 0x7f })
}

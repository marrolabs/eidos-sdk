package eidos

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// IssueOptions tune one issuance or re-issuance.
type IssueOptions struct {
	// IdempotencyKey is sent as is (1 to 255 printable ASCII characters, no
	// spaces). Empty: the SDK generates a UUID v4 for the call. A generated key
	// only protects inside the call; give your own, derived from your document
	// and saved before calling.
	IdempotencyKey string
	// Wait asks Eidos to hold the answer up to this long (rounded up to whole
	// seconds, 1 to 30) for the receipt to reach a final state. 0: do not wait.
	Wait time.Duration
}

const maxIdempotencyKey = 255

// maxWait is the longest Prefer: wait Eidos accepts.
const maxWait = 30 * time.Second

func validIdempotencyKey(k string) bool {
	if k == "" || len(k) > maxIdempotencyKey {
		return false
	}
	return !strings.ContainsFunc(k, func(r rune) bool { return r <= 0x20 || r >= 0x7f })
}

// prepareIssue validates the options and returns the key (given or generated)
// and the wait rounded up to whole seconds, before anything is sent.
func prepareIssue(opts *IssueOptions) (key string, wait time.Duration, err error) {
	var o IssueOptions
	if opts != nil {
		o = *opts
	}
	if o.Wait < 0 || o.Wait > maxWait {
		return "", 0, invalid("Wait debe estar entre 1 y 30 segundos (o ser 0)")
	}
	if rem := o.Wait % time.Second; rem != 0 {
		o.Wait += time.Second - rem
	}
	if o.IdempotencyKey == "" {
		return uuid.NewString(), o.Wait, nil
	}
	if !validIdempotencyKey(o.IdempotencyKey) {
		return "", 0, invalid("la clave de idempotencia debe tener de 1 a %d caracteres ASCII visibles, sin espacios", maxIdempotencyKey)
	}
	return o.IdempotencyKey, o.Wait, nil
}

// preferHeader is the Prefer header for a wait, nil for none.
func preferHeader(wait time.Duration) *string {
	if wait <= 0 {
		return nil
	}
	v := fmt.Sprintf("wait=%d", int(wait/time.Second))
	return &v
}

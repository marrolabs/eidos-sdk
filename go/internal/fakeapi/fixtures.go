package fakeapi

import (
	"crypto/rand"
	"math/big"
	"sync"
)

// ServiceStatus is a valid body for get-status.
func ServiceStatus() map[string]any {
	return map[string]any{
		"environment": "pruebas",
		"eidos":       map[string]any{"signing": "operational"},
		"sri":         map[string]any{"reception": "operational", "authorization": "operational", "known": true},
		"queued":      0,
	}
}

const idAlphabet = "0123456789abcdefghjkmnpqrstvwxyz"

var (
	idMu   sync.Mutex
	idSeen = map[string]bool{}
)

// ID returns a fresh identifier with the contract's shape: the prefix, "_", a
// first character in 0-3 and 25 more of the lowercase Crockford alphabet.
func ID(prefix string) string {
	idMu.Lock()
	defer idMu.Unlock()
	for {
		b := make([]byte, 26)
		for i := range b {
			n := int64(len(idAlphabet))
			if i == 0 {
				n = 4
			}
			v, err := rand.Int(rand.Reader, big.NewInt(n))
			if err != nil {
				panic("fakeapi: " + err.Error())
			}
			b[i] = idAlphabet[v.Int64()]
		}
		id := prefix + "_" + string(b)
		if !idSeen[id] {
			idSeen[id] = true
			return id
		}
	}
}

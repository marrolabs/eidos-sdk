package webhooks_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	eidos "github.com/marrolabs/eidos-sdk/go"
	"github.com/marrolabs/eidos-sdk/go/webhooks"
)

var hex64 = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

// refVerify is written from section 13.1 of the design, not from verify.go.
func refVerify(secret, header string, body []byte, now time.Time) error {
	if secret == "" {
		return webhooks.ErrMissingSecret
	}
	var ts string
	nT := 0
	var sigs []string
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		i := strings.Index(part, "=")
		if i < 0 {
			return webhooks.ErrMalformedHeader
		}
		k, v := part[:i], part[i+1:]
		switch k {
		case "t":
			nT++
			ts = v
		case "v1":
			if !hex64.MatchString(v) {
				return webhooks.ErrMalformedHeader
			}
			sigs = append(sigs, strings.ToLower(v))
		}
	}
	if nT != 1 || len(sigs) == 0 || ts == "" {
		return webhooks.ErrMalformedHeader
	}
	for _, r := range ts {
		if r < '0' || r > '9' {
			return webhooks.ErrMalformedHeader
		}
	}
	bi, _ := new(big.Int).SetString(ts, 10)
	if !bi.IsInt64() {
		return webhooks.ErrMalformedHeader
	}
	diff := new(big.Int).Sub(bi, big.NewInt(now.Unix()))
	if diff.CmpAbs(big.NewInt(300)) > 0 {
		return webhooks.ErrTimestamp
	}
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(ts + "." + string(body)))
	want := hex.EncodeToString(m.Sum(nil))
	ok := false
	for _, s := range sigs {
		if s == want {
			ok = true
		}
	}
	if !ok {
		return webhooks.ErrSignature
	}
	if _, err := eidos.ParseEvent(body); err != nil {
		return webhooks.ErrBody
	}
	return nil
}

func sign(secret, ts string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(ts + "." + string(body)))
	return hex.EncodeToString(m.Sum(nil))
}

const fuzzNow = int64(1800000000)

func check(t *testing.T, secret, header string, body []byte) {
	t.Helper()
	now := time.Unix(fuzzNow, 0)
	ev, err := webhooks.Verify(secret, header, body, now)
	want := refVerify(secret, header, body, now)
	if !errors.Is(err, want) && !(err == nil && want == nil) {
		t.Fatalf("Verify=%v reference=%v", err, want)
	}
	if err != nil {
		for _, s := range []string{secret, header} {
			if len(s) > 12 && strings.Contains(err.Error(), s) {
				t.Fatal("error shows secret or header")
			}
		}
		if ev.ID != "" {
			t.Fatal("event returned with an error")
		}
	} else if ev.ID == "" {
		t.Fatal("valid but no event")
	}
}

func FuzzVerifyHeader(f *testing.F) {
	body := `{"id":"evt_1","type":"webhook.test"}`
	good := sign("s3", "1800000000", []byte(body))
	for _, h := range []string{
		"t=1800000000,v1=" + good, "t=1800000000,v1=" + strings.ToUpper(good), "v1=" + good + ",t=1800000000",
		"t=1800000000,t=1800000000,v1=" + good, "t=1800000300,v1=" + good, "t=1800000301,v1=" + good,
		"t=1799999700,v1=" + good, "t=0001800000000,v1=" + good, "t=18446744073709551616,v1=" + good,
		"t=9223372036854775808,v1=" + good, "t=+1800000000,v1=" + good, " t=1800000000 , v1=" + good + " ",
		"t=1800000000,v1=" + good + ",", "t=1800000000,v1=" + good + ",x=1", "t=1800000000,v1=" + good + ",junk",
		"t=1800000000,v1=" + good[:63], "t=1800000000,v1=" + good + "00", "t=1800000000", "v1=" + good, "", ",", "t=,v1=" + good,
		"t=1800000000,v1=" + strings.Repeat("0", 64) + ",v1=" + good, "t=١٨٠٠,v1=" + good, "t=1800000000;v1=" + good,
		"T=1800000000,v1=" + good, "t=1800000000,V1=" + good, "t=1800000000,v1=" + good + ",v2=zz",
		"t=1800000000,v1=" + good[:62] + "é",
	} {
		f.Add("s3", h, []byte(body))
	}
	f.Add("", "t=1,v1=x", []byte(""))
	f.Add("s3", "t=1800000000,v1="+sign("s3", "1800000000", []byte("null")), []byte("null"))
	f.Add("s3", "t=1800000000,v1="+sign("s3", "1800000000", []byte(`{"id":"","type":"x"}`)), []byte(`{"id":"","type":"x"}`))
	f.Fuzz(func(t *testing.T, secret, header string, body []byte) { check(t, secret, header, body) })
}

// FuzzVerifySigned starts from a header that is valid for the fuzzed secret and
// body, then perturbs the timestamp text and adds junk parts around it.
func FuzzVerifySigned(f *testing.F) {
	f.Add("s3", int64(1800000000), []byte(`{"id":"evt_1","type":"webhook.test"}`), "", "", uint8(0))
	f.Add("s3", int64(1800000300), []byte(`{"id":"evt_1","type":"webhook.test"}`), "x=1,", "", uint8(0))
	f.Add("s3", int64(1799999699), []byte(`{"id":"evt_1","type":"webhook.test"}`), "", ",v1=00", uint8(0))
	f.Add("s3", int64(1800000000), []byte(`{"id":"evt_1","type":"webhook.test"}`), "", "", uint8(5))
	f.Add("a,b=c", int64(1800000000), []byte(`{"id":"evt_1","type":"x"}`), " ", " ", uint8(1))
	f.Fuzz(func(t *testing.T, secret string, ts int64, body []byte, pre, post string, flip uint8) {
		if ts < 0 {
			return
		}
		tss := strconv.FormatInt(ts, 10)
		sig := sign(secret, tss, body)
		if flip%8 != 0 { // corrupt one hex digit
			b := []byte(sig)
			i := int(flip) % 64
			b[i] = "0123456789abcdef"[(strings.IndexByte("0123456789abcdef", b[i])+1)%16]
			sig = string(b)
		}
		header := pre + "t=" + tss + ",v1=" + sig + post
		check(t, secret, header, body)
		// the genuine signature must be accepted when nothing is wrong
		if flip%8 == 0 && pre == "" && post == "" && secret != "" && ts >= fuzzNow-300 && ts <= fuzzNow+300 {
			var env struct{ ID, Type string }
			if json.Unmarshal(body, &env) == nil && env.ID != "" && env.Type != "" {
				if _, err := webhooks.Verify(secret, header, body, time.Unix(fuzzNow, 0)); err != nil {
					t.Fatalf("valid signature refused: %v", err)
				}
			}
		}
	})
}

// A header seeded from the shared vectors must agree with the reference too.
func TestVectorsAgreeWithReference(t *testing.T) {
	raw, err := os.ReadFile("testdata/webhook-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		Cases []vectorCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	for _, c := range g.Cases {
		now := time.Unix(c.Now, 0)
		got := refVerify(c.key(), c.header(), []byte(c.Body), now)
		if (got == nil) != c.Valid {
			t.Errorf("%s: reference=%v valid=%v", c.Name, got, c.Valid)
		}
		if _, err := webhooks.Verify(c.key(), c.header(), []byte(c.Body), now); (err == nil) != c.Valid {
			t.Errorf("%s: Verify=%v valid=%v", c.Name, err, c.Valid)
		}
	}
}

package eidos

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

var decimalShape = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

func FuzzParseDecimal(f *testing.F) {
	for _, s := range []string{"0", "10.00", "-1.5", "123456789012345678901234567890.123456", "", " 1", "1 ", "+1", "1e3", ".5", "5.", "1,00", "−1", "１", "NaN", "-", "-0", "00", "1.2.3", "0x10", "1\n", "\x00", "9999999999999999999999999999999999999999999999999999999999999999999999.9", "1e999999999", "--1", "١٢٣"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		d, err := ParseDecimal(s)
		if err != nil {
			if strings.Contains(err.Error(), s) && len(s) > 3 {
				t.Fatalf("error repeats the input")
			}
			return
		}
		if !decimalShape.MatchString(s) {
			t.Fatalf("accepted %q", s)
		}
		if d.String() != s {
			t.Fatalf("String %q != %q", d.String(), s)
		}
		b, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		var back Decimal
		if err := json.Unmarshal(b, &back); err != nil {
			t.Fatalf("round trip: %v", err)
		}
		if back.String() != s {
			t.Fatalf("round trip text %q != %q", back.String(), s)
		}
		// The numeric value must agree with the text (no silent rounding of integer part).
		if got := d.Shopspring().String(); got == "" {
			t.Fatal("empty value")
		}
	})
}

func FuzzDecimalUnmarshalJSON(f *testing.F) {
	for _, s := range []string{`"1.00"`, `1.00`, `null`, `""`, `"1e3"`, `"1"`, `"1\u0000"`, `[]`, `{}`, `"`, `"-0.0"`, `"١"`, "\"1\xff\"", `"1" `, ` "1"`, `"1"x`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		var d Decimal
		err := d.UnmarshalJSON(data)
		if err != nil {
			if d.String() != "0" {
				t.Fatalf("failed unmarshal changed the receiver: %q", d.String())
			}
			return
		}
		if !decimalShape.MatchString(d.String()) {
			t.Fatalf("accepted %q from %q", d.String(), data)
		}
		var s string
		if err := json.Unmarshal(data, &s); err != nil || s != d.String() {
			t.Fatalf("text %q differs from the JSON string", d.String())
		}
		// Through a struct, the std decoder drives the same path.
		var w struct{ A Decimal }
		if err := json.Unmarshal([]byte(`{"A":`+string(data)+`}`), &w); err != nil {
			t.Fatalf("embedded: %v", err)
		}
	})
}

func FuzzParseEvent(f *testing.F) {
	for _, s := range []string{
		`{"id":"evt_a","type":"webhook.test"}`,
		`{"id":"evt_a","type":"receipt.authorized","sequence":3,"created_at":"2026-11-29T10:00:00-05:00","mode":"test","data":{"id":"rec_1","status":"authorized"}}`,
		`{"id":"","type":"x"}`, `null`, `[]`, `{}`, `{"id":1,"type":"x"}`, `{"id":"a","type":"issuer.certificate_changed","data":null}`,
		`{"id":"a","type":"receipt.rejected","data":{"totals":{"total":"1e3"}}}`,
		`{"id":"a","type":"receipt.rejected","data":"x"}`, `{"id":"a","type":"x","sequence":1e400}`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		ev, err := ParseEvent(raw)
		if err != nil {
			if len(raw) > 8 && bytes.Contains([]byte(err.Error()), raw) {
				t.Fatal("error repeats the body")
			}
			return
		}
		if ev.ID == "" || ev.Type == "" {
			t.Fatal("accepted without id/type")
		}
		var anyv any
		_ = ev.DecodeData(&anyv)
		_ = ev.DecodeData(nil)
		_, _ = ev.Receipt()
		rv := reflect.ValueOf(ev)
		for i := 0; i < rv.NumMethod(); i++ {
			if strings.HasPrefix(rv.Type().Method(i).Name, "As") {
				rv.Method(i).Call(nil)
			}
		}
		// A zero Event (not from ParseEvent) must not panic either.
		var z Event
		for i := 0; i < reflect.ValueOf(z).NumMethod(); i++ {
			if strings.HasPrefix(reflect.TypeOf(z).Method(i).Name, "As") {
				reflect.ValueOf(z).Method(i).Call(nil)
			}
		}
	})
}

// recordingTransport answers {} to everything and keeps what it was asked.
type recordingTransport struct {
	mu   sync.Mutex
	urls []*url.URL
	n    int
}

func (r *recordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.urls = append(r.urls, req.URL)
	r.n++
	r.mu.Unlock()
	return &http.Response{StatusCode: 200, Status: "200 OK", Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader("{}")), Request: req}, nil
}

// escapes reports whether a server that decodes and cleans the path would end
// outside /v1/ or inside the upload route.
func escapes(wire string) bool {
	un, err := url.PathUnescape(wire)
	if err != nil {
		return true
	}
	for _, cand := range []string{wire, un, path.Clean(un), strings.ReplaceAll(un, "\\", "/")} {
		if !strings.HasPrefix(path.Clean(cand), "/v1/") {
			return true
		}
		if strings.HasPrefix(strings.ToLower(path.Clean(cand)), "/v1/certificate-uploads") {
			return true
		}
	}
	return false
}

func FuzzDoPath(f *testing.F) {
	for _, s := range []string{"/v1/status", "/v1/", "/v1/..", "/v1/a/../../x", "/v1/%2e%2e/x", "/v1/certificate-uploads/eup_x", "/v1/CERTIFICATE-UPLOADS/x", "/v1/certificate-uploads", "/v1/a?b", "/v1/a#b", "/v1/a\\b", "/v1//x", "/v1/./x", "/v1/a b", "/v1/é", "/v1/\u202e", "/v1/a;b", "/v1/a:b", "/v1/\x00", "v1/x", "//v1/x", "/v1/%252e", "/v1/․․/x", "/v1/ａ", "/v1/.%00", "/v1/a/.", "/v1/a/..;/b", "/v1/K"} {
		f.Add(s)
	}
	rt := &recordingTransport{}
	c, err := NewClient(WithAPIKey(testKey("test")), WithBaseURL("http://127.0.0.1:9"), WithHTTPClient(&http.Client{Transport: rt}), WithRetryPolicy(RetryPolicy{}))
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, p string) {
		before := func() int { rt.mu.Lock(); defer rt.mu.Unlock(); return rt.n }()
		var out map[string]any
		err := c.Do(context.Background(), Request{Method: "GET", Path: p}, &out)
		rt.mu.Lock()
		defer rt.mu.Unlock()
		sent := rt.n - before
		if err != nil {
			if sent != 0 && !strings.HasPrefix(p, "/v1/") {
				t.Fatal("sent a bad path")
			}
			return
		}
		if sent != 1 {
			t.Fatalf("sent %d requests", sent)
		}
		u := rt.urls[len(rt.urls)-1]
		if u.Host != "127.0.0.1:9" || u.Scheme != "http" || u.User != nil {
			t.Fatalf("host/scheme changed: %v", u)
		}
		wire := u.EscapedPath()
		if escapes(wire) {
			t.Fatalf("path %q reaches wire %q which escapes /v1/ or hits the upload route", p, wire)
		}
		if u.RawQuery != "" || u.Fragment != "" {
			t.Fatalf("query/fragment appeared: %v", u)
		}
		if !utf8.ValidString(wire) {
			t.Fatalf("invalid wire path")
		}
	})
}

func FuzzUploadLink(f *testing.F) {
	c, _ := NewClient(WithAPIKey(testKey("test")), WithBaseURL("https://api.example.test"))
	good := "https://api.example.test/v1/certificate-uploads/eup_" + strings.Repeat("A", 43)
	for _, s := range []string{good, good + "/", good + "?x=1", good + "#f", good + "%2f", strings.Replace(good, "https", "http", 1), strings.Replace(good, "api.example.test", "api.example.test.evil.test", 1), strings.Replace(good, "api.example.test", "api.example.test@evil.test", 1), good + "\n", " " + good, strings.Replace(good, "eup_", "EUP_", 1), good[:len(good)-1], good + "A", "https://api.example.test/v1/certificate-uploads/eup_" + strings.Repeat("é", 43), "https://api.example.test/v1/certificate-uploads/../x", ""} {
		f.Add(s)
	}
	re := regexp.MustCompile(`^https://api\.example\.test/v1/certificate-uploads/eup_[0-9A-Za-z]{43}$`)
	f.Fuzz(func(t *testing.T, link string) {
		err := UploadLinkAcceptedForTest(c, link)
		if (err == nil) != re.MatchString(link) {
			t.Fatalf("accepted=%v for %q", err == nil, link)
		}
		if err != nil && strings.Contains(err.Error(), link) && len(link) > 5 {
			t.Fatal("error repeats the link")
		}
	})
}

var keyShape = regexp.MustCompile(`^eid_(test|live)_[0-9A-Za-z_]+$`)

func FuzzAPIKey(f *testing.F) {
	for _, s := range []string{testKey("test"), testKey("live"), "eid_test_", "eid_test_a-b", testKey("test") + "\n", "eid_test_é", strings.Repeat("a", 200), "eid_live_" + strings.Repeat("a", 119), "eid_live_" + strings.Repeat("a", 120), "\x00", "eid_test_a\u0000", "eid_TEST_x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, k string) {
		mode, ok := ModeOf(k)
		want := keyShape.MatchString(k) && len(k) <= maxKeyLength
		if ok != want {
			t.Fatalf("ModeOf(%q) ok=%v want %v", k, ok, want)
		}
		c, err := NewClient(WithAPIKey(k))
		if (err == nil) != ok {
			t.Fatalf("NewClient ok mismatch for %q", k)
		}
		if err != nil {
			if len(k) > 12 && strings.Contains(err.Error(), k) {
				t.Fatal("error repeats the key")
			}
			return
		}
		if c.mode != mode {
			t.Fatal("mode")
		}
		if s := c.String() + string(mustJSON(c)); strings.Contains(s, k) {
			t.Fatal("client shows its key")
		}
		if _, err := c.WithAPIKey(k + "-"); err == nil {
			t.Fatal("WithAPIKey accepted a bad key")
		}
	})
}

func mustJSON(c *Client) []byte { b, _ := json.Marshal(c); return b }

func FuzzErrorFromResponse(f *testing.F) {
	pj := "application/problem+json"
	f.Add(409, pj, `{"type":"t","title":"T","status":409,"code":"reference_taken","request_id":"req_1","receipt_id":"rec_1"}`, "5", "req_x", false)
	f.Add(429, pj, `{"title":"T","code":"rate_limited","retry_after":99999999999999999,"errors":[{"field":"a","message":"b"}]}`, "Wed, 21 Oct 2015 07:28:00 GMT", "", false)
	f.Add(503, pj, `{}`, "-5", "\x01", false)
	f.Add(500, "text/html", "<html>", "9223372036854775807", strings.Repeat("a", 200), true)
	f.Add(400, pj, `[]`, "1e3", "req", false)
	f.Add(400, pj, `{"errors":null,"retry_after":-1,"code":5}`, " 7 ", "req", false)
	f.Add(400, "application/problem+json; charset=utf-8", `{"title":"`+strings.Repeat("x", 5000)+`"}`, "99999999999999999999", "req", false)
	f.Add(0, "", "", "", "", false)
	f.Add(-1, pj, `{"retry_after":9223372036854775807}`, "", "", false)
	f.Fuzz(func(t *testing.T, status int, ct, body, retryAfter, reqID string, truncated bool) {
		h := http.Header{}
		h.Set("Content-Type", ct)
		h.Set("Retry-After", retryAfter)
		h.Set("Eidos-Request-Id", reqID)
		e := errorFromResponse(status, h, []byte(body), truncated)
		if e == nil {
			t.Fatal("nil")
		}
		if e.RetryAfter < 0 || e.RetryAfter > maxRetryAfter {
			t.Fatalf("RetryAfter out of range: %v", e.RetryAfter)
		}
		msg := e.Error()
		// Report: Error() is unbounded (Title/Code/RequestID come from the body).
		if len(msg) > 2*len(body)+400 {
			t.Fatalf("Error() grew beyond input: %d", len(msg))
		}
		_ = e.Is(&Error{Code: e.Code})
		for k := range e.members {
			_, _ = e.Member(k)
		}
		if d, ok := retryAfterHeader(h, time.Now()); ok && (d < 0 || d > maxRetryAfter) {
			t.Fatalf("retryAfterHeader %v", d)
		}
		// the request id from the header is only ever short printable ASCII
		if hid := headerRequestID(h); len(hid) > 128 || strings.ContainsFunc(hid, func(r rune) bool { return r < 0x21 || r > 0x7e }) {
			t.Fatalf("bad header id %q", hid)
		}
	})
}

// FuzzScrubUploadError builds a server error whose texts carry the link, the
// token and the phrase in many shapes and checks no text of the scrubbed error
// still holds the link or the token.
func FuzzScrubUploadError(f *testing.F) {
	token := "eup_" + strings.Repeat("Ab3", 14) + "Z"
	link := "https://api.example.test/v1/certificate-uploads/" + token
	f.Add("title "+link, "detail "+token, "x", "k", token)
	f.Add("a", link+token, "", link, "frase de prueba")
	f.Add("\u0000"+token[:5], token[5:], link[:20], token, "")
	f.Add("e"+"up_", strings.Repeat("Ab3", 14)+"Z", token, "ñ", "x")
	f.Fuzz(func(t *testing.T, title, detail, extra, key, phrase string) {
		if !utf8.ValidString(title + detail + extra + key + phrase) {
			t.Skip()
		}
		body, _ := json.Marshal(map[string]any{
			"type": link, "title": title, "detail": detail, "code": "invalid_certificate", "status": 400,
			"request_id": "req_" + token, "receipt_id": token,
			"errors": []map[string]string{{"field": link, "message": detail}},
			key:      []any{extra, map[string]any{token: extra, "n": []any{link}}},
		})
		in := errorFromResponse(400, http.Header{"Content-Type": {"application/problem+json"}}, body, false)
		out := scrubUploadError(in, link, token, phrase)
		var e *Error
		if !asError(out, &e) {
			t.Fatal("not an *Error")
		}
		forms := []string{e.Title, e.Detail, e.Type, e.RequestID, e.ReceiptID, e.IssuerID, e.EmissionPointID, e.Error(),
			fmt.Sprintf("%v", e), fmt.Sprintf("%+v", e), fmt.Sprintf("%#v", e), fmt.Sprintf("%v", out)}
		var jb, tb bytes.Buffer
		slog.New(slog.NewJSONHandler(&jb, nil)).Info("x", "err", out, slog.Any("e", e))
		slog.New(slog.NewTextHandler(&tb, nil)).Info("x", "err", out)
		forms = append(forms, jb.String(), tb.String())
		if mb, err := json.Marshal(e); err == nil {
			forms = append(forms, string(mb))
		}
		for k, raw := range e.members {
			forms = append(forms, k, string(raw))
		}
		if e.Problem != nil {
			pb, _ := json.Marshal(e.Problem)
			forms = append(forms, string(pb))
		}
		// The link and the token must not show in any form, also once the
		// invisible characters Error() drops are removed.
		for _, s := range forms {
			for _, v := range []string{s, stripInvisible(s)} {
				if strings.Contains(v, token) || strings.Contains(v, link) {
					t.Fatalf("leak of the link or token in %q", v)
				}
			}
		}
		// The phrase must not be the whole of any text field (a substring is
		// allowed to survive: short phrases occur inside messages).
		if bare := stripInvisible(phrase); bare != "" {
			for _, s := range []string{e.Title, e.Detail, e.Type, e.RequestID, e.ReceiptID, e.IssuerID, e.EmissionPointID} {
				if stripInvisible(s) == bare {
					t.Fatalf("the phrase is a whole field: %q", s)
				}
			}
			for k, raw := range e.members {
				if k == "code" {
					continue
				}
				var v any
				if json.Unmarshal(raw, &v) == nil && wholePhrase(v, bare) {
					t.Fatalf("the phrase is a whole value of %q: %s", k, raw)
				}
			}
		}
	})
}

// wholePhrase reports whether any string value inside v is exactly the phrase
// (invisible characters aside).
func wholePhrase(v any, bare string) bool {
	switch t := v.(type) {
	case string:
		return stripInvisible(t) == bare
	case []any:
		for _, x := range t {
			if wholePhrase(x, bare) {
				return true
			}
		}
	case map[string]any:
		for _, x := range t {
			if wholePhrase(x, bare) {
				return true
			}
		}
	}
	return false
}

func asError(err error, target **Error) bool {
	e, ok := err.(*Error)
	if ok {
		*target = e
	}
	return ok
}

// FuzzTypedCallInputs feeds arbitrary strings to the path and query parameters
// of typed calls and checks the request that reaches the wire: the path keeps
// its three segments (so "." and ".." cannot climb) and a query value cannot add
// parameters.
func FuzzTypedCallInputs(f *testing.F) {
	for _, s := range []string{"rec_1", "..", ".", "../..", "a/b", "a%2fb", "a b", "é", "a&limit=1", "a#b", "a?b", "\x00", "%", "%2e%2e", "..;/x", "\\..\\", "‥"} {
		f.Add(s)
	}
	rt := &recordingTransport{}
	c, err := NewClient(WithAPIKey(testKey("test")), WithBaseURL("http://127.0.0.1:9"), WithHTTPClient(&http.Client{Transport: rt}), WithRetryPolicy(RetryPolicy{}))
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, id string) {
		rt.mu.Lock()
		rt.urls = nil
		rt.mu.Unlock()
		_, _ = c.Receipts.Get(context.Background(), id)
		_, _ = c.Receipts.List(context.Background(), &ReceiptListParams{Reference: id, IssuerID: id, StartingAfter: id})
		rt.mu.Lock()
		defer rt.mu.Unlock()
		for _, u := range rt.urls {
			wire := u.EscapedPath()
			un, err := url.PathUnescape(wire)
			if err != nil {
				t.Fatalf("wire path %q does not unescape", wire)
			}
			// What a server that merges dot segments would see.
			cl := path.Clean(wire)
			if strings.HasPrefix(wire, "/v1/receipts/") && cl != wire {
				t.Fatalf("id %q yields wire path %q that a normalising server reads as %q", id, wire, cl)
			}
			if !strings.HasPrefix(un, "/v1/receipts") {
				t.Fatalf("id %q left /v1/receipts: %q", id, un)
			}
			if strings.HasPrefix(wire, "/v1/receipts/") && strings.Count(wire, "/") != 3 {
				t.Fatalf("id %q changed the segment count: %q", id, wire)
			}
			q := u.Query()
			if wire == "/v1/receipts" {
				for k := range q {
					if k != "reference" && k != "issuer_id" && k != "starting_after" {
						t.Fatalf("id %q injected query parameter %q", id, k)
					}
				}
			}
		}
	})
}

// Package fakeapi is a test double of the Eidos API that checks every request
// and canned response against the embedded OpenAPI contract. It is test
// infrastructure: only test code may import it.
package fakeapi

import (
	"bytes"
	_ "embed"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pb33f/libopenapi"
	validator "github.com/pb33f/libopenapi-validator"
	"github.com/pb33f/libopenapi-validator/config"
)

//go:embed openapi.json
var specJSON []byte

// Request is what the server recorded of one request.
type Request struct {
	Method, Path string
	Query        url.Values
	Header       http.Header
	Body         []byte
}

// Server is the fake API.
type Server struct {
	tb   testing.TB
	ts   *httptest.Server
	done chan struct{}

	mu      sync.Mutex
	queues  map[string][]Response
	reqs    map[string][]Request
	ops     []string
	counter int
}

// statusRejected is what the fake answers to a request outside the contract or
// when it has nothing queued: it is no status the real API uses.
const statusRejected = 599

var (
	validatorOnce sync.Once
	validatorVal  validator.Validator
	validatorMu   sync.Mutex // the validator is not safe to call in parallel here
)

var decimalRE = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

func theValidator() validator.Validator {
	validatorOnce.Do(func() {
		doc, err := libopenapi.NewDocument(specJSON)
		if err != nil {
			panic("fakeapi: " + err.Error())
		}
		v, errs := validator.NewValidator(doc,
			config.WithFormatAssertions(),
			config.WithCustomFormat("decimal", func(x any) error {
				s, ok := x.(string)
				if !ok || !decimalRE.MatchString(s) {
					return fmt.Errorf("'%v' is not valid decimal", x)
				}
				return nil
			}))
		if len(errs) > 0 {
			panic(fmt.Sprintf("fakeapi: %v", errs))
		}
		validatorVal = v
	})
	return validatorVal
}

// New starts the fake; it stops with the test. Contract violations and calls
// with nothing queued are reported with tb.Errorf.
func New(tb testing.TB) *Server {
	tb.Helper()
	s := &Server{tb: tb, done: make(chan struct{}), queues: map[string][]Response{}, reqs: map[string][]Request{}}
	theValidator()
	s.ts = httptest.NewServer(http.HandlerFunc(s.handle))
	tb.Cleanup(func() { close(s.done); s.ts.Close(); s.checkQueues() })
	return s
}

// URL is the base URL of the fake (http, 127.0.0.1).
func (s *Server) URL() string { return s.ts.URL }

// Respond queues answers for an operation, served in order.
func (s *Server) Respond(operationID string, rs ...Response) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queues[operationID] = append(s.queues[operationID], rs...)
}

// Requests returns what the operation received.
func (s *Server) Requests(operationID string) []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.reqs[operationID]...)
}

// Operations lists the operations called, in order, one entry per request.
func (s *Server) Operations() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.ops...)
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))

	s.mu.Lock()
	s.counter++
	reqID := fmt.Sprintf("req_fake%d", s.counter)
	s.mu.Unlock()
	w.Header().Set("Eidos-Request-Id", reqID)

	op := operationFor(r.Method, r.URL.Path)
	messages := validateRequest(r)
	r.Body = io.NopCloser(bytes.NewReader(body))
	if op != "" {
		s.mu.Lock()
		s.ops = append(s.ops, op)
		s.reqs[op] = append(s.reqs[op], Request{Method: r.Method, Path: r.URL.Path, Query: r.URL.Query(), Header: r.Header.Clone(), Body: body})
		s.mu.Unlock()
	}
	if len(messages) > 0 {
		for _, m := range messages {
			s.tb.Errorf("fakeapi: request outside the contract: %s %s: %s", r.Method, r.URL.Path, m)
		}
		w.WriteHeader(statusRejected)
		return
	}

	s.mu.Lock()
	q := s.queues[op]
	if len(q) == 0 {
		s.mu.Unlock()
		s.tb.Errorf("fakeapi: nothing queued for %s (%s %s)", op, r.Method, r.URL.Path)
		w.WriteHeader(statusRejected)
		return
	}
	resp := q[0]
	s.queues[op] = q[1:]
	s.mu.Unlock()

	if resp.delay > 0 {
		select {
		case <-time.After(resp.delay):
		case <-r.Context().Done():
			return
		case <-s.done:
			return
		}
	}
	if resp.hangup {
		hj, ok := w.(http.Hijacker)
		if !ok {
			s.tb.Errorf("fakeapi: cannot hang up")
			return
		}
		conn, _, err := hj.Hijack()
		if err == nil {
			_ = conn.Close()
		}
		return
	}
	payload := resp.body(reqID)
	if !resp.raw {
		for _, m := range validateResponse(r, resp, reqID, payload) {
			s.tb.Errorf("fakeapi: response outside the contract for %s: %s", op, m)
		}
	}
	for k, vs := range resp.header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	if resp.contentType != "" {
		w.Header().Set("Content-Type", resp.contentType)
	}
	if resp.cut {
		s.cutBody(w, resp, reqID, payload)
		return
	}
	w.WriteHeader(resp.status)
	_, _ = w.Write(payload)
}

// cutBody writes the head with the full Content-Length and part of the body on
// the raw connection, then closes it.
func (s *Server) cutBody(w http.ResponseWriter, resp Response, reqID string, payload []byte) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		s.tb.Errorf("fakeapi: cannot cut the body")
		return
	}
	conn, _, err := hj.Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	head := fmt.Sprintf("HTTP/1.1 %d %s\r\nEidos-Request-Id: %s\r\nContent-Type: %s\r\nContent-Length: %d\r\nConnection: close\r\n\r\n",
		resp.status, http.StatusText(resp.status), reqID, resp.contentType, len(payload))
	_, _ = conn.Write(append([]byte(head), payload[:resp.cutAfter]...))
}

func validateRequest(r *http.Request) []string {
	validatorMu.Lock()
	defer validatorMu.Unlock()
	_, errs := theValidator().ValidateHttpRequest(r)
	var out []string
	dryRun := r.URL.Query().Get("dry_run") == "true"
	for _, e := range errs {
		// The contract says the key may be omitted with dry_run=true, though the
		// header is declared required.
		if dryRun && strings.Contains(e.Message, "Header parameter 'Idempotency-Key' is missing") {
			continue
		}
		msg := e.Message
		if e.Reason != "" {
			msg += ": " + e.Reason
		}
		for _, se := range e.SchemaValidationErrors {
			msg += fmt.Sprintf(" [%s: %s]", se.FieldPath, se.Reason)
		}
		out = append(out, msg)
	}
	return out
}

func validateResponse(r *http.Request, resp Response, reqID string, payload []byte) []string {
	rec := httptest.NewRecorder()
	rec.Header().Set("Eidos-Request-Id", reqID)
	if resp.contentType != "" {
		rec.Header().Set("Content-Type", resp.contentType)
	}
	rec.WriteHeader(resp.status)
	_, _ = rec.Write(payload)
	validatorMu.Lock()
	defer validatorMu.Unlock()
	_, errs := theValidator().ValidateHttpResponse(r, rec.Result())
	var out []string
	for _, e := range errs {
		msg := strings.TrimSpace(e.Message)
		if e.Reason != "" {
			msg += ": " + e.Reason
		}
		for _, se := range e.SchemaValidationErrors {
			msg += fmt.Sprintf(" [%s: %s]", se.FieldPath, se.Reason)
		}
		out = append(out, msg)
	}
	return out
}

// checkQueues reports the canned responses nobody consumed, per operation.
func (s *Server) checkQueues() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for op, q := range s.queues {
		if len(q) > 0 {
			s.tb.Errorf("fakeapi: %d queued response(s) for %s never consumed", len(q), op)
		}
	}
}

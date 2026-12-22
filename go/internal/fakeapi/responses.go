package fakeapi

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"
)

// Response is a canned answer. JSON, Problem and Bytes are validated against the
// contract when served; Raw is not (it is the edge: an off-contract answer).
type Response struct {
	status      int
	contentType string
	body        func(requestID string) []byte
	header      http.Header
	raw         bool
	hangup      bool
	cut         bool // serve only cutAfter bytes of the body, then drop the connection
	cutAfter    int
	delay       time.Duration
}

// JSON answers with a JSON body (application/json).
func JSON(status int, body any) Response {
	b, err := json.Marshal(body)
	if err != nil {
		panic("fakeapi: " + err.Error())
	}
	return Response{status: status, contentType: "application/json", body: func(string) []byte { return b }}
}

// Problem answers with a valid RFC 9457 body for code; extra members are added.
func Problem(status int, code string, extra map[string]any) Response {
	return Response{status: status, contentType: "application/problem+json", body: func(reqID string) []byte {
		m := map[string]any{}
		for k, v := range extra {
			m[k] = v
		}
		m["type"] = "https://api.eidos.marrolabs.com/errors/" + code
		m["title"] = titleOf(code)
		m["status"] = status
		m["code"] = code
		m["request_id"] = reqID
		b, err := json.Marshal(m)
		if err != nil {
			panic("fakeapi: " + err.Error())
		}
		return b
	}}
}

// Bytes answers with any body and content type, validated against the contract.
func Bytes(status int, contentType string, body []byte) Response {
	return Response{status: status, contentType: contentType, body: func(string) []byte { return body }}
}

// Raw answers exactly as given, without validating anything.
func Raw(status int, contentType string, body []byte, h http.Header) Response {
	return Response{status: status, contentType: contentType, body: func(string) []byte { return body }, header: h, raw: true}
}

// CutBody answers like Bytes (the whole body is validated against the contract)
// but sends the headers, announces the full length, writes only the first after
// bytes of the body and closes the connection: the reader sees a cut mid-stream.
func CutBody(status int, contentType string, body []byte, after int) Response {
	r := Bytes(status, contentType, body)
	r.cut, r.cutAfter = true, max(0, min(after, len(body)-1))
	return r
}

// Hangup closes the connection without answering.
func Hangup() Response { return Response{hangup: true} }

// Delay holds r back for d.
func Delay(d time.Duration, r Response) Response {
	r.delay = d
	return r
}

var (
	titlesOnce sync.Once
	titles     map[string]string
)

// titleOf is the title of the contract's x-eidos-codes catalog.
func titleOf(code string) string {
	titlesOnce.Do(func() {
		var doc struct {
			Components struct {
				Schemas struct {
					Problem struct {
						Properties struct {
							Code struct {
								Codes []struct {
									Code  string `json:"code"`
									Title string `json:"title"`
								} `json:"x-eidos-codes"`
							} `json:"code"`
						} `json:"properties"`
					} `json:"Problem"`
				} `json:"schemas"`
			} `json:"components"`
		}
		if err := json.Unmarshal(specJSON, &doc); err != nil {
			panic("fakeapi: bad embedded contract: " + err.Error())
		}
		titles = map[string]string{}
		for _, c := range doc.Components.Schemas.Problem.Properties.Code.Codes {
			titles[c.Code] = c.Title
		}
	})
	if t, ok := titles[code]; ok {
		return t
	}
	return code
}

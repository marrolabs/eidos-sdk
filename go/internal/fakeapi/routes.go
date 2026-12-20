package fakeapi

import (
	"encoding/json"
	"regexp"
	"strings"
	"sync"
)

type route struct {
	method string
	re     *regexp.Regexp
	opID   string
}

var (
	routesOnce sync.Once
	routeTable []route
)

// routes reads the paths of the embedded contract once.
func routes() []route {
	routesOnce.Do(func() {
		var doc struct {
			Paths map[string]map[string]struct {
				OperationID string `json:"operationId"`
			} `json:"paths"`
		}
		if err := json.Unmarshal(specJSON, &doc); err != nil {
			panic("fakeapi: bad embedded contract: " + err.Error())
		}
		param := regexp.MustCompile(`\{[^}/]+\}`)
		for path, methods := range doc.Paths {
			quoted := regexp.QuoteMeta(path)
			// QuoteMeta escapes the braces: restore them as a segment matcher.
			quoted = strings.NewReplacer(`\{`, "{", `\}`, "}").Replace(quoted)
			pattern := "^" + param.ReplaceAllString(quoted, `[^/]+`) + "$"
			for method, op := range methods {
				if op.OperationID == "" {
					continue
				}
				routeTable = append(routeTable, route{strings.ToUpper(method), regexp.MustCompile(pattern), op.OperationID})
			}
		}
	})
	return routeTable
}

// operationFor maps a method and path to its operationId ("" when unknown).
func operationFor(method, path string) string {
	for _, r := range routes() {
		if r.method == method && r.re.MatchString(path) {
			return r.opID
		}
	}
	return ""
}

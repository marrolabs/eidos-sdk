package main

import "strings"

// oapiCodegenInitialisms is oapi-codegen's default initialism list
// (initialismsList in pkg/codegen/utils.go of the version pinned in
// tools/go.mod), copied verbatim; a test in internal/repotest compares it with
// that source.
var oapiCodegenInitialisms = []string{
	"ACL", "API", "ASCII", "CPU", "CSS", "DNS", "EOF", "GUID", "HTML", "HTTP", "HTTPS", "ID", "IP", "JSON",
	"QPS", "RAM", "RPC", "SLA", "SMTP", "SQL", "SSH", "TCP", "TLS", "TTL", "UDP", "UI", "GID", "UID", "UUID",
	"URI", "URL", "UTF8", "VM", "XML", "XMPP", "XSRF", "XSS", "SIP", "RTP", "AMQP", "DB", "TS",
}

// additionalInitialisms is additional-initialisms of internal/gen/oapi-codegen.yaml,
// in the same order (a test compares them).
var additionalInitialisms = []string{"RUC", "IVA", "SRI", "ICE", "IRBPNR", "VAT", "RIDE", "RIMPE", "OAuth2", "PDF", "SHA"}

// acronyms are the words of an error code or webhook name that Go spells in
// capitals, keyed by their lower case: oapi-codegen's defaults plus the
// additional ones, the same set the name normalizer of gen.go uses.
var acronyms = func() map[string]string {
	m := make(map[string]string, len(oapiCodegenInitialisms)+len(additionalInitialisms))
	for _, l := range [][]string{oapiCodegenInitialisms, additionalInitialisms} {
		for _, w := range l {
			m[strings.ToLower(w)] = w
		}
	}
	return m
}()

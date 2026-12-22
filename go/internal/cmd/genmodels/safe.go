package main

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// Names that come from the contract and end up in generated code are checked
// against strict patterns before use; free text that lands in a comment is
// flattened so it cannot end the comment.
var (
	// schemaNamePattern is a schema name: it becomes (a case variant of) a Go identifier.
	schemaNamePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*$`)
	// webhookNamePattern is a webhook (event type) name such as "receipt.authorized".
	webhookNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)
)

func checkSchemaName(name string) error {
	if !schemaNamePattern.MatchString(name) {
		return fmt.Errorf("nombre de esquema inválido en el contrato: %q", name)
	}
	return nil
}

func checkWebhookName(name string) error {
	if !webhookNamePattern.MatchString(name) {
		return fmt.Errorf("nombre de webhook inválido en el contrato: %q", name)
	}
	return nil
}

// commentText makes one line of contract text safe for a // comment: control,
// format (bidi overrides) and line/paragraph separator characters become spaces.
func commentText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return ' '
		}
		return r
	}, s)
}

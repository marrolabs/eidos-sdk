package eidos

import (
	"strings"
	"unicode"
)

// pathID checks an identifier before it becomes a path segment. The contract
// publishes no pattern for these parameters (they are plain strings), so the
// rule is structural: not empty, not a dot segment (url resolution would drop
// it and move the call to another route) and no character that changes the
// path, the query or the escaping. The error names the parameter, never the
// value. TestContractPublishesNoPathPatterns fails if a pattern appears.
func pathID(name, v string) error {
	if v == "" || v == "." || v == ".." ||
		strings.ContainsFunc(v, func(r rune) bool {
			return r < 0x21 || r == '/' || r == '?' || r == '#' || r == '%' || r == '\\' ||
				unicode.IsControl(r) || unicode.IsSpace(r) || unicode.In(r, unicode.Zs, unicode.Zl, unicode.Zp, unicode.Cf)
		}) {
		return invalid("%s no es un identificador válido (no vacío, sin /, ?, #, %%, espacios ni caracteres de control)", name)
	}
	return nil
}

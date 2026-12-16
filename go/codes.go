package apicore

import "strings"

// Lookup returns the catalog definition for a problem code. The second
// return value is false for a code that is not in the catalog. The catalog
// is generated from catalog/codes.json into codes_gen.go; see SPEC.md
// sections 7.2 and 8.
func Lookup(code string) (CodeDef, bool) {
	def, ok := Codes[code]
	return def, ok
}

// CategoryOf returns the first segment of a dotted problem code. See
// SPEC.md sections 2 (Category) and 7.2.
func CategoryOf(code string) string {
	if i := strings.IndexByte(code, '.'); i >= 0 {
		return code[:i]
	}
	return code
}

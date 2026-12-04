package css

import "strings"

// vendorPrefix is the prefix the templates give the paged-media
// properties, values and at-rules of the renderer they were written for
// (`float-defer-page`, `page-group`, `text-replace`, `pdf-form`,
// `@overlay`, `@quirks`, `element()`, `flow()`) and the input types
// (`pdf-signature`). StripVendor removes it, with or without the
// leading dash, so the rest of the code reads the names unprefixed, and
// the unprefixed forms are accepted as well.
const vendorPrefix = "prince-"

// StripVendor returns name without the vendor prefix.
func StripVendor(name string) string {
	n := strings.TrimPrefix(name, "-")
	if strings.HasPrefix(n, vendorPrefix) {
		return n[len(vendorPrefix):]
	}
	return name
}

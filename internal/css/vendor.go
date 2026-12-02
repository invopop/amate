package css

import "strings"

// vendorPrefix is the prefix the templates give the paged-media
// properties, values and at-rules of the renderer they were written for
// (`float-defer-page`, `page-group`, `text-replace`, `@overlay`,
// `@quirks`, `element()`, `flow()`). stripVendor removes it, with or
// without the leading dash, so the rest of the package reads the names
// unprefixed; the unprefixed forms are accepted as well.
const vendorPrefix = "prince-"

func stripVendor(name string) string {
	n := strings.TrimPrefix(name, "-")
	if strings.HasPrefix(n, vendorPrefix) {
		return n[len(vendorPrefix):]
	}
	return name
}

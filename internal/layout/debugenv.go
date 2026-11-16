package layout

import (
	"fmt"
	"os"
)

// tableDebug prints the column sizing of a table when MERINO_TABLEDBG is
// set, for comparing the distribution against the reference.
func tableDebug(cols []column, W float64) {
	if os.Getenv("MERINO_TABLEDBG") == "" {
		return
	}
	fmt.Fprintf(os.Stderr, "table W=%.2f:", W)
	for i, c := range cols {
		fmt.Fprintf(os.Stderr, " [%d min=%.2f max=%.2f w=%.2f", i, c.min, c.max, c.width)
		if c.pct > 0 {
			fmt.Fprintf(os.Stderr, " pct=%.0f", c.pct)
		}
		if c.fixed >= 0 {
			fmt.Fprintf(os.Stderr, " fixed=%.2f", c.fixed)
		}
		fmt.Fprint(os.Stderr, "]")
	}
	fmt.Fprintln(os.Stderr)
}

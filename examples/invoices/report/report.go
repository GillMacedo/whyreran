// Package report writes invoice totals as CSV.
package report

import (
	"fmt"
	"os"
	"strings"
)

// Write saves totals to path as CSV.
func Write(path string, totals map[string]int64, order []string) error {
	var b strings.Builder
	b.WriteString("customer,cents\n")
	for _, c := range order {
		fmt.Fprintf(&b, "%s,%d\n", c, totals[c])
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

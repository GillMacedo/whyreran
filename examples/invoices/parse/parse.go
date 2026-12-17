// Package parse reads invoice lines like "hosting 12.00".
package parse

import (
	"fmt"
	"strconv"
	"strings"
)

// Cents parses one line and returns the item and its amount in cents.
func Cents(line string) (string, int64, error) {
	f := strings.Fields(line)
	if len(f) != 2 {
		return "", 0, fmt.Errorf("want 2 fields, got %d", len(f))
	}
	whole, frac, _ := strings.Cut(f[1], ".")
	if len(frac) > 2 {
		return "", 0, fmt.Errorf("too many decimals in %q", f[1])
	}
	for len(frac) < 2 {
		frac += "0"
	}
	n, err := strconv.ParseInt(whole+frac, 10, 64)
	if err != nil {
		return "", 0, err
	}
	return f[0], n, nil
}

// Package render formats an invoice as text.
package render

import "fmt"

// Line is one invoice line.
type Line struct {
	Item  string
	Cents int64
}

// Text renders lines and a total.
func Text(lines []Line) string {
	var total int64
	out := ""
	for _, l := range lines {
		out += fmt.Sprintf("%-10s %8.2f\n", l.Item, float64(l.Cents)/100)
		total += l.Cents
	}
	return out + fmt.Sprintf("%-10s %8.2f\n", "total", float64(total)/100)
}

// Package money adds amounts in cents.
package money

// Sum adds amounts.
func Sum(cents ...int64) int64 {
	var t int64
	for _, c := range cents {
		t += c
	}
	return t
}

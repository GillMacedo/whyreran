package money

import "testing"

func TestSum(t *testing.T) {
	if got := Sum(1200, 450); got != 1650 {
		t.Fatalf("got %d", got)
	}
}

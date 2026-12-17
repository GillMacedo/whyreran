package render

import (
	"os"
	"testing"
)

// TestText compares with a golden file in testdata.
func TestText(t *testing.T) {
	want, err := os.ReadFile("testdata/invoice.golden")
	if err != nil {
		t.Fatal(err)
	}
	got := Text([]Line{{"hosting", 1200}, {"support", 450}})
	if got != string(want) {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

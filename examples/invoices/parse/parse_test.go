package parse

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestCases runs every file in testdata/cases. Each file has an input line
// and the expected cents on the second line.
func TestCases(t *testing.T) {
	entries, err := os.ReadDir("testdata/cases")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join("testdata/cases", e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		in, want, _ := strings.Cut(strings.TrimSpace(string(data)), "\n")
		_, got, err := Cents(in)
		if err != nil {
			t.Fatalf("%s: %v", e.Name(), err)
		}
		if strconv.FormatInt(got, 10) != want {
			t.Errorf("%s: got %d, want %s", e.Name(), got, want)
		}
	}
}

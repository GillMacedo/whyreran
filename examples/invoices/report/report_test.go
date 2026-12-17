package report

import (
	"os"
	"testing"
)

// TestWrite writes into testdata and reads the file back. Writing a file the
// test also reads keeps go test from storing the result.
func TestWrite(t *testing.T) {
	path := "testdata/out.csv"
	if err := Write(path, map[string]int64{"acme": 1650}, []string{"acme"}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "customer,cents\nacme,1650\n" {
		t.Fatalf("got %q", got)
	}
}

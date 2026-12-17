package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func readCapture(t *testing.T, name string) (string, string) {
	t.Helper()
	out, err := os.ReadFile(filepath.Join("testdata", name+".stdout"))
	if err != nil {
		t.Fatal(err)
	}
	errb, err := os.ReadFile(filepath.Join("testdata", name+".stderr"))
	if err != nil {
		t.Fatal(err)
	}
	return string(out), string(errb)
}

func parseCapture(t *testing.T, name string) (*Record, error) {
	t.Helper()
	stdout, stderr := readCapture(t, name)
	rec := &Record{}
	if err := parseRun(rec, stdout, stderr); err != nil {
		return rec, err
	}
	return rec, checkRun(rec)
}

func pkg(rec *Record, path string) *Package {
	for _, p := range rec.Packages {
		if p.ImportPath == path {
			return p
		}
	}
	return nil
}

var goVersions = []string{"", "-go122"}

func TestParseColdRun(t *testing.T) {
	for _, v := range goVersions {
		rec, err := parseCapture(t, "cold"+v)
		if err != nil {
			t.Fatalf("%s: %v", v, err)
		}
		ok := pkg(rec, "example.com/m/ok")
		if ok == nil || ok.Result != resRan || len(ok.Saved) != 2 {
			t.Fatalf("%s: ok = %+v", v, ok)
		}
		for _, l := range ok.Lookups {
			if l.Outcome != outNoInputs {
				t.Errorf("%s: lookup outcome %q, want %q", v, l.Outcome, outNoInputs)
			}
		}
		w := pkg(rec, "example.com/m/writes")
		if w == nil || len(w.Saved) != 0 || len(w.TooNew) != 1 || !strings.HasSuffix(w.TooNew[0], "writes/testdata/out.txt") {
			t.Fatalf("%s: writes = %+v", v, w)
		}
	}
}

func TestParseWarmRun(t *testing.T) {
	for _, v := range goVersions {
		rec, err := parseCapture(t, "warm"+v)
		if err != nil {
			t.Fatalf("%s: %v", v, err)
		}
		ok := pkg(rec, "example.com/m/ok")
		if ok.Result != resCached || len(ok.Lookups) == 0 || ok.Lookups[len(ok.Lookups)-1].Outcome != outHit {
			t.Fatalf("%s: ok = %+v", v, ok)
		}
		reason, unk := ranReason(rec, pkg(rec, "example.com/m/writes"))
		if unk || !strings.Contains(reason, "no stored result") {
			t.Fatalf("%s: writes reason %q", v, reason)
		}
	}
}

func TestParseJSON(t *testing.T) {
	for _, v := range goVersions {
		rec, err := parseCapture(t, "json"+v)
		if err != nil {
			t.Fatalf("%s: %v", v, err)
		}
		if p := pkg(rec, "example.com/m/ok"); p == nil || p.Result != resRan {
			t.Fatalf("%s: %+v", v, p)
		}
	}
}

func TestParseCount1(t *testing.T) {
	for _, v := range goVersions {
		rec, err := parseCapture(t, "count1"+v)
		if err != nil {
			t.Fatalf("%s: %v", v, err)
		}
		if len(rec.RunNotes) != 1 || !strings.Contains(rec.RunNotes[0], "-test.count=1") {
			t.Fatalf("%s: notes %q", v, rec.RunNotes)
		}
	}
}

func TestRefuseFailedRuns(t *testing.T) {
	for _, v := range goVersions {
		_, err := parseCapture(t, "buildfail"+v)
		if err == nil || !strings.Contains(err.Error(), "example.com/m/broken failed to build") {
			t.Errorf("buildfail%s: %v", v, err)
		}
		_, err = parseCapture(t, "testfail"+v)
		if err == nil || !strings.Contains(err.Error(), "tests failed in example.com/m/failing") {
			t.Errorf("testfail%s: %v", v, err)
		}
	}
}

func TestRefuseBadCommandOutput(t *testing.T) {
	stdout, stderr := readCapture(t, "warm")
	cases := map[string][2]string{
		"empty":            {"", ""},
		"garbage":          {"\x00\xff garbage\n", "not a go command\n"},
		"stdout only":      {stdout, ""},
		"stderr only":      {"", stderr},
		"vet output":       {"", "# example.com/m/ok\nok/ok_test.go:3:2: fmt.Printf format %d has arg s of wrong type string\n"},
		"first line only":  {strings.SplitAfter(stdout, "\n")[0], stderr},
		"exit 0 but FAIL":  {"FAIL\texample.com/m/ok\t0.01s\n", stderr},
		"cached, no debug": {"ok  \texample.com/m/ok\t(cached)\n", ""},
	}
	for name, c := range cases {
		rec := &Record{}
		if err := parseRun(rec, c[0], c[1]); err != nil {
			continue
		}
		if err := checkRun(rec); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	rec := &Record{ExitCode: 1}
	parseRun(rec, stdout, stderr)
	if err := checkRun(rec); err == nil || !strings.Contains(err.Error(), "exited with code 1") {
		t.Errorf("non-zero exit with passing output: %v", err)
	}
}

// TestRefuseCutOutput cuts real output at every line and checks that no
// prefix that drops a result is accepted as a full run.
func TestRefuseCutOutput(t *testing.T) {
	for _, v := range goVersions {
		stdout, stderr := readCapture(t, "warm"+v)
		lines := strings.SplitAfter(stdout, "\n")
		for i := 0; i < len(lines)-1; i++ {
			rec := &Record{}
			parseRun(rec, strings.Join(lines[:i], ""), stderr)
			if err := checkRun(rec); err == nil {
				t.Errorf("warm%s cut after %d lines: accepted", v, i)
			}
		}
	}
}

func exampleRecord(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "examples", "records", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestParseRecordRefusals(t *testing.T) {
	good := exampleRecord(t, "before.json")
	if _, err := parseRecord("good", good); err != nil {
		t.Fatal(err)
	}
	stdout, stderr := readCapture(t, "buildfail")
	mutate := func(f func(r *Record)) []byte {
		var r Record
		if err := json.Unmarshal(good, &r); err != nil {
			t.Fatal(err)
		}
		f(&r)
		b, _ := json.Marshal(&r)
		return b
	}
	cases := map[string][]byte{
		"empty":          {},
		"blank":          []byte("\n \n"),
		"garbage":        []byte("\x00\x01\x02garbage"),
		"gzip":           {0x1f, 0x8b, 8, 0},
		"go test output": []byte(stdout + stderr),
		"other json":     []byte(`{"name":"x"}`),
		"json array":     []byte(`[1,2]`),
		"two records":    append(append([]byte{}, good...), good...),
		"version 2":      mutate(func(r *Record) { r.Version = 2 }),
		"incomplete":     mutate(func(r *Record) { r.Complete = false }),
		"failed exit":    mutate(func(r *Record) { r.ExitCode = 1 }),
		"failed package": mutate(func(r *Record) { r.Packages[0].Result = resFailed }),
		"build failed":   mutate(func(r *Record) { r.Packages[0].Result = resBuildFailed }),
		"unknown result": mutate(func(r *Record) { r.Packages[0].Result = "maybe" }),
		"no packages":    mutate(func(r *Record) { r.Packages = nil }),
		"only no tests": mutate(func(r *Record) {
			for _, p := range r.Packages {
				p.Result = resNoTests
			}
		}),
		"utf16":            append([]byte{0xff, 0xfe}, good...),
		"missing complete": bytes.Replace(good, []byte(`"complete": true`), []byte(`"done": true`), 1),
	}
	for name, data := range cases {
		if _, err := parseRecord(name, data); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// TestRecordCutAtEveryByte checks that a record cut anywhere is refused.
func TestRecordCutAtEveryByte(t *testing.T) {
	for _, name := range []string{"before.json", "after.json"} {
		good := exampleRecord(t, name)
		end := len(bytes.TrimRight(good, "\n"))
		for i := 0; i < end; i++ {
			if _, err := parseRecord(name, good[:i]); err == nil {
				t.Fatalf("%s cut at byte %d of %d: accepted", name, i, len(good))
			}
		}
	}
}

func TestReadCacheEntry(t *testing.T) {
	dir := t.TempDir()
	id := strings.Repeat("ab", 32)
	out := strings.Repeat("cd", 32)
	log := "# test log\nopen testdata/x\ngetenv HOME\n"
	write := func(entry, data string) {
		os.MkdirAll(filepath.Join(dir, "ab"), 0o755)
		os.MkdirAll(filepath.Join(dir, "cd"), 0o755)
		os.WriteFile(filepath.Join(dir, "ab", id+"-a"), []byte(entry), 0o644)
		os.WriteFile(filepath.Join(dir, "cd", out+"-d"), []byte(data), 0o644)
	}
	entry := func(size int) string {
		return "v1 " + id + " " + out + " " + pad(size) + " " + pad(12345) + "\n"
	}
	write(entry(len(log)), log)
	got, err := readCacheEntry(dir, id)
	if err != nil || string(got) != log {
		t.Fatalf("got %q, %v", got, err)
	}
	bad := map[string][2]string{
		"size mismatch":  {entry(len(log) + 1), log},
		"not a test log": {entry(5), "hello"},
		"cut log":        {entry(len(log) - 3), log[:len(log)-3]},
		"bad header":     {"v2 " + id + " " + out + " 1 1\n", log},
		"empty entry":    {"", log},
	}
	for name, c := range bad {
		write(c[0], c[1])
		if _, err := readCacheEntry(dir, id); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := readCacheEntry(dir, strings.Repeat("ef", 32)); err == nil {
		t.Error("missing entry accepted")
	}
}

func pad(n int) string {
	s := strings.Repeat(" ", 20) + itoa(n)
	return s[len(s)-20:]
}

func itoa(n int) string {
	return strconv.Itoa(n)
}

func TestParseTestLog(t *testing.T) {
	root := t.TempDir()
	pkgDir := filepath.Join(root, "p")
	os.MkdirAll(filepath.Join(pkgDir, "testdata", "d"), 0o755)
	os.WriteFile(filepath.Join(pkgDir, "testdata", "a.txt"), []byte("a"), 0o644)
	os.WriteFile(filepath.Join(pkgDir, "testdata", "d", "e.txt"), []byte("e"), 0o644)
	outside := t.TempDir()
	log := "# test log\ngetenv HOME\ngetenv WHYRERAN_UNSET\nopen testdata/a.txt\nopen testdata/a.txt\nopen testdata/d\nstat " + outside + "\nchdir " + filepath.Join(pkgDir, "testdata") + "\nopen d/e.txt\n"
	ins, outsideN, err := parseTestLog([]byte(log), pkgDir, root, []string{"HOME=/home/x"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if outsideN != 1 {
		t.Errorf("outside inputs: %d, want 1", outsideN)
	}
	var got []string
	for _, in := range ins {
		s := in.Op + " " + in.Rel
		if in.Op == "getenv" {
			s = in.Op + " " + in.Name
			if in.Set {
				s += " set"
			}
		}
		got = append(got, s)
	}
	want := []string{"getenv HOME set", "getenv WHYRERAN_UNSET", "open p/testdata/a.txt", "open p/testdata/d", "chdir p/testdata", "open p/testdata/d/e.txt"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	if ins[3].Entries == nil || ins[3].Entries[0].Name != "e.txt" {
		t.Errorf("directory entries not recorded: %+v", ins[3])
	}
	if ins[0].ValueHash == "" || strings.Contains(ins[0].ValueHash, "/home/x") {
		t.Errorf("env value hash %q", ins[0].ValueHash)
	}
	for _, bad := range []string{"# test log\nopen\n", "# test log\nwrite x\n"} {
		if _, _, err := parseTestLog([]byte(bad), pkgDir, root, nil, time.Now()); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestCompareStat(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	file := func(size int64, hash string, mt time.Time) *Input {
		return &Input{Op: "open", Rel: "f", Stat: &Stat{Exists: true, Size: size, ContentHash: hash, ModTime: mt, Mode: 0o644}}
	}
	cases := []struct {
		a, b *Input
		want string
	}{
		{file(1, "h", t0), file(1, "h", t0), ""},
		{file(1, "h", t0), file(1, "h", t0.Add(time.Hour)), "mtime"},
		{file(1, "h", t0), file(1, "g", t0.Add(time.Hour)), "content"},
		{file(1, "h", t0), file(1, "g", t0), "content"},
		{file(1, "h", t0), file(2, "g", t0), "content"},
		{file(1, "h", t0), &Input{Op: "open", Rel: "f", Stat: &Stat{}}, "content"},
		{file(1, "", t0), file(1, "", t0.Add(time.Hour)), "other"},
	}
	for i, c := range cases {
		if got, _ := compareStat(c.a, c.b); got != c.want {
			t.Errorf("case %d: got %q, want %q", i, got, c.want)
		}
	}
	dir := func(mt time.Time, entries ...Entry) *Input {
		return &Input{Op: "open", Rel: "d", Stat: &Stat{Exists: true, IsDir: true, ModTime: mt, Mode: 0o755}, Entries: entries}
	}
	e := func(name, hash string, mt time.Time) Entry {
		return Entry{Name: name, Stat: Stat{Exists: true, Size: 1, ContentHash: hash, ModTime: mt}}
	}
	if got, _ := compareStat(dir(t0, e("a", "h", t0)), dir(t0.Add(1), e("a", "h", t0.Add(1)))); got != "mtime" {
		t.Errorf("dir mtime only: %q", got)
	}
	if got, _ := compareStat(dir(t0, e("a", "h", t0)), dir(t0, e("a", "h", t0), e("b", "h", t0))); got != "content" {
		t.Errorf("dir entry added: %q", got)
	}
	if got, _ := compareStat(dir(t0, e("a", "h", t0)), dir(t0, e("a", "x", t0))); got != "content" {
		t.Errorf("dir entry changed: %q", got)
	}
}

func TestEnvHashHidesValue(t *testing.T) {
	h := shortHash("TOKEN", "secret-value")
	if strings.Contains(h, "secret") || h == shortHash("TOKEN", "other") || h != shortHash("TOKEN", "secret-value") {
		t.Fatal(h)
	}
}

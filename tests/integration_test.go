// Package tests runs whyreran end to end: it builds the tool, records real
// go test runs of small modules with their own GOCACHE, and checks explain
// and diff, including inputs that must be refused.
package tests

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

var (
	tool    string
	goBin   string
	baseEnv []string
)

func TestMain(m *testing.M) {
	code := func() int {
		tmp, err := os.MkdirTemp("", "whyreran-tests-")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		defer os.RemoveAll(tmp)
		goBin = filepath.Join(runtime.GOROOT(), "bin", "go")
		if _, err := os.Stat(goBin); err != nil {
			goBin = "go"
		}
		tool = filepath.Join(tmp, "whyreran")
		if runtime.GOOS == "windows" {
			tool += ".exe"
		}
		build := exec.Command(goBin, "build", "-o", tool, "../plugin/scripts")
		if out, err := build.CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "build: %v\n%s", err, out)
			return 1
		}
		for _, kv := range os.Environ() {
			k, _, _ := strings.Cut(kv, "=")
			switch k {
			case "GOCACHE", "GODEBUG", "GOFLAGS", "GOTOOLCHAIN", "PATH", "GITHUB_SHA", "WHYRERAN_VALUE":
				continue
			}
			baseEnv = append(baseEnv, kv)
		}
		path := filepath.Dir(goBin) + string(os.PathListSeparator) + os.Getenv("PATH")
		baseEnv = append(baseEnv, "PATH="+path, "GOFLAGS=-mod=mod", "GOTOOLCHAIN=local")
		return m.Run()
	}()
	os.Exit(code)
}

var past = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// module writes files under a new directory and sets every time to past,
// as if checked out long ago.
func module(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	files["go.mod"] = "module example.com/m\n\ngo 1.22\n"
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	setTimes(t, dir, past)
	return dir
}

// setTimes sets every file and directory under dir to tm, like a fresh
// clone does with the clone time.
func setTimes(t *testing.T, dir string, tm time.Time) {
	t.Helper()
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(p, tm, tm)
	})
	if err != nil {
		t.Fatal(err)
	}
}

type result struct {
	code   int
	stdout string
	stderr string
}

func runTool(t *testing.T, dir, gocache string, env []string, args ...string) result {
	t.Helper()
	cmd := exec.Command(tool, args...)
	cmd.Dir = dir
	cmd.Env = append(append(append([]string{}, baseEnv...), "GOCACHE="+gocache), env...)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return result{code, out.String(), errb.String()}
}

func record(t *testing.T, dir, gocache, out string, env []string, cmd ...string) {
	t.Helper()
	args := append([]string{"record", "-o", out, "--", goBin}, cmd...)
	r := runTool(t, dir, gocache, env, args...)
	if r.code != 0 {
		t.Fatalf("record exited %d\nstdout:\n%s\nstderr:\n%s", r.code, r.stdout, r.stderr)
	}
	if strings.Contains(r.stderr, "testcache:") {
		t.Errorf("testcache lines leaked to stderr:\n%s", r.stderr)
	}
}

func must(t *testing.T, r result, code int, wants ...string) {
	t.Helper()
	if r.code != code {
		t.Errorf("exit %d, want %d\nstdout:\n%s\nstderr:\n%s", r.code, code, r.stdout, r.stderr)
	}
	all := r.stdout + r.stderr
	for _, w := range wants {
		if !strings.Contains(all, w) {
			t.Errorf("output lacks %q\nstdout:\n%s\nstderr:\n%s", w, r.stdout, r.stderr)
		}
	}
}

func mustNot(t *testing.T, r result, unwanted ...string) {
	t.Helper()
	for _, u := range unwanted {
		if strings.Contains(r.stdout+r.stderr, u) {
			t.Errorf("output has %q\nstdout:\n%s\nstderr:\n%s", u, r.stdout, r.stderr)
		}
	}
}

const golden = `package golden

import (
	"os"
	"testing"
)

func TestGolden(t *testing.T) {
	if _, err := os.ReadFile("testdata/want.txt"); err != nil {
		t.Fatal(err)
	}
}
`

const pure = `package pure

import "testing"

func TestPure(t *testing.T) {
	if 1+1 != 2 {
		t.Fatal("math")
	}
}
`

const envTest = `package envread

import (
	"os"
	"testing"
)

func TestEnv(t *testing.T) {
	_ = os.Getenv("WHYRERAN_VALUE")
}
`

const dirTest = `package cases

import (
	"os"
	"testing"
)

func TestCases(t *testing.T) {
	entries, err := os.ReadDir("testdata")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("no cases")
	}
}
`

const writesTest = `package writes

import (
	"os"
	"testing"
)

func TestWrites(t *testing.T) {
	if err := os.WriteFile("testdata/out.txt", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile("testdata/out.txt"); err != nil {
		t.Fatal(err)
	}
}
`

func standard(t *testing.T) string {
	return module(t, map[string]string{
		"golden/golden_test.go":    golden,
		"golden/testdata/want.txt": "hello\n",
		"pure/pure_test.go":        pure,
		"envread/env_test.go":      envTest,
		"cases/cases_test.go":      dirTest,
		"cases/testdata/a.txt":     "a\n",
	})
}

// TestFreshClone is the CI case: same path, same GOCACHE, every file gets
// a new modification time.
func TestFreshClone(t *testing.T) {
	dir := standard(t)
	cache, recs := t.TempDir(), t.TempDir()
	a, b := filepath.Join(recs, "a.json"), filepath.Join(recs, "b.json")
	record(t, dir, cache, a, []string{"WHYRERAN_VALUE=1"}, "test", "./...")
	setTimes(t, dir, past.Add(24*time.Hour))
	record(t, dir, cache, b, []string{"WHYRERAN_VALUE=1"}, "test", "./...")

	r := runTool(t, dir, cache, nil, "diff", a, b)
	must(t, r, 0,
		"4 packages with tests in B: 2 reused a cached result, 2 ran again",
		"example.com/m/golden ran again: only modification times changed",
		"golden/testdata/want.txt: modified 2026-01-02 03:04:05.000 UTC, then 2026-01-03 03:04:05.000 UTC",
		"example.com/m/cases ran again: only modification times changed",
		"cases/testdata/: same entries and content, new modification time on the directory and 1 entry",
		"Reused a cached result in B: example.com/m/envread, example.com/m/pure")
	must(t, runTool(t, dir, cache, nil, "diff", "-fail", a, b), 1)

	r = runTool(t, dir, cache, nil, "explain", a)
	must(t, r, 0,
		"example.com/m/golden runs again: it checks files by modification time",
		"example.com/m/cases runs again: it checks files by modification time",
		"example.com/m/envread reads WHYRERAN_VALUE",
		"example.com/m/pure")
	must(t, runTool(t, dir, cache, nil, "explain", "-fail", a), 1)
}

// TestRestoredTimesStayQuiet checks that the fix works: with the same
// times, every package reuses its result and -fail exits 0.
func TestRestoredTimesStayQuiet(t *testing.T) {
	dir := standard(t)
	cache, recs := t.TempDir(), t.TempDir()
	a, b := filepath.Join(recs, "a.json"), filepath.Join(recs, "b.json")
	record(t, dir, cache, a, nil, "test", "./...")
	setTimes(t, dir, past)
	record(t, dir, cache, b, nil, "test", "./...")
	r := runTool(t, dir, cache, nil, "diff", "-fail", a, b)
	must(t, r, 0, "4 packages with tests in B: 4 reused a cached result, 0 ran again")
	mustNot(t, r, "ran again:")
}

// TestHealthyModuleStaysQuiet: tests that read nothing from the module
// survive a fresh clone, and explain -fail exits 0.
func TestHealthyModuleStaysQuiet(t *testing.T) {
	dir := module(t, map[string]string{
		"pure/pure_test.go":   pure,
		"other/other_test.go": strings.Replace(pure, "package pure", "package other", 1),
	})
	cache, recs := t.TempDir(), t.TempDir()
	a, b := filepath.Join(recs, "a.json"), filepath.Join(recs, "b.json")
	record(t, dir, cache, a, nil, "test", "./...")
	setTimes(t, dir, past.Add(time.Hour))
	record(t, dir, cache, b, nil, "test", "./...")
	r := runTool(t, dir, cache, nil, "explain", "-fail", a)
	must(t, r, 0, "2 packages read no file or environment variable that a fresh clone changes")
	mustNot(t, r, "runs again", "can't be checked")
	r = runTool(t, dir, cache, nil, "diff", "-fail", a, b)
	must(t, r, 0, "2 reused a cached result, 0 ran again")
}

func TestContentChange(t *testing.T) {
	dir := standard(t)
	cache, recs := t.TempDir(), t.TempDir()
	a, b := filepath.Join(recs, "a.json"), filepath.Join(recs, "b.json")
	record(t, dir, cache, a, nil, "test", "./golden")
	// Same size, different content, new time.
	p := filepath.Join(dir, "golden", "testdata", "want.txt")
	os.WriteFile(p, []byte("HELLO\n"), 0o644)
	os.Chtimes(p, past.Add(time.Hour), past.Add(time.Hour))
	record(t, dir, cache, b, nil, "test", "./golden")
	r := runTool(t, dir, cache, nil, "diff", a, b)
	must(t, r, 0, "example.com/m/golden ran again: files it reads changed", "golden/testdata/want.txt: content changed (6 bytes, then 6)")
	mustNot(t, r, "only modification times")
}

func TestEnvChange(t *testing.T) {
	dir := standard(t)
	cache, recs := t.TempDir(), t.TempDir()
	a, b := filepath.Join(recs, "a.json"), filepath.Join(recs, "b.json")
	record(t, dir, cache, a, []string{"WHYRERAN_VALUE=first-secret"}, "test", "./envread", "./pure")
	record(t, dir, cache, b, []string{"WHYRERAN_VALUE=second-secret"}, "test", "./envread", "./pure")
	r := runTool(t, dir, cache, nil, "diff", a, b)
	must(t, r, 0, "example.com/m/envread ran again: environment changed", "WHYRERAN_VALUE: value changed (values aren't recorded)")
	mustNot(t, r, "secret")
	for _, f := range []string{a, b} {
		data, _ := os.ReadFile(f)
		if bytes.Contains(data, []byte("secret")) {
			t.Errorf("%s stores an environment value", f)
		}
	}
	// Unset in B.
	c := filepath.Join(recs, "c.json")
	record(t, dir, cache, c, nil, "test", "./envread", "./pure")
	must(t, runTool(t, dir, cache, nil, "diff", b, c), 0, "WHYRERAN_VALUE: set in A, unset in B")
}

func TestFewerPackagesInB(t *testing.T) {
	dir := standard(t)
	cache, recs := t.TempDir(), t.TempDir()
	a, b := filepath.Join(recs, "a.json"), filepath.Join(recs, "b.json")
	record(t, dir, cache, a, nil, "test", "./...")
	record(t, dir, cache, b, nil, "test", "./pure")
	r := runTool(t, dir, cache, nil, "diff", "-fail", a, b)
	must(t, r, 0, "1 package with tests in B: 1 reused a cached result, 0 ran again", "Tested in A but not in B, so not compared: example.com/m/cases, example.com/m/envread, example.com/m/golden")
}

func TestCacheNotRestored(t *testing.T) {
	dir := standard(t)
	recs := t.TempDir()
	a, b := filepath.Join(recs, "a.json"), filepath.Join(recs, "b.json")
	record(t, dir, t.TempDir(), a, nil, "test", "./pure")
	record(t, dir, t.TempDir(), b, nil, "test", "./pure")
	must(t, runTool(t, dir, t.TempDir(), nil, "diff", a, b), 0, "example.com/m/pure ran again: B's GOCACHE didn't have A's result")
}

func TestTestBinaryChanged(t *testing.T) {
	dir := standard(t)
	cache, recs := t.TempDir(), t.TempDir()
	a, b := filepath.Join(recs, "a.json"), filepath.Join(recs, "b.json")
	record(t, dir, cache, a, nil, "test", "./pure")
	p := filepath.Join(dir, "pure", "pure_test.go")
	os.WriteFile(p, []byte(pure+"\nfunc TestMore(t *testing.T) {}\n"), 0o644)
	os.Chtimes(p, past, past)
	record(t, dir, cache, b, nil, "test", "./pure")
	must(t, runTool(t, dir, cache, nil, "diff", a, b), 0, "example.com/m/pure ran again: the test binary or its flags changed")

	// A cacheable flag that differs also changes the test ID.
	c := filepath.Join(recs, "c.json")
	record(t, dir, cache, c, nil, "test", "-run", "TestPure", "./pure")
	must(t, runTool(t, dir, cache, nil, "diff", b, c), 0, "the test binary or its flags changed", "The go test command changed")
}

func TestWritesItsOwnInput(t *testing.T) {
	dir := module(t, map[string]string{
		"writes/w_test.go":         writesTest,
		"writes/testdata/keep.txt": "",
		"pure/pure_test.go":        pure,
	})
	cache, recs := t.TempDir(), t.TempDir()
	a, b := filepath.Join(recs, "a.json"), filepath.Join(recs, "b.json")
	record(t, dir, cache, a, nil, "test", "./...")
	record(t, dir, cache, b, nil, "test", "./...")
	r := runTool(t, dir, cache, nil, "explain", a)
	must(t, r, 0, "example.com/m/writes stores no result: a file it reads is too new", "writes/testdata/out.txt was modified less than 2 seconds", "written during the run")
	must(t, runTool(t, dir, cache, nil, "explain", "-fail", a), 1)
	must(t, runTool(t, dir, cache, nil, "diff", a, b), 0, "example.com/m/writes ran again: A stored no result for it", "Reused a cached result in B: example.com/m/pure")
}

func TestCount1(t *testing.T) {
	dir := standard(t)
	cache, recs := t.TempDir(), t.TempDir()
	a, b := filepath.Join(recs, "a.json"), filepath.Join(recs, "b.json")
	record(t, dir, cache, a, nil, "test", "-count=1", "./pure")
	record(t, dir, cache, b, nil, "test", "-count=1", "./pure")
	r := runTool(t, dir, cache, nil, "explain", "-fail", a)
	must(t, r, 1, "caching is off for the whole run because of the test flag -test.count=1", "stores no result: caching was off")
	must(t, runTool(t, dir, cache, nil, "diff", a, b), 0, "example.com/m/pure ran again: caching was off in B")
}

func TestJSONOutput(t *testing.T) {
	dir := standard(t)
	cache, recs := t.TempDir(), t.TempDir()
	a, b := filepath.Join(recs, "a.json"), filepath.Join(recs, "b.json")
	record(t, dir, cache, a, nil, "test", "-json", "./golden", "./pure")
	setTimes(t, dir, past.Add(time.Hour))
	record(t, dir, cache, b, nil, "test", "-json", "./golden", "./pure")
	must(t, runTool(t, dir, cache, nil, "diff", a, b), 0, "example.com/m/golden ran again: only modification times changed", "Reused a cached result in B: example.com/m/pure")
}

func TestGODEBUGKeptAndCompared(t *testing.T) {
	dir := standard(t)
	cache, recs := t.TempDir(), t.TempDir()
	a, b := filepath.Join(recs, "a.json"), filepath.Join(recs, "b.json")
	record(t, dir, cache, a, nil, "test", "./pure")
	record(t, dir, cache, b, []string{"GODEBUG=panicnil=0"}, "test", "./pure")
	r := runTool(t, dir, cache, nil, "diff", a, b)
	out, err := exec.Command(goBin, "env", "GOVERSION").Output()
	if err != nil {
		t.Fatal(err)
	}
	if v := strings.TrimSpace(string(out)); v < "go1.23" && len(v) == len("go1.22.12") {
		// Go 1.22 doesn't hash GODEBUG, so the result is reused.
		must(t, r, 0, "1 reused a cached result, 0 ran again")
		mustNot(t, r, "GODEBUG differs", "GODEBUG changed")
		return
	}
	must(t, r, 0, "GODEBUG differs", "example.com/m/pure ran again: GODEBUG changed")
}

// TestRecordRefusesBadRuns: no record is written for runs that can't be
// explained, and the exit code is 2.
func TestRecordRefusesBadRuns(t *testing.T) {
	dir := module(t, map[string]string{
		"pure/pure_test.go":     pure,
		"failing/f_test.go":     "package failing\n\nimport \"testing\"\n\nfunc TestF(t *testing.T) { t.Fatal(\"no\") }\n",
		"broken/b.go":           "package broken\n\nfunc X() int { return \"s\" }\n",
		"broken/b_test.go":      "package broken\n\nimport \"testing\"\n\nfunc TestB(t *testing.T) {}\n",
		"testsbroken/t.go":      "package testsbroken\n",
		"testsbroken/t_test.go": "package testsbroken\n\nimport \"testing\"\n\nfunc TestB(t *testing.T) { undefined() }\n",
		"panics/p_test.go":      "package panics\n\nimport \"testing\"\n\nfunc TestP(t *testing.T) { panic(\"boom\") }\n",
	})
	cache := t.TempDir()
	cases := map[string][]string{
		"build failed":      {goBin, "test", "./pure", "./broken"},
		"test build failed": {goBin, "test", "./pure", "./testsbroken"},
		"test failed":       {goBin, "test", "./pure", "./failing"},
		"test panicked":     {goBin, "test", "./pure", "./panics"},
		"no packages":       {goBin, "test", "./nothing/..."},
		"local mode":        {goBin, "test"},
		"vet only":          {goBin, "vet", "./pure"},
		"not go":            {"sh", "-c", "echo ok"},
		"garbage":           {"sh", "-c", "printf '\\377\\376garbage'"},
		"empty":             {"true"},
		"cut stdout":        {"sh", "-c", goBin + " test ./pure ./golden 2>&1 | head -n 1"},
		"cut json":          {"sh", "-c", goBin + " test -json ./pure | head -c 120"},
		"environment wiped": {"env", "-i", "PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "GOCACHE=" + cache, goBin, "test", "./pure"},
		"command not found": {"whyreran-no-such-command"},
		"failure then pass": {"sh", "-c", goBin + " test ./failing; " + goBin + " test ./pure"},
		"pass then nonzero": {"sh", "-c", goBin + " test ./pure; exit 3"},
	}
	for name, cmd := range cases {
		out := filepath.Join(t.TempDir(), "r.json")
		r := runTool(t, dir, cache, nil, append([]string{"record", "-o", out, "--"}, cmd...)...)
		if r.code != 2 {
			t.Errorf("%s: exit %d, want 2\n%s", name, r.code, r.stderr)
		}
		if !strings.Contains(r.stderr, "whyreran: no record written") {
			t.Errorf("%s: no refusal message\n%s", name, r.stderr)
		}
		if _, err := os.Stat(out); err == nil {
			t.Errorf("%s: wrote a record", name)
		}
	}
}

// TestBadRecords gives explain and diff broken records, on each side of a
// diff with the other side real, with and without -fail.
func TestBadRecords(t *testing.T) {
	dir := standard(t)
	cache, recs := t.TempDir(), t.TempDir()
	good, good2 := filepath.Join(recs, "a.json"), filepath.Join(recs, "b.json")
	record(t, dir, cache, good, nil, "test", "./...")
	setTimes(t, dir, past.Add(time.Hour))
	record(t, dir, cache, good2, nil, "test", "./...")
	data, err := os.ReadFile(good)
	if err != nil {
		t.Fatal(err)
	}
	failed := exec.Command(goBin, "test", "./nothing")
	failed.Dir = dir
	failed.Env = append(append([]string{}, baseEnv...), "GOCACHE="+cache, "GODEBUG=gocachetest=1")
	failedOut, _ := failed.CombinedOutput()
	passOut := exec.Command(goBin, "test", "./pure")
	passOut.Dir = dir
	passOut.Env = append(append([]string{}, baseEnv...), "GOCACHE="+cache, "GODEBUG=gocachetest=1")
	passed, _ := passOut.CombinedOutput()

	bad := map[string][]byte{
		"empty":           {},
		"garbage":         []byte("\x00\xffnot a record\n"),
		"cut":             data[:len(data)/2],
		"cut near end":    data[:len(data)-3],
		"failed go test":  failedOut,
		"passing go test": passed,
		"other json":      []byte(`{"format":"whyrebuilt"}`),
	}
	for name, content := range bad {
		f := filepath.Join(recs, strings.ReplaceAll(name, " ", "-")+".json")
		os.WriteFile(f, content, 0o644)
		for _, args := range [][]string{
			{"explain", f}, {"explain", "-fail", f},
			{"diff", f, good2}, {"diff", "-fail", f, good2},
			{"diff", good, f}, {"diff", "-fail", good, f},
		} {
			r := runTool(t, dir, cache, nil, args...)
			if r.code != 2 {
				t.Errorf("%s %v: exit %d, want 2\nstdout:\n%s\nstderr:\n%s", name, args[:len(args)-1], r.code, r.stdout, r.stderr)
			}
			if r.stdout != "" {
				t.Errorf("%s %v: printed a report:\n%s", name, args, r.stdout)
			}
			if !strings.Contains(r.stderr, "nothing was") {
				t.Errorf("%s %v: no refusal message: %s", name, args, r.stderr)
			}
		}
	}
	missing := filepath.Join(recs, "missing.json")
	must(t, runTool(t, dir, cache, nil, "explain", "-fail", missing), 2, "nothing was explained")
	must(t, runTool(t, dir, cache, nil, "diff", "-fail", good, missing), 2, "nothing was compared")
	must(t, runTool(t, dir, cache, nil, "diff", "-fail", good, good), 2, "both files are the same run")
	must(t, runTool(t, dir, cache, nil, "diff", "-fail", good2, good), 2, "Give the earlier run first")

	other := module(t, map[string]string{"x/x_test.go": strings.Replace(pure, "package pure", "package x", 1)})
	o := filepath.Join(recs, "other.json")
	record(t, other, cache, o, nil, "test", "./...")
	must(t, runTool(t, dir, cache, nil, "diff", "-fail", good, o), 2, "no tested package in common")
}

func TestUsageErrors(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{{}, {"nope"}, {"record"}, {"explain"}, {"diff", "a"}, {"explain", "-bogus", "x"}} {
		r := runTool(t, dir, t.TempDir(), nil, args...)
		if r.code != 2 {
			t.Errorf("%v: exit %d, want 2", args, r.code)
		}
	}
	must(t, runTool(t, dir, t.TempDir(), nil, "version"), 0, "whyreran 0.1.0")
}

// TestStandardLibrary records real packages outside this repo: the
// standard library's container/list and unicode/utf8 read no files, so a
// second run reuses both results.
func TestStandardLibrary(t *testing.T) {
	cache, recs := t.TempDir(), t.TempDir()
	dir := t.TempDir()
	a, b := filepath.Join(recs, "a.json"), filepath.Join(recs, "b.json")
	record(t, dir, cache, a, nil, "test", "container/list", "unicode/utf8")
	record(t, dir, cache, b, nil, "test", "container/list", "unicode/utf8")
	must(t, runTool(t, dir, cache, nil, "diff", "-fail", a, b), 0, "2 reused a cached result, 0 ran again")
	must(t, runTool(t, dir, cache, nil, "explain", "-fail", b), 0, "2 packages read no file or environment variable")
}

// TestGoDashC records go -C DIR test from another directory.
func TestGoDashC(t *testing.T) {
	dir := standard(t)
	cache, recs := t.TempDir(), t.TempDir()
	parent := filepath.Dir(dir)
	a, b := filepath.Join(recs, "a.json"), filepath.Join(recs, "b.json")
	record(t, parent, cache, a, nil, "-C", dir, "test", "./golden")
	setTimes(t, dir, past.Add(time.Hour))
	record(t, parent, cache, b, nil, "-C", dir, "test", "./golden")
	must(t, runTool(t, parent, cache, nil, "diff", a, b), 0, "example.com/m/golden ran again: only modification times changed", "golden/testdata/want.txt: modified")
}

type readmeExample struct {
	line int
	cmd  string
	want string
}

func readmeExamples(t *testing.T) []readmeExample {
	data, err := os.ReadFile("../README.md")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(data), "\n")
	var examples []readmeExample
	for i := 0; i < len(lines); i++ {
		if !strings.HasPrefix(lines[i], "    $ ") {
			continue
		}
		ex := readmeExample{line: i + 1, cmd: strings.TrimPrefix(lines[i], "    $ ")}
		var out []string
		j := i + 1
		for ; j < len(lines); j++ {
			l := lines[j]
			if strings.HasPrefix(l, "    $ ") || (l != "" && !strings.HasPrefix(l, "    ")) {
				break
			}
			out = append(out, strings.TrimPrefix(l, "    "))
		}
		for len(out) > 0 && out[len(out)-1] == "" {
			out = out[:len(out)-1]
		}
		ex.want = strings.Join(out, "\n")
		examples = append(examples, ex)
		i = j - 1
	}
	return examples
}

// TestReadmeExamples runs every `$ ` line in the README from the repository
// root and checks that the output shown under it is what the command prints.
func TestReadmeExamples(t *testing.T) {
	examples := readmeExamples(t)
	if len(examples) < 5 {
		t.Fatalf("only %d README examples found", len(examples))
	}
	for _, ex := range examples {
		t.Run(fmt.Sprintf("line%d", ex.line), func(t *testing.T) {
			cmd := exec.Command("sh", "-c", ex.cmd)
			cmd.Dir = ".."
			cmd.Env = baseEnv
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("README line %d: %s: %v\n%s", ex.line, ex.cmd, err, out)
			}
			got := strings.TrimRight(string(out), "\n")
			if got != ex.want {
				t.Fatalf("README line %d: %s\n--- README\n%s\n--- actual\n%s", ex.line, ex.cmd, ex.want, got)
			}
		})
	}
}

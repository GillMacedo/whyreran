// Command whyreran explains why go test ran a package's tests again
// instead of printing "(cached)".
//
// It records a go test run with GODEBUG=gocachetest=1, reads the test log
// the go command keeps in GOCACHE for each package (the environment
// variables and files the tests used), and stores the size, modification
// time and content hash of each input. Comparing two records names the
// input that changed. See README.md.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	recordFormat  = "whyreran-record"
	recordVersion = 1
	toolVersion   = "0.1.0"

	exitOK        = 0
	exitFindings  = 1
	exitUntrusted = 2

	// modTimeCutoff matches the go command: a file read by a test that was
	// modified less than this long ago makes the result uncacheable.
	modTimeCutoff = 2 * time.Second

	// maxHashSize is the largest file whose content is hashed.
	maxHashSize = 256 << 20
)

// Record is one recorded go test run.
type Record struct {
	Format    string     `json:"format"`
	Version   int        `json:"version"`
	Tool      string     `json:"tool"`
	Command   []string   `json:"command"`
	Dir       string     `json:"dir"`
	GoVersion string     `json:"goVersion"`
	GOOS      string     `json:"goos"`
	GOARCH    string     `json:"goarch"`
	Start     time.Time  `json:"start"`
	End       time.Time  `json:"end"`
	ExitCode  int        `json:"exitCode"`
	GODEBUG   string     `json:"godebugHash"`
	TestLogs  string     `json:"testLogs"`
	RunNotes  []string   `json:"runNotes,omitempty"`
	Packages  []*Package `json:"packages"`
	Complete  bool       `json:"complete"`
}

// Package is what the go command printed about one package's test run.
type Package struct {
	ImportPath string   `json:"importPath"`
	Result     string   `json:"result"`
	Dir        string   `json:"dir,omitempty"`
	Root       string   `json:"root,omitempty"`
	Lookups    []Lookup `json:"lookups,omitempty"`
	Saved      []Saved  `json:"saved,omitempty"`
	TooNew     []string `json:"tooNew,omitempty"`
	WrittenIn  []string `json:"writtenDuringRun,omitempty"`
	Notes      []string `json:"notes,omitempty"`
	LogFrom    string   `json:"logFrom,omitempty"`
	LogError   string   `json:"logError,omitempty"`
	Inputs     []*Input `json:"inputs,omitempty"`
	Outside    int      `json:"outsideInputs,omitempty"`
}

// Results a package can have.
const (
	resCached      = "cached"
	resRan         = "ran"
	resFailed      = "failed"
	resBuildFailed = "build-failed"
	resNoTests     = "no-test-files"
)

// Lookup is one cache lookup by the go command for a package.
type Lookup struct {
	TestID  string `json:"testID"`
	InputID string `json:"inputID,omitempty"`
	Outcome string `json:"outcome"`
	Detail  string `json:"detail,omitempty"`
}

// Lookup outcomes.
const (
	outNoInputs  = "no-input-list"
	outNoOutput  = "no-output"
	outHit       = "found-inputs"
	outTooNew    = "file-too-new"
	outExpired   = "expired"
	outMalformed = "malformed"
	outPending   = "pending"
)

// Saved is a result the go command stored after running a package.
type Saved struct {
	TestID  string `json:"testID"`
	InputID string `json:"inputID"`
}

// Input is one line of a package's test log, with what whyreran saw
// right after the run.
type Input struct {
	Op        string  `json:"op"`
	Name      string  `json:"name"`
	Rel       string  `json:"rel,omitempty"`
	Abs       string  `json:"abs,omitempty"`
	Set       bool    `json:"set,omitempty"`
	ValueHash string  `json:"valueHash,omitempty"`
	Stat      *Stat   `json:"stat,omitempty"`
	Entries   []Entry `json:"entries,omitempty"`
}

// Stat is the file information the go command hashes, plus a content hash.
type Stat struct {
	Exists      bool      `json:"exists"`
	Err         string    `json:"err,omitempty"`
	Size        int64     `json:"size"`
	Mode        uint32    `json:"mode"`
	ModTime     time.Time `json:"modTime"`
	IsDir       bool      `json:"isDir"`
	ContentHash string    `json:"contentHash,omitempty"`
}

// Entry is one entry of a directory a test opened.
type Entry struct {
	Name string `json:"name"`
	Stat Stat   `json:"stat"`
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

const usage = `whyreran explains why go test ran a package's tests again instead of printing "(cached)".

Usage:
  whyreran record [-o FILE] -- go test [flags] [packages]
  whyreran explain [-fail] [-max N] FILE
  whyreran diff [-fail] [-max N] A B
  whyreran version

record   runs the command with GODEBUG=gocachetest=1 and writes a record
         (default whyreran.json). The command's output passes through.
explain  shows, for one record, which packages ran and which will run
         again after a fresh clone even with GOCACHE restored.
diff     compares an earlier record A with a later record B and names
         the input that made each package in B run again.

Exit codes: 0 done, 1 with -fail when there are findings, 2 when a record,
the command or its output can't be trusted.
`

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return exitUntrusted
	}
	switch args[0] {
	case "record":
		return cmdRecord(args[1:], stdin, stdout, stderr)
	case "explain":
		return cmdExplain(args[1:], stdout, stderr)
	case "diff":
		return cmdDiff(args[1:], stdout, stderr)
	case "version":
		fmt.Fprintln(stdout, "whyreran", toolVersion)
		return exitOK
	case "-h", "-help", "--help", "help":
		fmt.Fprint(stdout, usage)
		return exitOK
	}
	fmt.Fprintf(stderr, "whyreran: unknown command %q\n\n%s", args[0], usage)
	return exitUntrusted
}

// ---------------------------------------------------------------- record

func cmdRecord(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("record", flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("o", "whyreran.json", "record file to write")
	if err := fs.Parse(args); err != nil {
		return exitUntrusted
	}
	cmdArgs := fs.Args()
	if len(cmdArgs) == 0 {
		fmt.Fprintln(stderr, "whyreran: record needs a command after --, for example: whyreran record -o a.json -- go test ./...")
		return exitUntrusted
	}
	rec, err := record(cmdArgs, stdin, stdout, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "whyreran: no record written: %v\n", err)
		return exitUntrusted
	}
	data, err := json.MarshalIndent(rec, "", " ")
	if err != nil {
		fmt.Fprintf(stderr, "whyreran: %v\n", err)
		return exitUntrusted
	}
	if err := os.WriteFile(*out, append(data, '\n'), 0o644); err != nil {
		fmt.Fprintf(stderr, "whyreran: %v\n", err)
		return exitUntrusted
	}
	cached, ran := 0, 0
	for _, p := range rec.Packages {
		switch p.Result {
		case resCached:
			cached++
		case resRan:
			ran++
		}
	}
	fmt.Fprintf(stderr, "whyreran: recorded %s: %s, %d cached, %d ran\n", *out, plural(cached+ran, "package with tests", "packages with tests"), cached, ran)
	return exitOK
}

// goBinary returns the go command the user runs, so go env and go list
// match it.
func goBinary(cmd []string) string {
	base := filepath.Base(cmd[0])
	if base == "go" || base == "go.exe" || regexp.MustCompile(`^go1\.\d+`).MatchString(base) {
		return cmd[0]
	}
	return "go"
}

// goChdir returns the directory given with go -C, if any.
func goChdir(cmd []string) string {
	if len(cmd) >= 3 && cmd[1] == "-C" {
		return cmd[2]
	}
	if len(cmd) >= 2 && strings.HasPrefix(cmd[1], "-C=") {
		return strings.TrimPrefix(cmd[1], "-C=")
	}
	return ""
}

func withGODEBUG(env []string) ([]string, string) {
	cur := ""
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if strings.HasPrefix(kv, "GODEBUG=") {
			cur = strings.TrimPrefix(kv, "GODEBUG=")
			continue
		}
		out = append(out, kv)
	}
	val := "gocachetest=1"
	if cur != "" {
		val = cur + ",gocachetest=1"
	}
	return append(out, "GODEBUG="+val), val
}

func record(cmdArgs []string, stdin io.Reader, stdout, stderr io.Writer) (*Record, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	gobin := goBinary(cmdArgs)
	workDir := cwd
	if d := goChdir(cmdArgs); d != "" {
		workDir = d
		if !filepath.IsAbs(workDir) {
			workDir = filepath.Join(cwd, workDir)
		}
	}
	baseEnv := os.Environ()
	envOut, err := goEnv(gobin, workDir, baseEnv, "GOVERSION", "GOOS", "GOARCH", "GOCACHE", "GOCACHEPROG")
	if err != nil {
		return nil, fmt.Errorf("go env failed, so the go command can't run here: %v", err)
	}
	rec := &Record{
		Format:    recordFormat,
		Version:   recordVersion,
		Tool:      "whyreran " + toolVersion,
		Command:   cmdArgs,
		Dir:       workDir,
		GoVersion: envOut[0],
		GOOS:      envOut[1],
		GOARCH:    envOut[2],
	}
	gocache, cacheprog := envOut[3], envOut[4]
	switch {
	case cacheprog != "":
		rec.TestLogs = "GOCACHEPROG is set, so test logs aren't in a GOCACHE directory whyreran can read"
	case gocache == "" || gocache == "off":
		rec.TestLogs = "GOCACHE is " + strconv.Quote(gocache)
	default:
		rec.TestLogs = "read"
	}

	env, godebug := withGODEBUG(baseEnv)
	rec.GODEBUG = shortHash("GODEBUG", godebug)

	cmd := exec.Command(cmdArgs[0], cmdArgs[1:]...)
	cmd.Env = env
	cmd.Stdin = stdin
	var outBuf, errBuf bytes.Buffer
	var mu sync.Mutex
	cmd.Stdout = io.MultiWriter(stdout, &lockedWriter{w: &outBuf, mu: &mu})
	errPipe := &filterWriter{dst: stderr, keep: &errBuf}
	cmd.Stderr = errPipe
	rec.Start = time.Now()
	runErr := cmd.Run()
	errPipe.flush()
	rec.End = time.Now()
	if runErr != nil {
		var ee *exec.ExitError
		if !errors.As(runErr, &ee) {
			return nil, fmt.Errorf("couldn't run %s: %v", cmdArgs[0], runErr)
		}
		rec.ExitCode = ee.ExitCode()
	}

	if err := parseRun(rec, outBuf.String(), errBuf.String()); err != nil {
		return nil, err
	}
	if err := checkRun(rec); err != nil {
		return nil, err
	}
	if err := locatePackages(rec, gobin, workDir, baseEnv); err != nil {
		return nil, err
	}
	for _, p := range rec.Packages {
		if p.Result != resCached && p.Result != resRan {
			continue
		}
		for _, f := range p.TooNew {
			if info, err := os.Stat(f); err == nil && !info.ModTime().Before(rec.Start) {
				p.WrittenIn = append(p.WrittenIn, f)
			}
		}
		readInputs(rec, p, gocache, env)
	}
	rec.Complete = true
	return rec, nil
}

type lockedWriter struct {
	w  io.Writer
	mu *sync.Mutex
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// filterWriter keeps all stderr, and passes through every line except the
// go command's testcache debug lines.
type filterWriter struct {
	dst     io.Writer
	keep    *bytes.Buffer
	partial []byte
}

func (f *filterWriter) Write(p []byte) (int, error) {
	f.keep.Write(p)
	f.partial = append(f.partial, p...)
	for {
		i := bytes.IndexByte(f.partial, '\n')
		if i < 0 {
			break
		}
		line := f.partial[:i+1]
		if !bytes.HasPrefix(line, []byte("testcache: ")) {
			f.dst.Write(line)
		}
		f.partial = f.partial[i+1:]
	}
	return len(p), nil
}

func (f *filterWriter) flush() {
	if len(f.partial) > 0 && !bytes.HasPrefix(f.partial, []byte("testcache: ")) {
		f.dst.Write(f.partial)
	}
	f.partial = nil
}

func goEnv(gobin, dir string, env []string, names ...string) ([]string, error) {
	cmd := exec.Command(gobin, append([]string{"env"}, names...)...)
	cmd.Dir = dir
	cmd.Env = env
	var errb bytes.Buffer
	cmd.Stderr = &errb
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%v: %s", err, strings.TrimSpace(errb.String()))
	}
	lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	for len(lines) < len(names) {
		lines = append(lines, "")
	}
	return lines[:len(names)], nil
}

var (
	reLookup    = regexp.MustCompile(`^testcache: (\S+): test ID ([0-9a-f]+) => ([0-9a-f]+)$`)
	reInputs    = regexp.MustCompile(`^testcache: (\S+): test ID ([0-9a-f]+) => input ID ([0-9a-f]+) => ([0-9a-f]+)$`)
	reSave      = regexp.MustCompile(`^testcache: (\S+): save test ID ([0-9a-f]+) => input ID ([0-9a-f]+) => ([0-9a-f]+)$`)
	rePkgMsg    = regexp.MustCompile(`^testcache: (\S+): (.*)$`)
	reOutside   = regexp.MustCompile(`^testcache: caching disabled for package outside of module root, GOPATH, or GOROOT: (\S+)$`)
	reOK        = regexp.MustCompile(`^ok\s+(\S+)\s+(.*)$`)
	reFail      = regexp.MustCompile(`^FAIL\s+(\S+)\s+(.*)$`)
	reNoTests   = regexp.MustCompile(`^\?\s+(\S+)\s+\[no test files\]`)
	reCoverOnly = regexp.MustCompile(`^\s+(\S+)\s+coverage: `)
)

type testEvent struct {
	Action string
	Test   string
	Output string
}

// resultLines returns go test's per-package result lines from its stdout,
// plain or -json.
func resultLines(stdout string) []string {
	var lines []string
	for _, line := range strings.Split(stdout, "\n") {
		if strings.HasPrefix(line, "{") {
			var ev testEvent
			if err := json.Unmarshal([]byte(line), &ev); err == nil && ev.Action != "" {
				if ev.Test == "" && ev.Output != "" {
					lines = append(lines, strings.TrimRight(ev.Output, "\n"))
				}
				continue
			}
		}
		lines = append(lines, line)
	}
	return lines
}

func parseRun(rec *Record, stdout, stderr string) error {
	pkgs := map[string]*Package{}
	get := func(path string) *Package {
		p := pkgs[path]
		if p == nil {
			p = &Package{ImportPath: path}
			pkgs[path] = p
		}
		return p
	}
	setResult := func(path, res string) {
		p := get(path)
		// A package can print more than one result only if the command ran
		// go test more than once. Keep the worst.
		if p.Result == "" || rank(res) > rank(p.Result) {
			p.Result = res
		}
	}
	for _, line := range resultLines(stdout + "\n" + stderr) {
		line = strings.TrimRight(line, "\r")
		switch {
		case reNoTests.MatchString(line):
			setResult(reNoTests.FindStringSubmatch(line)[1], resNoTests)
		case reOK.MatchString(line):
			m := reOK.FindStringSubmatch(line)
			if strings.HasPrefix(m[2], "(cached)") {
				setResult(m[1], resCached)
			} else {
				setResult(m[1], resRan)
			}
		case reFail.MatchString(line):
			m := reFail.FindStringSubmatch(line)
			if strings.HasPrefix(m[2], "[build failed]") || strings.HasPrefix(m[2], "[setup failed]") {
				setResult(m[1], resBuildFailed)
			} else {
				setResult(m[1], resFailed)
			}
		case strings.HasPrefix(line, "FAIL\t") && strings.HasSuffix(line, "[build failed]"):
			setResult(strings.Fields(line)[1], resBuildFailed)
		case reCoverOnly.MatchString(line):
			setResult(reCoverOnly.FindStringSubmatch(line)[1], resNoTests)
		}
	}

	seenNote := map[string]bool{}
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimRight(line, "\r")
		if !strings.HasPrefix(line, "testcache: ") {
			continue
		}
		switch {
		case line == "testcache: caching disabled in local directory mode":
			if !seenNote[line] {
				rec.RunNotes = append(rec.RunNotes, "go test ran without package arguments (local directory mode), which never caches")
				seenNote[line] = true
			}
		case strings.HasPrefix(line, "testcache: caching disabled for test argument: "):
			arg := strings.TrimPrefix(line, "testcache: caching disabled for test argument: ")
			note := "caching is off for the whole run because of the test flag " + arg
			if !seenNote[note] {
				rec.RunNotes = append(rec.RunNotes, note)
				seenNote[note] = true
			}
		case reOutside.MatchString(line):
			p := get(reOutside.FindStringSubmatch(line)[1])
			p.Notes = append(p.Notes, "caching is off: the package is outside any module, GOPATH or GOROOT")
		case reSave.MatchString(line):
			m := reSave.FindStringSubmatch(line)
			p := get(m[1])
			p.Saved = append(p.Saved, Saved{TestID: m[2], InputID: m[3]})
		case reInputs.MatchString(line):
			m := reInputs.FindStringSubmatch(line)
			p := get(m[1])
			l := lastLookup(p, m[2])
			l.InputID = m[3]
			l.Outcome = outHit
		case reLookup.MatchString(line):
			m := reLookup.FindStringSubmatch(line)
			p := get(m[1])
			p.Lookups = append(p.Lookups, Lookup{TestID: m[3], Outcome: outPending})
		case rePkgMsg.MatchString(line):
			m := rePkgMsg.FindStringSubmatch(line)
			p := get(m[1])
			msg := m[2]
			var l *Lookup
			if len(p.Lookups) > 0 {
				l = &p.Lookups[len(p.Lookups)-1]
			}
			switch {
			case strings.HasPrefix(msg, "input list not found"):
				setOutcome(l, outNoInputs, "")
			case strings.HasPrefix(msg, "input list malformed"):
				setOutcome(l, outMalformed, msg)
			case strings.HasPrefix(msg, "input file ") && strings.HasSuffix(msg, ": file used as input is too new"):
				file := strings.TrimSuffix(strings.TrimPrefix(msg, "input file "), ": file used as input is too new")
				if !contains(p.TooNew, file) {
					p.TooNew = append(p.TooNew, file)
				}
				if l != nil && l.Outcome == outPending {
					setOutcome(l, outTooNew, file)
				}
			case strings.HasPrefix(msg, "test output not found"):
				setOutcome(l, outNoOutput, "")
			case strings.HasPrefix(msg, "test output expired"):
				setOutcome(l, outExpired, "")
			case strings.HasPrefix(msg, "test output malformed"):
				setOutcome(l, outMalformed, msg)
			default:
				p.Notes = append(p.Notes, msg)
			}
		default:
			rec.RunNotes = append(rec.RunNotes, strings.TrimPrefix(line, "testcache: "))
		}
	}

	var list []*Package
	for _, p := range pkgs {
		list = append(list, p)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ImportPath < list[j].ImportPath })
	rec.Packages = list
	return nil
}

func rank(res string) int {
	switch res {
	case resNoTests:
		return 0
	case resCached:
		return 1
	case resRan:
		return 2
	case resFailed:
		return 3
	case resBuildFailed:
		return 4
	}
	return -1
}

func lastLookup(p *Package, testID string) *Lookup {
	for i := len(p.Lookups) - 1; i >= 0; i-- {
		if p.Lookups[i].TestID == testID {
			return &p.Lookups[i]
		}
	}
	p.Lookups = append(p.Lookups, Lookup{TestID: testID, Outcome: outPending})
	return &p.Lookups[len(p.Lookups)-1]
}

func setOutcome(l *Lookup, outcome, detail string) {
	if l == nil {
		return
	}
	l.Outcome = outcome
	if detail != "" {
		l.Detail = detail
	}
}

// checkRun refuses runs whose results can't be explained.
func checkRun(rec *Record) error {
	var failed, buildFailed, noResult []string
	tested, debugLines := 0, 0
	for _, p := range rec.Packages {
		debugLines += len(p.Lookups) + len(p.Saved)
		switch p.Result {
		case resFailed:
			failed = append(failed, p.ImportPath)
		case resBuildFailed:
			buildFailed = append(buildFailed, p.ImportPath)
		case resCached, resRan:
			tested++
		case "":
			noResult = append(noResult, p.ImportPath)
		}
	}
	switch {
	case len(buildFailed) > 0:
		return fmt.Errorf("%s failed to build, so %s never ran and nothing can be said about caching them", list(buildFailed), pronoun(len(buildFailed)))
	case len(failed) > 0:
		return fmt.Errorf("tests failed in %s. The go command never caches a failing result, so the run can't show what would be cached. Fix or leave out the failing packages", list(failed))
	case rec.ExitCode != 0:
		return fmt.Errorf("the command exited with code %d without a failing package in its output, so its output can't be trusted", rec.ExitCode)
	case len(noResult) > 0:
		return fmt.Errorf("the go command looked up %s in the test cache but the output has no result line for %s. The output may be cut off", list(noResult), pronoun(len(noResult)))
	case tested == 0:
		return errors.New("the output has no go test result for any package with tests. Run go test with package arguments, such as go test ./...")
	case debugLines == 0 && len(rec.RunNotes) == 0:
		return errors.New("the output has package results but no testcache lines, so the go command didn't see GODEBUG=gocachetest=1. Run go test directly, not through a tool that clears the environment")
	}
	for _, p := range rec.Packages {
		if p.Result == resCached && len(p.Lookups) == 0 && len(rec.RunNotes) == 0 {
			return fmt.Errorf("%s printed (cached) but the go command logged no cache lookup for it, so the output doesn't come from one go test run with GODEBUG=gocachetest=1", p.ImportPath)
		}
	}
	return nil
}

func pronoun(n int) string {
	if n == 1 {
		return "its tests"
	}
	return "their tests"
}

func locatePackages(rec *Record, gobin, dir string, env []string) error {
	var paths []string
	for _, p := range rec.Packages {
		if p.Result == resCached || p.Result == resRan {
			paths = append(paths, p.ImportPath)
		}
	}
	args := append([]string{"list", "-e", "-f", "{{.ImportPath}}\t{{.Dir}}\t{{.Root}}"}, paths...)
	cmd := exec.Command(gobin, args...)
	cmd.Dir = dir
	cmd.Env = env
	var errb bytes.Buffer
	cmd.Stderr = &errb
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("go list couldn't find the tested packages, so their files can't be located: %v: %s", err, strings.TrimSpace(errb.String()))
	}
	found := map[string][2]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Split(line, "\t")
		if len(f) == 3 {
			found[f[0]] = [2]string{f[1], f[2]}
		}
	}
	for _, p := range rec.Packages {
		if p.Result != resCached && p.Result != resRan {
			continue
		}
		d, ok := found[p.ImportPath]
		if !ok || d[0] == "" {
			p.LogError = "go list didn't return the package's directory"
			continue
		}
		p.Dir, p.Root = d[0], d[1]
	}
	return nil
}

// logTestID picks the test ID whose stored test log describes the run:
// the last one saved, or the one whose lookup found inputs.
func logTestID(p *Package) string {
	if len(p.Saved) > 0 {
		return p.Saved[0].TestID
	}
	for _, l := range p.Lookups {
		if l.Outcome == outHit || l.Outcome == outNoOutput || l.Outcome == outTooNew {
			return l.TestID
		}
	}
	return ""
}

func readInputs(rec *Record, p *Package, gocache string, env []string) {
	if p.LogError != "" {
		return
	}
	if rec.TestLogs != "read" {
		p.LogError = rec.TestLogs
		return
	}
	id := logTestID(p)
	if id == "" {
		if len(rec.RunNotes) > 0 {
			p.LogError = "no test log: caching was off for this run"
		} else {
			p.LogError = "no test log: the go command didn't store a result for this package"
		}
		return
	}
	data, err := readCacheEntry(gocache, id)
	if err != nil {
		p.LogError = "reading the test log from GOCACHE: " + err.Error()
		return
	}
	inputs, outside, err := parseTestLog(data, p.Dir, p.Root, env, rec.Start)
	if err != nil {
		p.LogError = err.Error()
		return
	}
	p.LogFrom = id
	p.Inputs = inputs
	p.Outside = outside
}

var testlogMagic = []byte("# test log\n")

// readCacheEntry reads the output stored under an action ID in a GOCACHE
// directory, in the go command's v1 entry format.
func readCacheEntry(gocache, id string) ([]byte, error) {
	if len(id) != 64 {
		return nil, fmt.Errorf("unexpected test ID %q", id)
	}
	entry, err := os.ReadFile(filepath.Join(gocache, id[:2], id+"-a"))
	if err != nil {
		return nil, err
	}
	f := strings.Fields(string(entry))
	if len(f) != 5 || f[0] != "v1" || f[1] != id || len(f[2]) != 64 || !strings.HasSuffix(string(entry), "\n") {
		return nil, errors.New("cache entry has an unknown format")
	}
	size, err := strconv.ParseInt(f[3], 10, 64)
	if err != nil {
		return nil, errors.New("cache entry has an unknown format")
	}
	data, err := os.ReadFile(filepath.Join(gocache, f[2][:2], f[2]+"-d"))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != size {
		return nil, fmt.Errorf("cache output has %d bytes, entry says %d", len(data), size)
	}
	if !bytes.HasPrefix(data, testlogMagic) || !bytes.HasSuffix(data, []byte("\n")) {
		return nil, errors.New("cache output isn't a test log")
	}
	return data, nil
}

// parseTestLog resolves a test log the way the go command does, and records
// each input. Files outside the module root aren't checked by the go
// command, so they are only counted.
func parseTestLog(data []byte, dir, root string, env []string, start time.Time) ([]*Input, int, error) {
	envMap := map[string]string{}
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			envMap[k] = v
		}
	}
	pwd := dir
	seen := map[string]bool{}
	var inputs []*Input
	outside := 0
	for _, line := range strings.Split(string(bytes.TrimPrefix(data, testlogMagic)), "\n") {
		if line == "" {
			continue
		}
		op, name, ok := strings.Cut(line, " ")
		if !ok {
			return nil, 0, fmt.Errorf("test log line %q is malformed", line)
		}
		in := &Input{Op: op, Name: name}
		switch op {
		case "getenv":
			if seen["env\x00"+name] {
				continue
			}
			seen["env\x00"+name] = true
			v, set := envMap[name]
			in.Set = set
			if set {
				in.ValueHash = shortHash(name, v)
			}
		case "chdir", "stat", "open":
			abs := name
			if op == "chdir" {
				pwd = name
			} else if !filepath.IsAbs(abs) {
				abs = filepath.Join(pwd, abs)
			}
			abs = filepath.Clean(abs)
			key := op + "\x00" + abs
			if seen[key] {
				continue
			}
			seen[key] = true
			rel, inside := inDir(abs, root)
			if op != "chdir" && !inside {
				outside++
				continue
			}
			in.Abs = abs
			if inside {
				in.Rel = rel
			}
			st := statFile(abs, op == "stat")
			in.Stat = &st
			if op == "open" && st.Exists && st.IsDir {
				in.Entries = readEntries(abs)
			}
		default:
			return nil, 0, fmt.Errorf("test log line %q has an unknown operation", line)
		}
		inputs = append(inputs, in)
	}
	return inputs, outside, nil
}

func inDir(path, root string) (string, bool) {
	if root == "" {
		return "", false
	}
	if rel, err := filepath.Rel(root, path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(rel), true
	}
	r2, err1 := filepath.EvalSymlinks(root)
	p2, err2 := filepath.EvalSymlinks(path)
	if err1 == nil && err2 == nil {
		if rel, err := filepath.Rel(r2, p2); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return filepath.ToSlash(rel), true
		}
	}
	return "", false
}

func statFile(path string, lstat bool) Stat {
	info, err := os.Stat(path)
	if err != nil {
		if lstat {
			if li, lerr := os.Lstat(path); lerr == nil {
				return Stat{Exists: true, Size: li.Size(), Mode: uint32(li.Mode()), ModTime: li.ModTime().UTC()}
			}
		}
		return Stat{Err: errText(err)}
	}
	st := Stat{Exists: true, Size: info.Size(), Mode: uint32(info.Mode()), ModTime: info.ModTime().UTC(), IsDir: info.IsDir()}
	if info.Mode().IsRegular() && info.Size() <= maxHashSize {
		st.ContentHash = hashFile(path)
	}
	return st
}

func errText(err error) string {
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "does not exist"
	case errors.Is(err, os.ErrPermission):
		return "permission denied"
	}
	return "unreadable"
}

func readEntries(dir string) []Entry {
	des, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []Entry
	for _, de := range des {
		out = append(out, Entry{Name: de.Name(), Stat: statFile(filepath.Join(dir, de.Name()), false)})
	}
	return out
}

func hashFile(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))[:32]
}

// shortHash hashes an environment value so two records can be compared
// without storing the value.
func shortHash(name, value string) string {
	h := sha256.Sum256([]byte("whyreran env\x00" + name + "\x00" + value))
	return hex.EncodeToString(h[:8])
}

// ---------------------------------------------------------------- load

func loadRecord(path string) (*Record, error) {
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(os.Stdin)
	} else {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %v", path, errText(err))
	}
	return parseRecord(path, data)
}

func parseRecord(path string, data []byte) (*Record, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, fmt.Errorf("%s is empty", path)
	}
	if data[0] == 0x1f && len(data) > 1 && data[1] == 0x8b {
		return nil, fmt.Errorf("%s is gzip data. whyreran records are plain JSON (is this a whyrebuilt record?)", path)
	}
	if !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) && regexp.MustCompile(`(?m)^(ok  \t|FAIL\t|\?   \t|testcache: |# )`).Match(data) {
		return nil, fmt.Errorf("%s is go test output. Make a record with: whyreran record -o FILE -- go test ./...", path)
	}
	var rec Record
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&rec); err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, fmt.Errorf("%s is cut off: the JSON ends early", path)
		}
		return nil, fmt.Errorf("%s isn't a whyreran record: %v", path, err)
	}
	if dec.More() {
		return nil, fmt.Errorf("%s has data after the record", path)
	}
	if rec.Format != recordFormat {
		return nil, fmt.Errorf("%s isn't a whyreran record (no %q format field)", path, recordFormat)
	}
	if rec.Version != recordVersion {
		return nil, fmt.Errorf("%s is record version %d; this whyreran reads version %d", path, rec.Version, recordVersion)
	}
	if !rec.Complete {
		return nil, fmt.Errorf("%s is incomplete: whyreran didn't finish writing it", path)
	}
	if err := checkRun(&rec); err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	for _, p := range rec.Packages {
		if rank(p.Result) < 0 {
			return nil, fmt.Errorf("%s: package %s has an unknown result %q", path, p.ImportPath, p.Result)
		}
	}
	return &rec, nil
}

// ---------------------------------------------------------------- explain

type finding struct {
	pkg     string
	title   string
	lines   []string
	unknown bool
}

func cmdExplain(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("explain", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fail := fs.Bool("fail", false, "exit 1 when a package's result isn't stored or won't survive a fresh clone")
	max := fs.Int("max", 5, "most inputs to list per package (0 for all)")
	if err := fs.Parse(args); err != nil {
		return exitUntrusted
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "whyreran: explain needs one record file")
		return exitUntrusted
	}
	rec, err := loadRecord(fs.Arg(0))
	if err != nil {
		fmt.Fprintf(stderr, "whyreran: nothing was explained: %v\n", err)
		return exitUntrusted
	}
	findings, unknown := explain(rec, fs.Arg(0), *max, stdout)
	if unknown > 0 {
		return exitUntrusted
	}
	if *fail && findings > 0 {
		return exitFindings
	}
	return exitOK
}

func tested(rec *Record) []*Package {
	var out []*Package
	for _, p := range rec.Packages {
		if p.Result == resCached || p.Result == resRan {
			out = append(out, p)
		}
	}
	return out
}

func header(rec *Record, name string) string {
	return fmt.Sprintf("%s: %s, %s %s/%s, %s", name, strings.Join(rec.Command, " "), rec.GoVersion, rec.GOOS, rec.GOARCH, rec.Start.UTC().Format("2006-01-02 15:04:05 UTC"))
}

// ranReason explains, from one record, why a package ran.
func ranReason(rec *Record, p *Package) (string, bool) {
	if p.Result == resCached {
		return "", false
	}
	if len(rec.RunNotes) > 0 && len(p.Lookups) == 0 {
		return strings.Join(rec.RunNotes, "; "), false
	}
	for _, n := range p.Notes {
		if strings.HasPrefix(n, "caching is off") {
			return n, false
		}
	}
	var sawNoOutput, sawNoInputs, sawExpired bool
	for _, l := range p.Lookups {
		switch l.Outcome {
		case outTooNew:
			return fmt.Sprintf("%s was modified less than 2 seconds before go test checked it, and the go command doesn't cache results that read files that new", relPath(rec, l.Detail)), false
		case outNoOutput:
			sawNoOutput = true
		case outNoInputs:
			sawNoInputs = true
		case outExpired:
			sawExpired = true
		}
	}
	switch {
	case sawExpired:
		return "go clean -testcache removed the stored result", false
	case sawNoOutput:
		return "the tests read files or environment variables that changed since the stored result. Compare with the earlier run's record to see which: whyreran diff A B", false
	case sawNoInputs:
		return "GOCACHE had no stored result for this test binary and flags: the code, a dependency or a build setting changed, or the cache is new, wasn't restored, or was trimmed", false
	}
	return "the go command's log doesn't say why", true
}

func explain(rec *Record, name string, max int, w io.Writer) (findings, unknown int) {
	pkgs := tested(rec)
	cached := 0
	for _, p := range pkgs {
		if p.Result == resCached {
			cached++
		}
	}
	fmt.Fprintf(w, "whyreran: %s\n", header(rec, name))
	fmt.Fprintf(w, "%s: %d reused a cached result, %d ran\n", plural(len(pkgs), "package with tests", "packages with tests"), cached, len(pkgs)-cached)
	for _, n := range rec.RunNotes {
		fmt.Fprintf(w, "Note: %s\n", n)
	}

	var reasons []string
	byReason := map[string][]string{}
	for _, p := range pkgs {
		reason, unk := ranReason(rec, p)
		if reason == "" {
			continue
		}
		if unk {
			unknown++
		}
		if byReason[reason] == nil {
			reasons = append(reasons, reason)
		}
		byReason[reason] = append(byReason[reason], p.ImportPath)
	}
	if len(reasons) > 0 {
		fmt.Fprintln(w, "\nWhy packages ran:")
		for _, r := range reasons {
			fmt.Fprintf(w, "  %s:\n", r)
			for _, p := range byReason[r] {
				fmt.Fprintf(w, "    %s\n", p)
			}
		}
	}

	var fs []finding
	var quiet, envOnly []string
	for _, p := range pkgs {
		f := forecast(rec, p, max)
		if f == nil {
			quiet = append(quiet, p.ImportPath)
			if names := envNames(p); len(names) > 0 {
				envOnly = append(envOnly, fmt.Sprintf("%s reads %s", p.ImportPath, limitList(names, max)))
			}
			continue
		}
		if f.unknown {
			unknown++
		}
		fs = append(fs, *f)
	}
	if len(fs) > 0 {
		what := "will run again or store no result"
		if unknown > 0 {
			what += ", or can't be checked"
		}
		fmt.Fprintf(w, "\nAfter a fresh clone at the same path, with GOCACHE restored, %s %s:\n", plural(len(fs), "package", "packages"), what)
		for _, f := range fs {
			fmt.Fprintf(w, "\n%s %s\n", f.pkg, f.title)
			for _, l := range f.lines {
				fmt.Fprintf(w, "  %s\n", l)
			}
		}
		findings = len(fs)
	}
	if len(quiet) > 0 {
		fmt.Fprintf(w, "\n%s read no file or environment variable that a fresh clone changes. Their results can be reused if the test binary and flags stay the same: %s\n", plural(len(quiet), "package", "packages"), strings.Join(quiet, ", "))
	}
	if len(envOnly) > 0 {
		fmt.Fprintln(w, "Environment variables they read, which must have the same values in CI for a result to be reused:")
		for _, l := range envOnly {
			fmt.Fprintf(w, "  %s\n", l)
		}
	}
	if unknown > 0 {
		fmt.Fprintf(w, "\n%s couldn't be checked, so this report is incomplete.\n", plural(unknown, "package", "packages"))
	}
	return findings, unknown
}

func envNames(p *Package) []string {
	var names []string
	for _, in := range p.Inputs {
		if in.Op == "getenv" {
			names = append(names, in.Name)
		}
	}
	sort.Strings(names)
	return names
}

// ciPerRun lists environment variables that common CI systems set to a new
// value on every run.
var ciPerRun = map[string]bool{
	"GITHUB_RUN_ID": true, "GITHUB_RUN_NUMBER": true, "GITHUB_RUN_ATTEMPT": true, "GITHUB_SHA": true,
	"CI_PIPELINE_ID": true, "CI_PIPELINE_IID": true, "CI_JOB_ID": true, "CI_COMMIT_SHA": true,
	"BUILD_ID": true, "BUILD_NUMBER": true, "BUILDKITE_BUILD_ID": true, "BUILDKITE_BUILD_NUMBER": true,
	"BUILDKITE_COMMIT": true, "CIRCLE_BUILD_NUM": true, "CIRCLE_SHA1": true, "CIRCLE_WORKFLOW_ID": true,
}

// forecast says what makes a package's result unusable after a fresh clone.
func forecast(rec *Record, p *Package, max int) *finding {
	f := &finding{pkg: p.ImportPath}
	if len(p.Saved) == 0 && p.Result == resRan && len(p.TooNew) > 0 {
		f.title = "stores no result: a file it reads is too new"
		f.lines = append(f.lines, tooNewText(rec, p))
		return f
	}
	if p.LogError != "" {
		if len(rec.RunNotes) > 0 && len(p.Lookups) == 0 {
			f.title = "stores no result: caching was off for this run"
			f.lines = append(f.lines, "Record a run without the flag to see what its tests read.")
			return f
		}
		f.title = "can't be checked"
		f.lines = append(f.lines, p.LogError)
		f.unknown = true
		return f
	}
	if len(p.Saved) == 0 && p.Result == resRan {
		f.title = "ran but the go command stored no result"
		f.lines = append(f.lines, "The go command's log doesn't say why.")
		f.unknown = true
		return f
	}
	var files, dirs, chdirs, recent []string
	var perRun, envs []string
	for _, in := range p.Inputs {
		switch in.Op {
		case "getenv":
			if ciPerRun[in.Name] {
				perRun = append(perRun, in.Name)
			} else {
				envs = append(envs, in.Name)
			}
		case "chdir":
			chdirs = append(chdirs, display(rec, in))
		case "open", "stat":
			d := display(rec, in)
			if in.Stat != nil && in.Stat.IsDir {
				dirs = append(dirs, d+"/")
			} else {
				files = append(files, d)
			}
			if in.Stat != nil && in.Stat.Exists && !in.Stat.ModTime.Before(rec.Start.Add(-modTimeCutoff)) {
				recent = append(recent, d)
			}
		}
	}
	mtime := append(append(append([]string{}, files...), dirs...), chdirs...)
	sort.Strings(envs)
	sort.Strings(perRun)
	if len(mtime) == 0 && len(perRun) == 0 {
		return nil
	}
	var why []string
	if len(mtime) > 0 {
		why = append(why, "it checks files by modification time")
		f.lines = append(f.lines, fmt.Sprintf("Checked by size and modification time only (%s): %s", countParts(len(files), len(dirs), len(chdirs)), limitList(mtime, max)))
		f.lines = append(f.lines, "A fresh clone gives every file a new modification time, so this result isn't reused unless the times are restored.")
		if len(dirs) > 0 {
			f.lines = append(f.lines, "For a directory, the go command also checks the time and size of every entry in it.")
		}
	}
	if len(recent) > 0 {
		f.lines = append(f.lines, fmt.Sprintf("Modified during or right before this run: %s", limitList(recent, max)))
	}
	if len(perRun) > 0 {
		why = append(why, "it reads environment variables CI sets per run")
		f.lines = append(f.lines, fmt.Sprintf("Reads %s, which CI systems set to a new value on every run.", strings.Join(perRun, ", ")))
	}
	if len(envs) > 0 {
		f.lines = append(f.lines, fmt.Sprintf("Also reads %s; a different value in CI also makes it run.", limitList(envs, max)))
	}
	f.title = "runs again: " + strings.Join(why, ", and ")
	return f
}

// tooNewText says which files kept a package's result from being stored.
func tooNewText(rec *Record, p *Package) string {
	var rel []string
	for _, f := range p.TooNew {
		rel = append(rel, relPath(rec, f))
	}
	text := fmt.Sprintf("%s was modified less than 2 seconds before the go command checked it, so the result wasn't stored.", strings.Join(rel, ", "))
	if len(p.WrittenIn) > 0 {
		text += " The file was written during the run, probably by the test itself. Write it under t.TempDir() instead."
	} else {
		text += " A step that writes it right before go test does this."
	}
	return text
}

func relPath(rec *Record, path string) string {
	if rel, ok := inDirNoLink(path, rec.Dir); ok {
		return rel
	}
	return path
}

func countParts(files, dirs, chdirs int) string {
	var parts []string
	if files > 0 {
		parts = append(parts, plural(files, "file", "files"))
	}
	if dirs > 0 {
		parts = append(parts, plural(dirs, "directory", "directories"))
	}
	if chdirs > 0 {
		parts = append(parts, plural(chdirs, "working directory change", "working directory changes"))
	}
	return strings.Join(parts, ", ")
}

func display(rec *Record, in *Input) string {
	if in.Abs != "" {
		if rel, ok := inDirNoLink(in.Abs, rec.Dir); ok {
			if rel == "." {
				return "."
			}
			return rel
		}
		return in.Abs
	}
	return in.Name
}

func inDirNoLink(path, root string) (string, bool) {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

func limitList(items []string, max int) string {
	if max <= 0 || len(items) <= max {
		return strings.Join(items, ", ")
	}
	return fmt.Sprintf("%s, and %d more", strings.Join(items[:max], ", "), len(items)-max)
}

// ---------------------------------------------------------------- diff

func cmdDiff(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fail := fs.Bool("fail", false, "exit 1 when any package in B ran instead of reusing a cached result")
	max := fs.Int("max", 5, "most inputs to list per package (0 for all)")
	if err := fs.Parse(args); err != nil {
		return exitUntrusted
	}
	if fs.NArg() != 2 {
		fmt.Fprintln(stderr, "whyreran: diff needs two record files: the earlier run A and the later run B")
		return exitUntrusted
	}
	a, err := loadRecord(fs.Arg(0))
	if err != nil {
		fmt.Fprintf(stderr, "whyreran: nothing was compared: %v\n", err)
		return exitUntrusted
	}
	b, err := loadRecord(fs.Arg(1))
	if err != nil {
		fmt.Fprintf(stderr, "whyreran: nothing was compared: %v\n", err)
		return exitUntrusted
	}
	if a.Start.Equal(b.Start) && a.End.Equal(b.End) {
		fmt.Fprintln(stderr, "whyreran: nothing was compared: both files are the same run")
		return exitUntrusted
	}
	if b.Start.Before(a.Start) {
		fmt.Fprintf(stderr, "whyreran: nothing was compared: %s started before %s. Give the earlier run first\n", fs.Arg(1), fs.Arg(0))
		return exitUntrusted
	}
	common := 0
	ap := map[string]*Package{}
	for _, p := range tested(a) {
		ap[p.ImportPath] = p
	}
	for _, p := range tested(b) {
		if ap[p.ImportPath] != nil {
			common++
		}
	}
	if common == 0 {
		fmt.Fprintln(stderr, "whyreran: nothing was compared: the two records have no tested package in common")
		return exitUntrusted
	}
	ran, unknown := diff(a, b, fs.Arg(0), fs.Arg(1), ap, *max, stdout)
	if unknown > 0 {
		return exitUntrusted
	}
	if *fail && ran > 0 {
		return exitFindings
	}
	return exitOK
}

func diff(a, b *Record, an, bn string, ap map[string]*Package, max int, w io.Writer) (ran, unknown int) {
	fmt.Fprintf(w, "whyreran: A is %s\n", header(a, an))
	fmt.Fprintf(w, "          B is %s\n", header(b, bn))
	pkgs := tested(b)
	var cached []string
	var out []finding
	for _, p := range pkgs {
		if p.Result == resCached {
			cached = append(cached, p.ImportPath)
			continue
		}
		f := diffPackage(a, b, ap[p.ImportPath], p, max)
		if f.unknown {
			unknown++
		}
		out = append(out, f)
	}
	ran = len(out)
	fmt.Fprintf(w, "%s in B: %d reused a cached result, %d ran again\n", plural(len(pkgs), "package with tests", "packages with tests"), len(cached), ran)

	var runLevel []string
	if a.GoVersion != b.GoVersion {
		runLevel = append(runLevel, fmt.Sprintf("Go version changed: %s, then %s. Nothing is shared across Go versions.", a.GoVersion, b.GoVersion))
	}
	if a.GOOS != b.GOOS || a.GOARCH != b.GOARCH {
		runLevel = append(runLevel, fmt.Sprintf("Platform changed: %s/%s, then %s/%s.", a.GOOS, a.GOARCH, b.GOOS, b.GOARCH))
	}
	if a.GODEBUG != b.GODEBUG && godebugIsInput(b) {
		runLevel = append(runLevel, "GODEBUG differs. Since Go 1.23 the go command includes it in every test result's inputs.")
	}
	for _, n := range b.RunNotes {
		runLevel = append(runLevel, "In B, "+n+".")
	}
	for _, l := range runLevel {
		fmt.Fprintf(w, "Note: %s\n", l)
	}
	for _, f := range out {
		fmt.Fprintf(w, "\n%s %s\n", f.pkg, f.title)
		for _, l := range f.lines {
			fmt.Fprintf(w, "  %s\n", l)
		}
	}
	if len(cached) > 0 {
		fmt.Fprintf(w, "\nReused a cached result in B: %s\n", strings.Join(cached, ", "))
	}
	inB := map[string]bool{}
	for _, p := range pkgs {
		inB[p.ImportPath] = true
	}
	var missing []string
	for _, p := range tested(a) {
		if !inB[p.ImportPath] {
			missing = append(missing, p.ImportPath)
		}
	}
	if len(missing) > 0 {
		fmt.Fprintf(w, "\nTested in A but not in B, so not compared: %s\n", limitList(missing, max))
	}
	if unknown > 0 {
		fmt.Fprintf(w, "\n%s couldn't be explained, so this report is incomplete.\n", plural(unknown, "package", "packages"))
	}
	return ran, unknown
}

func storedIDs(p *Package) map[string]string {
	ids := map[string]string{}
	for _, s := range p.Saved {
		ids[s.TestID] = s.InputID
	}
	if p.Result == resCached {
		for _, l := range p.Lookups {
			if l.Outcome == outHit {
				ids[l.TestID] = l.InputID
			}
		}
	}
	return ids
}

func diffPackage(a, b *Record, pa, pb *Package, max int) finding {
	f := finding{pkg: pb.ImportPath}
	if len(b.RunNotes) > 0 && len(pb.Lookups) == 0 {
		f.title = "ran again: caching was off in B"
		f.lines = append(f.lines, b.RunNotes...)
		return f
	}
	for _, n := range pb.Notes {
		if strings.HasPrefix(n, "caching is off") {
			f.title = "ran again: " + n
			return f
		}
	}
	if pa == nil {
		f.title = "ran again: A didn't test this package"
		return f
	}
	for _, l := range pb.Lookups {
		if l.Outcome == outTooNew {
			f.title = "ran again: a file it reads was too new"
			f.lines = append(f.lines, fmt.Sprintf("%s was modified less than 2 seconds before the go command checked it, and the go command doesn't use or store results that read files that new.", relPath(b, l.Detail)))
			return f
		}
		if l.Outcome == outExpired {
			f.title = "ran again: go clean -testcache removed the stored result"
			return f
		}
	}
	aIDs := storedIDs(pa)
	if len(aIDs) == 0 {
		f.title = "ran again: A stored no result for it"
		switch {
		case len(a.RunNotes) > 0:
			f.lines = append(f.lines, "In A, "+strings.Join(a.RunNotes, "; ")+".")
		case len(pa.TooNew) > 0:
			f.lines = append(f.lines, "In A, "+tooNewText(a, pa))
		default:
			f.lines = append(f.lines, "A's log doesn't say why.")
			f.unknown = true
		}
		return f
	}
	var noOutput, noInputs *Lookup
	for i := range pb.Lookups {
		l := &pb.Lookups[i]
		switch l.Outcome {
		case outNoOutput:
			if noOutput == nil {
				noOutput = l
			}
		case outNoInputs:
			if noInputs == nil {
				noInputs = l
			}
		}
	}
	if noOutput != nil {
		aInput, sameID := aIDs[noOutput.TestID]
		if sameID && aInput == noOutput.InputID {
			f.title = "ran again: GOCACHE had A's input list but not A's result"
			f.lines = append(f.lines, "The inputs are unchanged. The cache B used was partly restored or trimmed.")
			return f
		}
		lines, kinds := compareInputs(a, b, pa, pb, max)
		if !sameID {
			lines = append(lines, "B's cache held a result for this test binary from a run other than A, so A may not be the run B was compared with.")
		}
		if len(kinds) == 0 {
			if pa.LogError != "" || pb.LogError != "" {
				f.title = "ran again: its inputs changed, and whyreran couldn't read them"
				f.lines = append(lines, firstNonEmpty(pa.LogError, pb.LogError))
			} else if a.GODEBUG != b.GODEBUG && godebugIsInput(b) {
				f.title = "ran again: GODEBUG changed"
				f.lines = lines
				return f
			} else {
				f.title = "ran again: its inputs changed, but the records show no difference"
				f.lines = append(lines, "The go command saw a change that happened between the end of A and B's lookup, or in a value whyreran doesn't record.")
			}
			f.unknown = true
			return f
		}
		f.title = "ran again: " + strings.Join(kinds, ", ")
		f.lines = lines
		return f
	}
	if noInputs != nil {
		for _, l := range pb.Lookups {
			if _, ok := aIDs[l.TestID]; ok {
				f.title = "ran again: B's GOCACHE didn't have A's result"
				f.lines = append(f.lines, "The test binary and flags are the same as in A, and A stored a result for them. The cache wasn't restored, was restored from another run, or was trimmed.")
				return f
			}
		}
		f.title = "ran again: the test binary or its flags changed"
		if pa.Root != pb.Root {
			f.lines = append(f.lines, fmt.Sprintf("The module is at another path: %s, then %s. Without -trimpath the path is part of the test binary.", pa.Root, pb.Root))
		}
		if fa, fb := cacheFlags(a.Command), cacheFlags(b.Command); fa != fb {
			f.lines = append(f.lines, fmt.Sprintf("The go test command changed: %q, then %q.", strings.Join(a.Command, " "), strings.Join(b.Command, " ")))
		}
		if a.GoVersion != b.GoVersion {
			f.lines = append(f.lines, "The Go version changed.")
		}
		f.lines = append(f.lines, "Source code, a dependency or a build setting can also change the test binary. whyrebuilt names which build input changed.")
		return f
	}
	f.title = "ran again, and B's log doesn't say why"
	f.unknown = true
	return f
}

// godebugIsInput reports whether the record's go command hashes GODEBUG
// into test inputs, which it does since Go 1.23.
func godebugIsInput(rec *Record) bool {
	m := regexp.MustCompile(`^go1\.(\d+)`).FindStringSubmatch(rec.GoVersion)
	if m == nil {
		return true
	}
	minor, _ := strconv.Atoi(m[1])
	return minor >= 23
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

func cacheFlags(cmd []string) string {
	return strings.Join(cmd, "\x00")
}

func inputKey(in *Input) (string, bool) {
	switch in.Op {
	case "getenv":
		return "env\x00" + in.Name, true
	case "open", "stat", "chdir":
		if in.Rel == "" {
			return "", false
		}
		return in.Op + "\x00" + in.Rel, true
	}
	return "", false
}

// compareInputs compares A's inputs for a package with B's. It returns
// lines to print and the kinds of change found.
func compareInputs(a, b *Record, pa, pb *Package, max int) ([]string, []string) {
	am := map[string]*Input{}
	var keys []string
	for _, in := range pa.Inputs {
		if k, ok := inputKey(in); ok {
			am[k] = in
			keys = append(keys, k)
		}
	}
	bm := map[string]*Input{}
	for _, in := range pb.Inputs {
		if k, ok := inputKey(in); ok {
			bm[k] = in
			if am[k] == nil {
				keys = append(keys, k)
			}
		}
	}
	var envLines, mtimeOnly, content, other []string
	for _, k := range keys {
		ia, ib := am[k], bm[k]
		switch {
		case ia == nil:
			other = append(other, fmt.Sprintf("%s: read in B but not in A", describe(b, ib)))
			continue
		case ib == nil:
			other = append(other, fmt.Sprintf("%s: read in A but not in B", describe(a, ia)))
			continue
		}
		if ia.Op == "getenv" {
			switch {
			case ia.Set != ib.Set && ia.Set:
				envLines = append(envLines, fmt.Sprintf("%s: set in A, unset in B", ia.Name))
			case ia.Set != ib.Set:
				envLines = append(envLines, fmt.Sprintf("%s: unset in A, set in B", ia.Name))
			case ia.ValueHash != ib.ValueHash:
				envLines = append(envLines, fmt.Sprintf("%s: value changed (values aren't recorded)", ia.Name))
			}
			continue
		}
		kind, text := compareStat(ia, ib)
		switch kind {
		case "":
		case "mtime":
			mtimeOnly = append(mtimeOnly, describe(b, ib)+": "+text)
		case "content":
			content = append(content, describe(b, ib)+": "+text)
		default:
			other = append(other, describe(b, ib)+": "+text)
		}
	}
	for _, l := range [][]string{content, envLines, other, mtimeOnly} {
		sort.Strings(l)
	}
	var lines, kinds []string
	if len(content) > 0 {
		kinds = append(kinds, "files it reads changed")
		lines = append(lines, limitLines(content, max)...)
	}
	if len(envLines) > 0 {
		kinds = append(kinds, "environment changed")
		lines = append(lines, limitLines(envLines, max)...)
	}
	if len(other) > 0 {
		kinds = append(kinds, "the files it reads changed")
		lines = append(lines, limitLines(other, max)...)
	}
	if len(mtimeOnly) > 0 {
		if len(content) == 0 && len(other) == 0 && len(envLines) == 0 {
			kinds = append(kinds, "only modification times changed")
		} else {
			kinds = append(kinds, "modification times changed")
		}
		lines = append(lines, limitLines(mtimeOnly, max)...)
		lines = append(lines, "Same content, new modification time. A fresh clone or a tool that rewrites files does this. Set the times from git or from content before go test, or the result is never reused.")
	}
	return lines, kinds
}

func limitLines(lines []string, max int) []string {
	if max <= 0 || len(lines) <= max {
		return lines
	}
	return append(lines[:max:max], fmt.Sprintf("and %d more", len(lines)-max))
}

func describe(rec *Record, in *Input) string {
	d := in.Rel
	if d == "" {
		d = in.Name
	}
	switch in.Op {
	case "getenv":
		return "environment variable " + in.Name
	case "chdir":
		return d + "/ (working directory)"
	case "stat":
		if in.Stat != nil && in.Stat.IsDir {
			return d + "/ (stat)"
		}
		return d + " (stat)"
	}
	if in.Stat != nil && in.Stat.IsDir {
		return d + "/"
	}
	return d
}

func fmtTime(t time.Time) string {
	return t.UTC().Format("2006-01-02 15:04:05.000 UTC")
}

// compareStat returns "", "mtime", "content" or "other", with a description.
func compareStat(ia, ib *Input) (string, string) {
	sa, sb := ia.Stat, ib.Stat
	if sa == nil || sb == nil {
		return "other", "not recorded"
	}
	switch {
	case sa.Exists && !sb.Exists:
		return "content", "existed in A, missing in B"
	case !sa.Exists && sb.Exists:
		return "content", "missing in A, exists in B"
	case !sa.Exists && !sb.Exists:
		return "", ""
	case sa.IsDir != sb.IsDir:
		return "content", "changed between file and directory"
	}
	if sa.IsDir && ia.Op == "open" {
		return compareDir(ia, ib)
	}
	if sa.Size != sb.Size || (sa.ContentHash != "" && sb.ContentHash != "" && sa.ContentHash != sb.ContentHash) {
		return "content", fmt.Sprintf("content changed (%d bytes, then %d)", sa.Size, sb.Size)
	}
	if sa.Mode != sb.Mode {
		return "other", fmt.Sprintf("permissions changed (%v, then %v)", os.FileMode(sa.Mode), os.FileMode(sb.Mode))
	}
	if !sa.ModTime.Equal(sb.ModTime) {
		if sa.IsDir || sa.ContentHash != "" && sa.ContentHash == sb.ContentHash {
			return "mtime", fmt.Sprintf("modified %s, then %s", fmtTime(sa.ModTime), fmtTime(sb.ModTime))
		}
		return "other", fmt.Sprintf("modified %s, then %s; content not compared", fmtTime(sa.ModTime), fmtTime(sb.ModTime))
	}
	return "", ""
}

func compareDir(ia, ib *Input) (string, string) {
	ea := map[string]Stat{}
	for _, e := range ia.Entries {
		ea[e.Name] = e.Stat
	}
	eb := map[string]Stat{}
	for _, e := range ib.Entries {
		eb[e.Name] = e.Stat
	}
	var added, removed, changed []string
	mtimes := 0
	for n, s := range eb {
		o, ok := ea[n]
		switch {
		case !ok:
			added = append(added, n)
		case o.Size != s.Size || o.IsDir != s.IsDir || o.Mode != s.Mode || (o.ContentHash != s.ContentHash):
			changed = append(changed, n)
		case !o.ModTime.Equal(s.ModTime):
			mtimes++
		}
	}
	for n := range ea {
		if _, ok := eb[n]; !ok {
			removed = append(removed, n)
		}
	}
	sort.Strings(added)
	sort.Strings(removed)
	sort.Strings(changed)
	var parts []string
	if len(added) > 0 {
		parts = append(parts, "added "+limitList(added, 3))
	}
	if len(removed) > 0 {
		parts = append(parts, "removed "+limitList(removed, 3))
	}
	if len(changed) > 0 {
		parts = append(parts, "changed "+limitList(changed, 3))
	}
	if len(parts) > 0 {
		return "content", "entries " + strings.Join(parts, "; ")
	}
	dirMtime := !ia.Stat.ModTime.Equal(ib.Stat.ModTime)
	if mtimes > 0 || dirMtime {
		var p []string
		if dirMtime {
			p = append(p, "the directory")
		}
		if mtimes > 0 {
			p = append(p, plural(mtimes, "entry", "entries"))
		}
		return "mtime", "same entries and content, new modification time on " + strings.Join(p, " and ")
	}
	if ia.Stat.Mode != ib.Stat.Mode {
		return "other", "permissions changed"
	}
	return "", ""
}

// ---------------------------------------------------------------- helpers

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

func list(items []string) string {
	return limitList(items, 3)
}

func contains(s []string, x string) bool {
	for _, v := range s {
		if v == x {
			return true
		}
	}
	return false
}

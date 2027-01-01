package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const page = `<html><head><style>p{}</style></head><body>
<p>An occurrence of the LAG<em>n</em> function that is executed
conditionally stores and return values only from the observations for
which the condition is satisfied.</p></body></html>`

func setup(t *testing.T, doc string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	d := filepath.Join(dir, "notes.md")
	s := filepath.Join(dir, "lag.html")
	if err := os.WriteFile(d, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s, []byte(page), 0o644); err != nil {
		t.Fatal(err)
	}
	return d, s
}

func run(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Run(args, &out, &errb)
	return code, out.String(), errb.String()
}

func TestAllVerbatimExitsZero(t *testing.T) {
	d, s := setup(t, "SAS: \"stores and return values only from the observations\".\n")
	code, out, _ := run(d, s)
	if code != 0 || !strings.Contains(out, "notes.md:1: verbatim in "+s) ||
		!strings.Contains(out, "summary: 1 doc, 1 quote, 1 verbatim, 0 differs, 0 not found") {
		t.Fatalf("code %d, out:\n%s", code, out)
	}
}

func TestDiffersExitsOne(t *testing.T) {
	d, s := setup(t, "Old: \"executed conditionally will store and return values\".\n")
	code, out, _ := run(d, s)
	if code != 1 {
		t.Fatalf("code %d", code)
	}
	for _, w := range []string{
		"notes.md:1: differs from " + s + " (2 word edits)",
		"  source: executed conditionally stores and return values",
		`  change: "will store" -> "stores"`,
	} {
		if !strings.Contains(out, w) {
			t.Fatalf("missing %q in:\n%s", w, out)
		}
	}
}

func TestNotFoundExitsOne(t *testing.T) {
	d, s := setup(t, "\"the moon is made of cheese\"\n")
	code, out, _ := run(d, s)
	if code != 1 || !strings.Contains(out, "not found in any source") {
		t.Fatalf("code %d, out:\n%s", code, out)
	}
}

func TestJSONIsValidAndSorted(t *testing.T) {
	d, s := setup(t, "\"executed conditionally will store and return values\"\n")
	code, out, _ := run("--json", d, s)
	if code != 1 {
		t.Fatalf("code %d", code)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("bad JSON: %v\n%s", err, out)
	}
	keys := []string{`"docs"`, `"match"`, `"quotelint_version"`, `"quotes"`, `"sources"`, `"summary"`}
	last := -1
	for _, k := range keys {
		i := strings.Index(out, k)
		if i <= last {
			t.Fatalf("key %s out of order in:\n%s", k, out)
		}
		last = i
	}
	if v["match"] != false {
		t.Fatalf("match = %v", v["match"])
	}
	// The same version as -V prints.
	_, ver, _ := run("-V")
	if want := "quotelint " + v["quotelint_version"].(string) + "\n"; ver != want {
		t.Fatalf("quotelint_version %q, -V printed %q", v["quotelint_version"], ver)
	}
}

func TestJSONSameBytesTwice(t *testing.T) {
	d, s := setup(t, "\"stores and return values\" and \"the moon is cheese\"\n")
	_, a, _ := run("--json", d, s)
	_, b, _ := run("--json", d, s)
	if a != b {
		t.Fatal("2 runs printed different JSON")
	}
}

func TestMinWords(t *testing.T) {
	d, s := setup(t, "\"made up words\" and \"the moon is made of cheese\"\n")
	_, out, _ := run("--min-words", "4", d, s)
	if !strings.Contains(out, "summary: 1 doc, 1 quote,") {
		t.Fatalf("out:\n%s", out)
	}
	_, out, _ = run("--min-words=1", d, s)
	if !strings.Contains(out, "summary: 1 doc, 2 quotes,") {
		t.Fatalf("out:\n%s", out)
	}
}

func TestMaxWords(t *testing.T) {
	d, s := setup(t, "\"made up words\" and \"the moon is made of cheese\"\n")
	_, out, _ := run("--max-words", "3", d, s)
	if !strings.Contains(out, ":1: not found in any source: \"made up words\"\n") || !strings.Contains(out, "summary: 1 doc, 1 quote,") {
		t.Fatalf("out:\n%s", out)
	}
	_, out, _ = run("--max-words=6", d, s)
	if !strings.Contains(out, "summary: 1 doc, 2 quotes,") {
		t.Fatalf("out:\n%s", out)
	}
	// The default --min-words 3 is above 2, and --min-words 1 is not.
	code, out, errOut := run("--max-words", "2", d, s)
	if code != 2 || out != "" || errOut != "quotelint: --max-words 2 is below --min-words 3, so no quote could be checked\nTry quotelint --help.\n" {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}
	if code, _, errOut := run("--min-words", "1", "--max-words", "2", d, s); code == 2 {
		t.Fatalf("err %q", errOut)
	}
}

func TestSkipFile(t *testing.T) {
	doc := "Ok: \"stores and return values only from the observations\".\n" +
		"Old: \"executed conditionally will store and return values\".\n" +
		"Gone: \"nothing like  this sits in the source\".\n"
	d, s := setup(t, doc)
	skip := filepath.Join(filepath.Dir(d), "skip.txt")
	list := "# Known paraphrases\n\n" +
		d + ":2\tthe 2023 wording, kept on purpose\n" +
		"nothing like this sits in the source\tsaid in a talk, not written\r\n"
	if err := os.WriteFile(skip, []byte(list), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errs := run("--skip", skip, d, s)
	if code != 0 || errs != "" ||
		!strings.Contains(out, "notes.md:2: skipped (the 2023 wording, kept on purpose): \"executed") ||
		!strings.Contains(out, "notes.md:3: skipped (said in a talk, not written): \"nothing") ||
		!strings.HasSuffix(out, "summary: 1 doc, 3 quotes, 1 verbatim, 0 differs, 0 not found, 2 skipped\n") {
		t.Fatalf("code %d, errs %q, out:\n%s", code, errs, out)
	}

	code, out, _ = run("--skip="+skip, "--json", "--problems-only", d, s)
	var r report
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	if code != 0 || len(r.Quotes) != 0 || r.Summary.Skipped != 2 || r.Summary.Quotes != 3 || !r.Match {
		t.Fatalf("code %d, out:\n%s", code, out)
	}
	code, out, _ = run("--skip", skip, "--json", d, s)
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	if code != 0 || r.Quotes[1].Status != "skipped" || r.Quotes[1].Reason != "the 2023 wording, kept on purpose" {
		t.Fatalf("code %d, out:\n%s", code, out)
	}

	// An entry that matches no quote is named on stderr as written, with no escapes (a Windows path keeps single
	// back-slashes), and changes nothing else.
	stale := list + `a quote with a \ that is no longer there` + "\tfixed since\n" + d + ":9\tline moved\n"
	if err := os.WriteFile(skip, []byte(stale), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errs = run("--skip", skip, d, s)
	want := "quotelint: " + skip + ": no quote matches the skip entry \"a quote with a \\ that is no longer there\"\n" +
		"quotelint: " + skip + ": no quote matches the skip entry \"" + d + ":9\"\n"
	if code != 0 || errs != want || !strings.HasSuffix(out, "2 skipped\n") {
		t.Fatalf("code %d, errs %q, out:\n%s", code, errs, out)
	}

	// A line with no tab, or no reason, stops the run.
	for _, bad := range []string{"notes.md:2 no tab here\n", "notes.md:2\t  \n", "\treason only\n"} {
		if err := os.WriteFile(skip, []byte("# ok\n"+bad), 0o644); err != nil {
			t.Fatal(err)
		}
		code, _, errs = run("--skip", skip, d, s)
		if code != 2 || !strings.Contains(errs, "skip.txt:2: needs what to skip, a tab, then a reason") {
			t.Fatalf("%q: code %d, errs %q", bad, code, errs)
		}
	}
	if code, _, errs = run("--skip", d+".missing", d, s); code != 2 || errs == "" {
		t.Fatalf("missing file: code %d, errs %q", code, errs)
	}
	if code, _, errs = run(d, s, "--skip"); code != 2 || !strings.Contains(errs, "--skip needs a file") {
		t.Fatalf("no file: code %d, errs %q", code, errs)
	}
}

func TestProblemsOnly(t *testing.T) {
	doc := "Ok: \"stores and return values only from the observations\".\n" +
		"Old: \"executed conditionally will store and return values\".\n" +
		"Gone: \"nothing like this sits in the source\".\n"
	d, s := setup(t, doc)
	code, out, _ := run("--problems-only", d, s)
	if code != 1 || strings.Contains(out, "verbatim in") ||
		!strings.Contains(out, "notes.md:2: differs from") ||
		!strings.Contains(out, "notes.md:3: not found in any source") ||
		!strings.Contains(out, "summary: 1 doc, 3 quotes, 1 verbatim, 1 differs, 1 not found") {
		t.Fatalf("code %d, out:\n%s", code, out)
	}

	code, out, _ = run("--problems-only", "--json", d, s)
	var r report
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	if code != 1 || len(r.Quotes) != 2 || r.Quotes[0].Line != 2 || r.Quotes[1].Line != 3 ||
		r.Summary.Quotes != 3 || r.Summary.Verbatim != 1 {
		t.Fatalf("code %d, out:\n%s", code, out)
	}

	// With every quote verbatim, only the summary is left, and the exit status stays 0.
	d, s = setup(t, "SAS: \"stores and return values only from the observations\".\n")
	code, out, _ = run("--problems-only", d, s)
	if code != 0 || out != "summary: 1 doc, 1 quote, 1 verbatim, 0 differs, 0 not found\n" {
		t.Fatalf("code %d, out:\n%q", code, out)
	}
}

func TestFailOn(t *testing.T) {
	differs := "Edited: \"stores and return values only from the observation\".\n"
	d, s := setup(t, differs)
	_, full, _ := run(d, s)
	for _, args := range [][]string{{d, s}, {"--fail-on", "any", d, s}, {"--fail-on=any", d, s}} {
		if code, _, _ := run(args...); code != 1 {
			t.Fatalf("%v: code %d", args, code)
		}
	}
	// The quote that differs is still reported, the exit status is 0.
	for _, args := range [][]string{{"--fail-on", "not-found", d, s}, {d, s, "--fail-on=not-found"}} {
		if code, out, _ := run(args...); code != 0 || out != full {
			t.Fatalf("%v: code %d, out %q", args, code, out)
		}
	}
	d, s = setup(t, differs+"Gone: \"nothing like this sits in the source\".\n")
	if code, _, _ := run("--fail-on", "not-found", d, s); code != 1 {
		t.Fatalf("not found: code %d", code)
	}
	for arg, msg := range map[string]string{
		"--fail-on=differs": `--fail-on needs any or not-found, got "differs"`,
		"--fail-on":         "--fail-on needs any or not-found",
	} {
		code, _, errOut := run(arg)
		if code != 2 || !strings.Contains(errOut, msg) {
			t.Fatalf("%s: code %d, stderr %q", arg, code, errOut)
		}
	}
}

func TestSummary(t *testing.T) {
	doc := "Ok: \"stores and return values only from the observations\".\n" +
		"Gone: \"nothing like this sits in the source\".\n"
	d, s := setup(t, doc)
	_, full, _ := run(d, s)
	lines := strings.Split(strings.TrimSuffix(full, "\n"), "\n")
	code, out, _ := run("--summary", d, s)
	if code != 1 || out != lines[len(lines)-1]+"\n" ||
		out != "summary: 1 doc, 2 quotes, 1 verbatim, 0 differs, 1 not found\n" {
		t.Fatalf("code %d, out %q", code, out)
	}
	// With --problems-only the summary line is the same, since it counts every quote.
	if _, again, _ := run("--summary", "--problems-only", d, s); again != out {
		t.Fatalf("with --problems-only: %q", again)
	}
	// --json and --quiet win over --summary.
	_, js, _ := run("--json", d, s)
	if _, got, _ := run("--summary", "--json", d, s); got != js {
		t.Fatalf("--json: %q", got)
	}
	if code, got, _ := run("--summary", "-q", d, s); code != 1 || got != "" {
		t.Fatalf("-q: code %d, out %q", code, got)
	}
	d, s = setup(t, "SAS: \"stores and return values only from the observations\".\n")
	if code, got, _ := run(d, s, "--summary"); code != 0 ||
		got != "summary: 1 doc, 1 quote, 1 verbatim, 0 differs, 0 not found\n" {
		t.Fatalf("all verbatim: code %d, out %q", code, got)
	}
}

func TestQuiet(t *testing.T) {
	doc := "Ok: \"stores and return values only from the observations\".\n" +
		"Gone: \"nothing like this sits in the source\".\n"
	d, s := setup(t, doc)
	for _, flags := range [][]string{{"-q"}, {"--quiet"}, {"--quiet", "--json"}} {
		code, out, errOut := run(append(flags, d, s)...)
		if code != 1 || out != "" || errOut != "" {
			t.Fatalf("%v: code %d, out %q, stderr %q", flags, code, out, errOut)
		}
	}
	d, s = setup(t, "SAS: \"stores and return values only from the observations\".\n")
	if code, out, _ := run("-q", d, s); code != 0 || out != "" {
		t.Fatalf("code %d, out %q", code, out)
	}
	// An error still prints, with exit status 2.
	if code, out, errOut := run("-q", d, filepath.Join(t.TempDir(), "missing.txt")); code != 2 || out != "" || errOut == "" {
		t.Fatalf("code %d, out %q, stderr %q", code, out, errOut)
	}
}

func TestFoldQuotes(t *testing.T) {
	dir := t.TempDir()
	d := filepath.Join(dir, "d.md")
	s := filepath.Join(dir, "s.txt")
	os.WriteFile(d, []byte("“SAS writes \"x\" for it's value”\n"), 0o644)
	os.WriteFile(s, []byte("SAS writes “x” for it’s value"), 0o644)
	if code, _, _ := run(d, s); code != 1 {
		t.Fatalf("strict code %d", code)
	}
	if code, out, _ := run("--fold-quotes", d, s); code != 0 {
		t.Fatalf("folded code %d:\n%s", code, out)
	}
}

func TestFoldDashes(t *testing.T) {
	dir := t.TempDir()
	d := filepath.Join(dir, "d.md")
	s := filepath.Join(dir, "s.txt")
	os.WriteFile(d, []byte("He wrote \"see pages 10-12 of the long-term plan\".\n"), 0o644)
	os.WriteFile(s, []byte("Please see pages 10\u201312 of the long\u2011term plan."), 0o644)
	if code, _, _ := run(d, s); code != 1 {
		t.Fatalf("strict code %d", code)
	}
	code, out, _ := run("--fold-dashes", d, s)
	if code != 0 || !strings.HasSuffix(out, "summary: 1 doc, 1 quote, 1 verbatim, 0 differs, 0 not found\n") {
		t.Fatalf("folded code %d:\n%s", code, out)
	}
}

func TestIgnoreCase(t *testing.T) {
	d, s := setup(t, "Ok: \"Stores and return values only from the observations\".\n")
	if code, _, _ := run(d, s); code != 1 {
		t.Fatalf("strict code %d", code)
	}
	code, out, _ := run("--ignore-case", d, s)
	if code != 0 || !strings.HasSuffix(out, "summary: 1 doc, 1 quote, 1 verbatim, 0 differs, 0 not found\n") {
		t.Fatalf("folded code %d:\n%s", code, out)
	}
}

func TestDashDocReadsStandardInput(t *testing.T) {
	d, s := setup(t, "x\n")
	saved := Stdin
	defer func() { Stdin = saved }()
	Stdin = strings.NewReader("Ok: \"stores and return values only from the observations\".\n")
	code, out, errOut := run("-", s)
	want := "-:1: verbatim in " + s + ": \"stores and return values only from the observations\"\n" +
		"summary: 1 doc, 1 quote, 1 verbatim, 0 differs, 0 not found\n"
	if code != 0 || out != want {
		t.Fatalf("stdin doc: code %d, err %q:\n%s", code, errOut, out)
	}
	// With -s, - comes 1st, before the DOC files.
	write(t, d, "Bad: \"stores and returns values only from the observations\".\n")
	Stdin = strings.NewReader("Ok: \"stores and return values only from the observations\".\n")
	code, out, errOut = run("--json", "-s", s, d, "-")
	var r struct {
		Docs   []string `json:"docs"`
		Quotes []struct {
			Doc    string `json:"doc"`
			Status string `json:"status"`
		} `json:"quotes"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if code != 1 || strings.Join(r.Docs, " ") != "- "+d || len(r.Quotes) != 2 ||
		r.Quotes[0].Doc != "-" || r.Quotes[0].Status != "verbatim" || r.Quotes[1].Status != "differs" {
		t.Fatalf("stdin doc with -s: code %d, err %q:\n%s", code, errOut, out)
	}
	for _, c := range [][]string{{"-s", s, "-", "-"}, {d, "-"}, {"-s", "-", d}} {
		code, out, errOut := run(c...)
		if code != 2 || out != "" || !strings.HasPrefix(errOut, "quotelint: a ") {
			t.Fatalf("%q: code %d, out %q, err %q", c, code, out, errOut)
		}
	}
}

func TestStdinNameNamesTheDashDoc(t *testing.T) {
	d, s := setup(t, "x\n")
	saved := Stdin
	defer func() { Stdin = saved }()
	quote := "Ok: \"stores and return values only from the observations\".\n"
	Stdin = strings.NewReader(quote)
	code, out, errOut := run("--stdin-name", "draft.md", "-", s)
	want := "draft.md:1: verbatim in " + s + ": \"stores and return values only from the observations\"\n"
	if code != 0 || !strings.HasPrefix(out, want) {
		t.Fatalf("code %d, err %q:\n%s", code, errOut, out)
	}
	// A SOURCE file of that name is left out, as a DOC file is: here the only source, so none is left.
	Stdin = strings.NewReader(quote)
	code, _, errOut = run("--stdin-name="+s, "-s", s, "-")
	if code != 2 || !strings.Contains(errOut, "no SOURCE left once the DOCs are left out") {
		t.Fatalf("code %d, err %q", code, errOut)
	}
	// The JSON and the --skip keys use the name.
	skip := filepath.Join(filepath.Dir(d), "skip.txt")
	write(t, skip, "draft.md:1\tquoted from a talk\n")
	Stdin = strings.NewReader(quote)
	_, js, _ := run("--json", "--skip", skip, "--stdin-name", "draft.md", "-", s)
	var r struct {
		Docs   []string `json:"docs"`
		Quotes []struct {
			Doc    string `json:"doc"`
			Status string `json:"status"`
		} `json:"quotes"`
	}
	if err := json.Unmarshal([]byte(js), &r); err != nil {
		t.Fatalf("%v: %s", err, js)
	}
	if strings.Join(r.Docs, " ") != "draft.md" || len(r.Quotes) != 1 ||
		r.Quotes[0].Doc != "draft.md" || r.Quotes[0].Status != "skipped" {
		t.Fatalf("json:\n%s", js)
	}
	// It needs a name, and a DOC of -.
	for _, c := range [][]string{{"--stdin-name", "", "-", s}, {"--stdin-name=-", "-", s}, {"-", s, "--stdin-name"}, {"--stdin-name", "x.md", d, s}} {
		code, out, errOut := run(c...)
		if code != 2 || out != "" || !strings.Contains(errOut, "--stdin-name") {
			t.Fatalf("%q: code %d, out %q, err %q", c, code, out, errOut)
		}
	}
}

func TestUnknownOptionSuggestsTheNearestOne(t *testing.T) {
	d, s := setup(t, "x\n")
	for _, c := range []struct{ arg, want string }{
		{"--sorce", "quotelint: unknown option --sorce (did you mean --source?)\n"},
		{"--min-word=3", "quotelint: unknown option --min-word=3 (did you mean --min-words?)\n"},
		{"--jsno", "quotelint: unknown option --jsno (did you mean --json?)\n"},
		// Within 2 edits of both --min-words and --max-words: no guess.
		{"--m-words", "quotelint: unknown option --m-words\n"},
		{"--frobnicate", "quotelint: unknown option --frobnicate\n"},
		{"-x", "quotelint: unknown option -x\n"},
	} {
		code, out, errOut := run(c.arg, d, s)
		if code != 2 || out != "" || !strings.HasPrefix(errOut, c.want) {
			t.Fatalf("%s: code %d, out %q, err %q", c.arg, code, out, errOut)
		}
	}
}

func TestLongOptionsMatchTheHelp(t *testing.T) {
	// Every long option in the help is a suggestion, and every suggestion is in the help.
	seen := map[string]bool{}
	for _, f := range strings.Fields(usage) {
		f = strings.Trim(f, ",.()[]")
		if f, _, _ = strings.Cut(f, "="); strings.HasPrefix(f, "--") && len(f) > 2 {
			seen[f] = true
		}
	}
	var help []string
	for f := range seen {
		help = append(help, f)
	}
	sort.Strings(help)
	if strings.Join(help, " ") != strings.Join(longOptions, " ") {
		t.Fatalf("help %q\nhint %q", help, longOptions)
	}
}

func TestErrorsExitTwo(t *testing.T) {
	d, s := setup(t, "x\n")
	cases := [][]string{
		{},
		{d},
		{"--bogus", d, s},
		{"--min-words", "0", d, s},
		{"--min-words"},
		{"--max-words", "0", d, s},
		{"--max-words", "x", d, s},
		{"--max-words"},
		{filepath.Join(filepath.Dir(d), "missing.md"), s},
		{d, filepath.Join(filepath.Dir(d), "missing.html")},
	}
	for _, c := range cases {
		code, out, errOut := run(c...)
		if code != 2 || out != "" || !strings.HasPrefix(errOut, "quotelint: ") {
			t.Fatalf("%q: code %d, out %q, err %q", c, code, out, errOut)
		}
	}
}

func TestHelpAndVersion(t *testing.T) {
	code, out, _ := run("--help")
	if code != 0 || !strings.HasPrefix(out, "Usage: quotelint [OPTIONS] DOC SOURCE...\n       quotelint [OPTIONS] -s SOURCE") {
		t.Fatalf("help: %d %q", code, out)
	}
	code, out, _ = run("-V")
	if code != 0 || out != "quotelint "+Version+"\n" {
		t.Fatalf("version: %d %q", code, out)
	}
}

func TestDoubleDashEndsOptions(t *testing.T) {
	dir := t.TempDir()
	d := filepath.Join(dir, "--json")
	s := filepath.Join(dir, "s.txt")
	os.WriteFile(d, []byte("\"a b c\"\n"), 0o644)
	os.WriteFile(s, []byte("a b c"), 0o644)
	old, _ := os.Getwd()
	defer os.Chdir(old)
	os.Chdir(dir)
	code, out, _ := run("--", "--json", "s.txt")
	if code != 0 || !strings.HasPrefix(out, "--json:1: verbatim") {
		t.Fatalf("code %d, out %q", code, out)
	}
}

func TestNoQuotesMatches(t *testing.T) {
	d, s := setup(t, "No quotes here.\n")
	code, out, _ := run(d, s)
	if code != 0 || out != "summary: 1 doc, 0 quotes, 0 verbatim, 0 differs, 0 not found\n" {
		t.Fatalf("code %d, out %q", code, out)
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSourceFolderIsWalked(t *testing.T) {
	dir := t.TempDir()
	d := filepath.Join(dir, "notes.md")
	write(t, d, "\"alpha beta gamma\" and \"delta epsilon zeta\"\n")
	src := filepath.Join(dir, "src")
	write(t, filepath.Join(src, "a.txt"), "x alpha beta gamma y")
	write(t, filepath.Join(src, "sub", "b.html"), "<p>delta <em>epsilon</em> zeta</p>")
	write(t, filepath.Join(src, "skip.pdf"), "delta epsilon zeta")
	write(t, filepath.Join(src, ".git", "c.txt"), "never read")
	code, out, errOut := run(d, src)
	if code != 0 {
		t.Fatalf("code %d, out:\n%s%s", code, out, errOut)
	}
	if !strings.Contains(out, "verbatim in "+filepath.Join(src, "a.txt")) ||
		!strings.Contains(out, "verbatim in "+filepath.Join(src, "sub", "b.html")) {
		t.Fatalf("out:\n%s", out)
	}
	_, js, _ := run("--json", d, src)
	if strings.Contains(js, "skip.pdf") || strings.Contains(js, ".git") {
		t.Fatalf("read a file it should skip:\n%s", js)
	}
}

func TestExcludeSkipsNamesInFolders(t *testing.T) {
	dir := t.TempDir()
	docs := filepath.Join(dir, "docs")
	write(t, filepath.Join(docs, "1.md"), "\"alpha beta gamma\"\n")
	write(t, filepath.Join(docs, "drafts", "2.md"), "\"not in any source\"\n")
	src := filepath.Join(dir, "src")
	write(t, filepath.Join(src, "a.txt"), "x alpha beta gamma y")
	write(t, filepath.Join(src, "old.bak.txt"), "alpha beta gamma")
	code, out, _ := run("-s", src, docs)
	if code != 1 || !strings.Contains(out, "summary: 2 docs") {
		t.Fatalf("without --exclude: code %d\n%s", code, out)
	}
	code, out, errOut := run("--exclude", "drafts", "--exclude=*.bak.txt", "-s", src, docs)
	if code != 0 || !strings.Contains(out, "summary: 1 doc, 1 quote, 1 verbatim") {
		t.Fatalf("code %d\n%s%s", code, out, errOut)
	}
	_, js, _ := run("--json", "--exclude", "drafts", "--exclude", "*.bak.txt", "-s", src, docs)
	if strings.Contains(js, "drafts") || strings.Contains(js, "old.bak.txt") {
		t.Fatalf("read a file --exclude names:\n%s", js)
	}
	// A bad or a missing pattern is a usage error.
	for _, args := range [][]string{{"--exclude", "[a-", "-s", src, docs}, {"--exclude=", "-s", src, docs}, {"-s", src, docs, "--exclude"}} {
		code, _, errOut := run(args...)
		if code != 2 || !strings.Contains(errOut, "--exclude") || !strings.Contains(errOut, "Try quotelint --help.") {
			t.Fatalf("%q: code %d, err %q", args, code, errOut)
		}
	}
}

func TestSeveralDocsWithSourceFlag(t *testing.T) {
	dir := t.TempDir()
	s := filepath.Join(dir, "s.txt")
	write(t, s, "the quick brown fox jumps over the lazy dog")
	d1 := filepath.Join(dir, "docs", "1.md")
	d2 := filepath.Join(dir, "docs", "deep", "2.txt")
	write(t, d1, "\"quick brown fox\"\n")
	write(t, d2, "\n\"the lazy cat\"\n")
	code, out, _ := run("-s", s, filepath.Join(dir, "docs"))
	if code != 1 {
		t.Fatalf("code %d", code)
	}
	for _, w := range []string{
		d1 + ":1: verbatim in " + s,
		d2 + ":2: differs from " + s,
		"summary: 2 docs, 2 quotes, 1 verbatim, 1 differs, 0 not found",
	} {
		if !strings.Contains(out, w) {
			t.Fatalf("missing %q in:\n%s", w, out)
		}
	}
	code, out, _ = run("--source="+s, d1, d2)
	if code != 1 || !strings.Contains(out, "summary: 2 docs") {
		t.Fatalf("2 files: code %d\n%s", code, out)
	}
}

func TestDocIsNotItsOwnSource(t *testing.T) {
	dir := t.TempDir()
	d := filepath.Join(dir, "notes.md")
	write(t, d, "\"made up words here\"\n")
	write(t, filepath.Join(dir, "real.txt"), "nothing alike at all")
	code, out, _ := run("-s", dir, d)
	if code != 1 || !strings.Contains(out, "not found in any source") {
		t.Fatalf("code %d, out:\n%s", code, out)
	}
	code, _, errOut := run("-s", d, d)
	if code != 2 || !strings.Contains(errOut, "no SOURCE left") {
		t.Fatalf("code %d, err %q", code, errOut)
	}
}

func TestEmptyFolderIsAnError(t *testing.T) {
	dir := t.TempDir()
	d := filepath.Join(dir, "notes.md")
	write(t, d, "\"a b c\"\n")
	empty := filepath.Join(dir, "empty")
	os.Mkdir(empty, 0o755)
	code, _, errOut := run(d, empty)
	if code != 2 || !strings.Contains(errOut, "no file ending in") {
		t.Fatalf("code %d, err %q", code, errOut)
	}
	code, _, errOut = run("-s", d)
	if code != 2 || !strings.Contains(errOut, "need at least 1 DOC") {
		t.Fatalf("code %d, err %q", code, errOut)
	}
}

func TestSingleAndNestedQuotes(t *testing.T) {
	d, s := setup(t, "A: 'stores and return values only from the observations'.\n\n"+
		"B: “The guide says ‘executed conditionally stores and return values’ here.”\n")
	code, out, _ := run(d, s)
	if code != 1 {
		t.Fatalf("code %d, out:\n%s", code, out)
	}
	for _, w := range []string{
		"notes.md:1: verbatim in " + s + `: "stores and return values only from the observations"`,
		"notes.md:3: not found in any source: \"The guide says ‘executed conditionally stores and return val...\"",
		"notes.md:3: verbatim in " + s + `: "executed conditionally stores and return values"`,
		"summary: 1 doc, 3 quotes, 2 verbatim, 0 differs, 1 not found",
	} {
		if !strings.Contains(out, w) {
			t.Fatalf("missing %q in:\n%s", w, out)
		}
	}
}

func TestURLSourceIsCachedAndRefreshed(t *testing.T) {
	served := page
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(served))
	}))
	defer srv.Close()
	dir := t.TempDir()
	d := filepath.Join(dir, "notes.md")
	if err := os.WriteFile(d, []byte("SAS: \"stores and return values only from the observations\".\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(dir, "pages")
	u := srv.URL + "/lag"

	code, out, errOut := run("--cache-dir", cache, d, u)
	if code != 0 || hits != 1 || !strings.Contains(out, "notes.md:1: verbatim in "+u) ||
		!strings.Contains(out, "page: "+u+" (fetched ") {
		t.Fatalf("1st run: code %d, hits %d, out:\n%s%s", code, hits, out, errOut)
	}

	// The page changes. Without --refresh the cached copy still answers.
	served = strings.Replace(page, "stores and return", "keeps and returns", 1)
	code, out, _ = run("--cache-dir="+cache, d, u)
	if code != 0 || hits != 1 || !strings.Contains(out, "page: "+u+" (from the cache, fetched ") {
		t.Fatalf("cached run: code %d, hits %d, out:\n%s", code, hits, out)
	}

	code, out, _ = run("--cache-dir", cache, "--refresh", "--json", d, u, u)
	if code != 1 || hits != 2 {
		t.Fatalf("refresh: code %d, hits %d, out:\n%s", code, hits, out)
	}
	var r struct {
		Pages []struct {
			URL       string `json:"url"`
			FromCache bool   `json:"from_cache"`
			FetchedAt string `json:"fetched_at"`
		} `json:"pages"`
		Sources []string `json:"sources"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Pages) != 1 || r.Pages[0].URL != u || r.Pages[0].FromCache || r.Pages[0].FetchedAt == "" ||
		len(r.Sources) != 1 || r.Sources[0] != u {
		t.Fatalf("json %+v", r)
	}
}

func TestCacheDirComesFromTheEnvironment(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(page))
	}))
	defer srv.Close()
	dir := t.TempDir()
	d := filepath.Join(dir, "notes.md")
	if err := os.WriteFile(d, []byte("SAS: \"stores and return values only from the observations\".\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	u := srv.URL + "/lag"
	fromEnv := filepath.Join(dir, "env")
	t.Setenv("QUOTELINT_CACHE_DIR", fromEnv)
	if code, out, errOut := run(d, u); code != 0 || hits != 1 {
		t.Fatalf("1st run: code %d, hits %d:\n%s%s", code, hits, out, errOut)
	}
	if files, _ := os.ReadDir(fromEnv); len(files) != 1 {
		t.Fatalf("QUOTELINT_CACHE_DIR holds %d files, want 1", len(files))
	}
	if _, out, _ := run(d, u); hits != 1 || !strings.Contains(out, "(from the cache, fetched ") {
		t.Fatalf("2nd run: hits %d:\n%s", hits, out)
	}
	// --cache-dir wins: an empty folder there means a new fetch.
	flag := filepath.Join(dir, "flag")
	if code, _, _ := run("--cache-dir", flag, d, u); code != 0 || hits != 2 {
		t.Fatalf("--cache-dir run: code %d, hits %d", code, hits)
	}
	if files, _ := os.ReadDir(flag); len(files) != 1 {
		t.Fatalf("--cache-dir holds %d files, want 1", len(files))
	}
	// An empty value counts as unset, so the user cache folder is used. It is pointed at a
	// temporary folder here, as each system names it.
	t.Setenv("QUOTELINT_CACHE_DIR", "")
	home := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", home)
	t.Setenv("HOME", home)
	t.Setenv("LocalAppData", home)
	if code, _, errOut := run(d, u); code != 0 || hits != 3 {
		t.Fatalf("empty variable: code %d, hits %d:\n%s", code, hits, errOut)
	}
}

func TestJSONHasNoPagesWithoutURLSources(t *testing.T) {
	d, s := setup(t, "SAS: \"stores and return values only from the observations\".\n")
	_, out, _ := run("--json", d, s)
	if strings.Contains(out, `"pages"`) {
		t.Fatalf("pages key without a URL source:\n%s", out)
	}
}

func TestURLFetchErrorExitsTwo(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	d, _ := setup(t, "x\n")
	code, _, errOut := run("--cache-dir", t.TempDir(), d, srv.URL+"/missing")
	if code != 2 || !strings.Contains(errOut, "the server answered 404 Not Found") {
		t.Fatalf("code %d, stderr %s", code, errOut)
	}
	if code, _, errOut := run("--cache-dir=", d, "x"); code != 2 || !strings.Contains(errOut, "--cache-dir needs a folder") {
		t.Fatalf("code %d, stderr %s", code, errOut)
	}
	if code, _, errOut := run("x", "--cache-dir"); code != 2 || !strings.Contains(errOut, "--cache-dir needs a folder") {
		t.Fatalf("code %d, stderr %s", code, errOut)
	}
}

// le encodes s as UTF-16 LE with a byte-order mark, as Notepad saves it.
func le(s string) []byte {
	b := []byte{0xFF, 0xFE}
	for _, r := range s {
		b = append(b, byte(r), byte(r>>8))
	}
	return b
}

func TestUTF16DocAndSource(t *testing.T) {
	dir := t.TempDir()
	d := filepath.Join(dir, "notes.md")
	s := filepath.Join(dir, "sas.txt")
	if err := os.WriteFile(d, le("Intro.\r\nSAS: \"stores and return values only from the observations\".\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s, le("A LAG function stores and return values only from the observations for which the condition is satisfied.\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errs := run(d, s)
	if code != 0 || !strings.Contains(out, "notes.md:2: verbatim in "+s) {
		t.Fatalf("code %d, out:\n%s\nerr:\n%s", code, out, errs)
	}
}

func TestDocThatIsNotUTF8ExitsTwo(t *testing.T) {
	// Saved as Windows-1252, the curly marks are bytes 93 and 94. Read as
	// UTF-8, they were not marks, the run found 0 quotes and exited 0.
	doc := "Old: \x93executed conditionally will store and return values\x94.\n"
	d, s := setup(t, doc)
	code, out, errs := run(d, s)
	if code != 2 || out != "" || !strings.Contains(errs, d+": not UTF-8 text") {
		t.Fatalf("code %d, out:\n%s\nerr:\n%s", code, out, errs)
	}

	saved := Stdin
	defer func() { Stdin = saved }()
	Stdin = strings.NewReader(doc)
	code, _, errs = run("--stdin-name", "draft.md", "-", s)
	if code != 2 || !strings.Contains(errs, "draft.md: not UTF-8 text") {
		t.Fatalf("code %d, err:\n%s", code, errs)
	}

	skip := filepath.Join(filepath.Dir(d), "skip.txt")
	if err := os.WriteFile(skip, []byte("notes.md:1\t\x93known\x94\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ok, _ := setup(t, "SAS: \"stores and return values only from the observations\".\n")
	code, _, errs = run("--skip", skip, ok, s)
	if code != 2 || !strings.Contains(errs, skip+": not UTF-8 text") {
		t.Fatalf("code %d, err:\n%s", code, errs)
	}
}

func TestUTF16DocWithOddBytesExitsTwo(t *testing.T) {
	d, s := setup(t, "")
	if err := os.WriteFile(d, []byte{0xFF, 0xFE, 'a'}, 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, errs := run(d, s)
	if code != 2 || !strings.Contains(errs, d+": not UTF-16 text (odd number of bytes)") {
		t.Fatalf("code %d, err:\n%s", code, errs)
	}
}

func TestControlAndBidiCharactersPrintAsEscapes(t *testing.T) {
	// A page from the web holds ESC [ 2 J, which clears the screen, and
	// U+202E, which shows the rest of the line right to left in a viewer
	// that applies bidi.
	served := "<html><body><p>The filter \x1b[2J must be \u202erinsed after every run.</p></body></html>"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(served))
	}))
	defer srv.Close()
	dir := t.TempDir()
	d := filepath.Join(dir, "notes.md")
	if err := os.WriteFile(d, []byte("\"The filter \x1b[2J must be rinsed after every run\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(dir, "pages")
	u := srv.URL + "/filter"
	code, out, errOut := run("--cache-dir", cache, d, u)
	if code != 1 || strings.ContainsAny(out, "\x1b\u202e") {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}
	for _, want := range []string{
		"  quote:  The filter \\x1b[2J must be rinsed after every run\n",
		"  source: The filter \\x1b[2J must be \\u202erinsed after every run.\n",
		"  change: \"rinsed\" -> \"\\u202erinsed\"\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("no %q in:\n%s", want, out)
		}
	}
	// The JSON report keeps the exact text.
	_, out, _ = run("--json", "--cache-dir", cache, d, u)
	var v struct {
		Quotes []struct {
			Passage string `json:"passage"`
		} `json:"quotes"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil || len(v.Quotes) != 1 {
		t.Fatalf("bad JSON: %v\n%s", err, out)
	}
	if want := "The filter \x1b[2J must be \u202erinsed after every run."; v.Quotes[0].Passage != want {
		t.Fatalf("passage %q, want %q", v.Quotes[0].Passage, want)
	}
}

func TestAUTF8ByteOrderMarkIsNotPartOfTheText(t *testing.T) {
	// The mark sat before the opening ', so that ' did not open a quote, and
	// the run found 0 quotes and exited 0.
	dir := t.TempDir()
	d := filepath.Join(dir, "notes.md")
	s := filepath.Join(dir, "lag.txt")
	if err := os.WriteFile(d, []byte("\xEF\xBB\xBF'stores and return values' is what it says.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s, []byte("\xEF\xBB\xBFIt stores and return values only.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run(d, s)
	if code != 0 || !strings.Contains(out, "notes.md:1: verbatim in "+s+": \"stores and return values\"") {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}
}

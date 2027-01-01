// Package cli holds the quotelint command-line interface.
package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jkanie/quotelint/internal/extract"
	"github.com/jkanie/quotelint/internal/match"
	"github.com/jkanie/quotelint/internal/source"
)

// Stdin is where a DOC of - is read from. Tests set it.
var Stdin io.Reader = os.Stdin

// Version is the program version.
const Version = "0.1.0"

const usage = `Usage: quotelint [OPTIONS] DOC SOURCE...
       quotelint [OPTIONS] -s SOURCE [-s SOURCE]... DOC...

Check every quoted passage in each DOC against the SOURCE files.
A quoted passage sits between double or single quotation marks. A
quote inside a quote is checked as well as the quote around it.
A DOC is a Markdown or text file, or a folder of them (.md, .markdown,
.txt, .text). A SOURCE is a text file, an HTML file (.html, .htm) that
is turned into text first, or a folder of such files. Folders are read
recursively, skipping names that start with a dot. A SOURCE that starts
with http:// or https:// is a web page: it is fetched once into the
cache, and later runs read it from there, offline.
Files are read as UTF-8 text, or as UTF-16 when they start with a
UTF-16 byte-order mark (as Notepad and Windows PowerShell 5.1 save them).

With no -s, the 1st path is the DOC and the rest are SOURCEs. A DOC
of - is read from standard input and named - in the report (or as
--stdin-name gives), before the other DOCs.

Options:
  -s, --source PATH  Add a SOURCE file or folder (repeatable). Every
                     other path is then a DOC.
  --min-words N      Check only quotes of N or more words (default 3).
  --max-words N      Check only quotes of N or fewer words, such as to
                     leave out long passages (default: no limit).
  --refresh          Fetch every web page SOURCE again, then update the
                     cache.
  --cache-dir DIR    Keep fetched pages in DIR (default:
                     QUOTELINT_CACHE_DIR if set, else quotelint in the
                     user cache folder).
  --fold-quotes      Treat curly and straight quotation marks as equal.
  --fold-dashes      Treat hyphens, en dashes, em dashes, minus signs as
                     equal.
  --ignore-case      Treat upper and lower case as equal.
  --skip FILE        Skip the quotes that FILE lists, each with a reason
                     (see the README). They count as skipped.
  --stdin-name NAME  Name the DOC - (standard input) NAME in the report,
                     such as the file an editor pipes in. A SOURCE file of
                     that name is left out, as a DOC file is.
  --exclude GLOB     Skip each file or folder in a DOC or SOURCE folder
                     whose name matches GLOB, such as drafts or *.bak.md
                     (repeatable).
  --problems-only    List only quotes that differ or are not found. The
                     summary still counts every quote.
  --summary          Print only the summary line (--json and --quiet
                     win).
  --fail-on WHAT     Which quotes make the exit status 1: any (the
                     default, a quote that differs or is not found) or
                     not-found (only a quote that is not found).
  --json             Print a JSON object instead of text.
  -q, --quiet        Print nothing on stdout (wins over --json). The exit
                     status gives the result. Messages on stderr stay.
  -h, --help         Print this help.
  -V, --version      Print the version.

Exit status: 0 when every quote is verbatim or skipped, 1 when any
quote differs or is not found (with --fail-on not-found, only when 1 is
not found), 2 on an error.
`

type config struct {
	docs     []string
	sources  []string
	minWords int
	maxWords int
	failOn   string
	fold     bool
	foldCase bool
	foldDash bool
	json     bool
	quiet    bool
	problems bool
	summary  bool
	skip     string
	exclude  []string
	stdinAs  string
	refresh  bool
	cacheDir string
}

var errHelp = errors.New("help")
var errVersion = errors.New("version")

func parse(args []string) (config, error) {
	c := config{minWords: 3, failOn: "any"}
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			pos = append(pos, args[i+1:]...)
			i = len(args)
		case a == "-h" || a == "--help":
			return c, errHelp
		case a == "-V" || a == "--version":
			return c, errVersion
		case a == "--json":
			c.json = true
		case a == "-q" || a == "--quiet":
			c.quiet = true
		case a == "--fold-quotes":
			c.fold = true
		case a == "--fold-dashes":
			c.foldDash = true
		case a == "--ignore-case":
			c.foldCase = true
		case a == "--problems-only":
			c.problems = true
		case a == "--summary":
			c.summary = true
		case a == "--refresh":
			c.refresh = true
		case a == "--cache-dir" || strings.HasPrefix(a, "--cache-dir="):
			v, ok := strings.CutPrefix(a, "--cache-dir=")
			if !ok {
				if i+1 >= len(args) {
					return c, errors.New("--cache-dir needs a folder")
				}
				i++
				v = args[i]
			}
			if v == "" {
				return c, errors.New("--cache-dir needs a folder")
			}
			c.cacheDir = v
		case a == "--stdin-name" || strings.HasPrefix(a, "--stdin-name="):
			v, ok := strings.CutPrefix(a, "--stdin-name=")
			if !ok {
				if i+1 >= len(args) {
					return c, errors.New("--stdin-name needs a name")
				}
				i++
				v = args[i]
			}
			if v == "" || v == "-" {
				return c, errors.New("--stdin-name needs a name other than -")
			}
			c.stdinAs = v
		case a == "--skip" || strings.HasPrefix(a, "--skip="):
			v, ok := strings.CutPrefix(a, "--skip=")
			if !ok {
				if i+1 >= len(args) {
					return c, errors.New("--skip needs a file")
				}
				i++
				v = args[i]
			}
			if v == "" {
				return c, errors.New("--skip needs a file")
			}
			c.skip = v
		case a == "--exclude" || strings.HasPrefix(a, "--exclude="):
			v, ok := strings.CutPrefix(a, "--exclude=")
			if !ok {
				if i+1 >= len(args) {
					return c, errors.New("--exclude needs a pattern")
				}
				i++
				v = args[i]
			}
			if err := source.ValidPattern(v); err != nil {
				return c, fmt.Errorf("--exclude: %v", err)
			}
			c.exclude = append(c.exclude, v)
		case a == "-s" || a == "--source" || strings.HasPrefix(a, "--source="):
			v, ok := strings.CutPrefix(a, "--source=")
			if !ok {
				if i+1 >= len(args) {
					return c, fmt.Errorf("%s needs a path", a)
				}
				i++
				v = args[i]
			}
			c.sources = append(c.sources, v)
		case a == "--min-words" || strings.HasPrefix(a, "--min-words="):
			v, ok := strings.CutPrefix(a, "--min-words=")
			if !ok {
				if i+1 >= len(args) {
					return c, errors.New("--min-words needs a number")
				}
				i++
				v = args[i]
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return c, fmt.Errorf("--min-words needs a whole number of 1 or more, got %q", v)
			}
			c.minWords = n
		case a == "--max-words" || strings.HasPrefix(a, "--max-words="):
			v, ok := strings.CutPrefix(a, "--max-words=")
			if !ok {
				if i+1 >= len(args) {
					return c, errors.New("--max-words needs a number")
				}
				i++
				v = args[i]
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return c, fmt.Errorf("--max-words needs a whole number of 1 or more, got %q", v)
			}
			c.maxWords = n
		case a == "--fail-on" || strings.HasPrefix(a, "--fail-on="):
			v, ok := strings.CutPrefix(a, "--fail-on=")
			if !ok {
				if i+1 >= len(args) {
					return c, errors.New("--fail-on needs any or not-found")
				}
				i++
				v = args[i]
			}
			if v != "any" && v != "not-found" {
				return c, fmt.Errorf("--fail-on needs any or not-found, got %q", v)
			}
			c.failOn = v
		case strings.HasPrefix(a, "-") && a != "-":
			return c, unknownOption(a)
		default:
			pos = append(pos, a)
		}
	}
	if c.maxWords > 0 && c.maxWords < c.minWords {
		return c, fmt.Errorf("--max-words %d is below --min-words %d, so no quote could be checked", c.maxWords, c.minWords)
	}
	if len(c.sources) > 0 {
		if len(pos) == 0 {
			return c, errors.New("need at least 1 DOC")
		}
		c.docs = pos
		return c, nil
	}
	if len(pos) < 2 {
		return c, errors.New("need a DOC and at least 1 SOURCE")
	}
	c.docs, c.sources = pos[:1], pos[1:]
	return c, nil
}

type jsonChange struct {
	Quote  string `json:"quote"`
	Source string `json:"source"`
}

type jsonQuote struct {
	Changes  []jsonChange `json:"changes"`
	Distance int          `json:"distance"`
	Doc      string       `json:"doc"`
	Line     int          `json:"line"`
	Passage  string       `json:"passage"`
	Quote    string       `json:"quote"`
	Reason   string       `json:"reason,omitempty"`
	Source   string       `json:"source"`
	Status   string       `json:"status"`
}

// skipped is the status of a quote that the --skip file lists.
const skipped = "skipped"

type summary struct {
	Differs  int `json:"differs"`
	Docs     int `json:"docs"`
	NotFound int `json:"not_found"`
	Quotes   int `json:"quotes"`
	Skipped  int `json:"skipped"`
	Verbatim int `json:"verbatim"`
}

// loadSkips reads a --skip file. Each line holds what to skip, a tab, then
// the reason. What to skip is either DOC:LINE, as the report writes it, or
// the quote's text with its white space run together. Blank lines and lines
// that start with # are left out.
// The keys also come back in file order, so that unused ones can be named in
// that order.
func loadSkips(path string) (map[string]string, []string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	text, err := source.Text(b)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %v", path, err)
	}
	skips := map[string]string{}
	var order []string
	for n, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, reason, ok := strings.Cut(line, "\t")
		key = match.Normalize(key, match.Options{})
		reason = strings.TrimSpace(reason)
		if !ok || key == "" || reason == "" {
			return nil, nil, fmt.Errorf("%s:%d: needs what to skip, a tab, then a reason", path, n+1)
		}
		if _, seen := skips[key]; !seen {
			order = append(order, key)
		}
		skips[key] = reason
	}
	return skips, order, nil
}

// jsonPage records where a web page SOURCE came from in this run.
type jsonPage struct {
	FetchedAt string `json:"fetched_at"`
	FinalURL  string `json:"final_url"`
	FromCache bool   `json:"from_cache"`
	URL       string `json:"url"`
}

type report struct {
	Docs  []string   `json:"docs"`
	Match bool       `json:"match"`
	Pages []jsonPage `json:"pages,omitempty"`
	// Version names the quotelint that wrote the report, such that a saved
	// report can be told apart from 1 written by a later release.
	Version string `json:"quotelint_version"`
	// unusedSkips are the --skip entries that matched no quote, in file order.
	unusedSkips []string
	Quotes      []jsonQuote `json:"quotes"`
	Sources     []string    `json:"sources"`
	Summary     summary     `json:"summary"`
}

// Run runs quotelint with args (without the program name) and returns
// the exit status.
func Run(args []string, stdout, stderr io.Writer) int {
	c, err := parse(args)
	switch {
	case errors.Is(err, errHelp):
		fmt.Fprint(stdout, usage)
		return 0
	case errors.Is(err, errVersion):
		fmt.Fprintln(stdout, "quotelint", Version)
		return 0
	case err != nil:
		fmt.Fprintf(stderr, "quotelint: %s\nTry quotelint --help.\n", printable(err.Error()))
		return 2
	}
	r, err := check(c)
	if err != nil {
		fmt.Fprintf(stderr, "quotelint: %s\n", printable(err.Error()))
		return 2
	}
	// A skip entry that matches nothing is most often stale: the quote was
	// fixed, or the line moved. It is named on stderr and changes nothing else.
	for _, key := range r.unusedSkips {
		fmt.Fprintf(stderr, "quotelint: %s: no quote matches the skip entry \"%s\"\n", c.skip, key)
	}
	if c.quiet {
		// Nothing on stdout: the exit status (0 or 1) is the answer.
	} else if c.json {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(r); err != nil {
			fmt.Fprintf(stderr, "quotelint: %v\n", err)
			return 2
		}
	} else if c.summary {
		writeSummary(stdout, r.Summary)
	} else {
		writeText(stdout, r)
	}
	// With --fail-on not-found, a quote that differs is still reported but leaves the exit status at 0.
	if r.Match || (c.failOn == "not-found" && r.Summary.NotFound == 0) {
		return 0
	}
	return 1
}

func check(c config) (report, error) {
	// A DOC of - is standard input. It goes 1st, and the rest are expanded as paths.
	var docs, docPaths []string
	for _, d := range c.docs {
		switch {
		case d != "-":
			docPaths = append(docPaths, d)
		case len(docs) > 0:
			return report{}, errors.New("a DOC of - (standard input) can be given only once")
		default:
			docs = append(docs, "-")
		}
	}
	// fromStdin marks docs[0] as standard input. With --stdin-name it is reported under that name.
	fromStdin := len(docs) > 0
	if c.stdinAs != "" {
		if !fromStdin {
			return report{}, errors.New("--stdin-name needs a DOC of - (standard input)")
		}
		docs[0] = c.stdinAs
	}
	if len(docPaths) > 0 {
		more, err := source.ExpandSkipping(docPaths, source.DocExts, c.exclude)
		if err != nil {
			return report{}, err
		}
		docs = append(docs, more...)
	}
	var err error
	var paths, urls []string
	for _, s := range c.sources {
		if s == "-" {
			return report{}, errors.New("a SOURCE cannot be - (standard input), only a DOC can")
		}
		if source.IsURL(s) {
			urls = append(urls, s)
		} else {
			paths = append(paths, s)
		}
	}
	var srcs []string
	if len(paths) > 0 {
		srcs, err = source.ExpandSkipping(paths, source.SourceExts, c.exclude)
		if err != nil {
			return report{}, err
		}
		fileDocs := docs
		if fromStdin && c.stdinAs == "" {
			fileDocs = docs[1:]
		}
		srcs = source.Without(srcs, fileDocs)
	}
	if len(srcs) == 0 && len(urls) == 0 {
		return report{}, errors.New("no SOURCE left once the DOCs are left out")
	}
	opt := match.Options{FoldQuotes: c.fold, FoldCase: c.foldCase, FoldDashes: c.foldDash}
	var texts []match.Text
	for _, p := range srcs {
		s, err := source.Load(p)
		if err != nil {
			return report{}, err
		}
		texts = append(texts, match.Prepare(s.Name, s.Text, opt))
	}
	var skips map[string]string
	var skipOrder []string
	if c.skip != "" {
		if skips, skipOrder, err = loadSkips(c.skip); err != nil {
			return report{}, err
		}
	}
	r := report{Docs: docs, Quotes: []jsonQuote{}, Version: Version}
	used := map[string]bool{}
	if len(urls) > 0 {
		// --cache-dir wins over QUOTELINT_CACHE_DIR, which wins over the user cache folder. An empty
		// variable counts as unset.
		dir := c.cacheDir
		if dir == "" {
			dir = os.Getenv("QUOTELINT_CACHE_DIR")
		}
		if dir == "" {
			if dir, err = source.DefaultCacheDir(); err != nil {
				return report{}, err
			}
		}
		cache := source.Cache{Dir: dir, Refresh: c.refresh}
		seen := map[string]bool{}
		for _, u := range urls {
			if seen[u] {
				continue
			}
			seen[u] = true
			p, fetched, err := cache.Get(u)
			if err != nil {
				return report{}, err
			}
			s, err := source.LoadPage(p)
			if err != nil {
				return report{}, err
			}
			texts = append(texts, match.Prepare(s.Name, s.Text, opt))
			srcs = append(srcs, u)
			r.Pages = append(r.Pages, jsonPage{
				FetchedAt: p.FetchedAt.Format(time.RFC3339),
				FinalURL:  p.FinalURL,
				FromCache: !fetched,
				URL:       u,
			})
		}
	}
	r.Sources = srcs
	for i, d := range docs {
		var b []byte
		if i == 0 && fromStdin {
			b, err = io.ReadAll(Stdin)
		} else {
			b, err = os.ReadFile(d)
		}
		if err != nil {
			return report{}, err
		}
		text, err := source.Text(b)
		if err != nil {
			return report{}, fmt.Errorf("%s: %v", d, err)
		}
		for _, q := range extract.Quotes(text, extract.Options{MinWords: c.minWords, MaxWords: c.maxWords}) {
			r.Summary.Quotes++
			key := fmt.Sprintf("%s:%d", d, q.Line)
			reason, ok := skips[key]
			if !ok {
				key = match.Normalize(q.Text, match.Options{})
				reason, ok = skips[key]
			}
			if ok {
				used[key] = true
			}
			if ok {
				r.Summary.Skipped++
				if !c.problems {
					r.Quotes = append(r.Quotes, jsonQuote{
						Changes: []jsonChange{}, Doc: d, Line: q.Line, Quote: q.Text,
						Reason: reason, Status: skipped,
					})
				}
				continue
			}
			res := match.Check(q.Text, texts, opt)
			jq := jsonQuote{
				Changes:  []jsonChange{},
				Distance: res.Distance,
				Doc:      d,
				Line:     q.Line,
				Passage:  res.Passage,
				Quote:    q.Text,
				Source:   res.Source,
				Status:   res.Status,
			}
			for _, ch := range res.Changes {
				jq.Changes = append(jq.Changes, jsonChange(ch))
			}
			if !c.problems || res.Status != match.Verbatim {
				r.Quotes = append(r.Quotes, jq)
			}
			switch res.Status {
			case match.Verbatim:
				r.Summary.Verbatim++
			case match.Differs:
				r.Summary.Differs++
			default:
				r.Summary.NotFound++
			}
		}
	}
	r.Summary.Docs = len(docs)
	for _, key := range skipOrder {
		if !used[key] {
			r.unusedSkips = append(r.unusedSkips, key)
		}
	}
	r.Match = r.Summary.Differs == 0 && r.Summary.NotFound == 0
	return r, nil
}

func writeText(w io.Writer, r report) {
	for _, q := range r.Quotes {
		head := fmt.Sprintf("%s:%d: ", printable(q.Doc), q.Line)
		switch q.Status {
		case match.Verbatim:
			fmt.Fprintf(w, "%sverbatim in %s: %s\n", head, printable(q.Source), preview(q.Quote))
		case skipped:
			fmt.Fprintf(w, "%sskipped (%s): %s\n", head, q.Reason, preview(q.Quote))
		case match.Differs:
			edits := "edits"
			if q.Distance == 1 {
				edits = "edit"
			}
			fmt.Fprintf(w, "%sdiffers from %s (%d word %s)\n", head, printable(q.Source), q.Distance, edits)
			fmt.Fprintf(w, "  quote:  %s\n", printable(match.Normalize(q.Quote, match.Options{})))
			fmt.Fprintf(w, "  source: %s\n", printable(q.Passage))
			for _, ch := range q.Changes {
				fmt.Fprintf(w, "  change: %s -> %s\n", show(ch.Quote), show(ch.Source))
			}
		default:
			fmt.Fprintf(w, "%snot found in any source: %s\n", head, preview(q.Quote))
		}
	}
	for _, p := range r.Pages {
		how := "fetched"
		if p.FromCache {
			how = "from the cache, fetched"
		}
		fmt.Fprintf(w, "page: %s (%s %s)\n", printable(p.URL), how, p.FetchedAt)
	}
	writeSummary(w, r.Summary)
}

// writeSummary writes the last line of the text report.
func writeSummary(w io.Writer, s summary) {
	fmt.Fprintf(w, "summary: %s, %s, %d verbatim, %d differs, %d not found",
		count(s.Docs, "doc"), count(s.Quotes, "quote"), s.Verbatim, s.Differs, s.NotFound)
	if s.Skipped > 0 {
		fmt.Fprintf(w, ", %d skipped", s.Skipped)
	}
	fmt.Fprintln(w)
}

// count writes n and word, with an s on word unless n is 1.
func count(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// show quotes a changed run, or names a missing one.
func show(s string) string {
	if s == "" {
		return "(nothing)"
	}
	return strconv.Quote(s)
}

// printable gives s with each control character (category Cc, such as ESC,
// which starts a terminal escape sequence) and each of the 12 directional
// formatting characters of Unicode Standard Annex #9 (such as U+202E,
// which shows the rest of the line right to left) written as a Go escape,
// the way the change lines write them: \x1b, \u202e. A source page from
// the web then cannot clear or recolour the terminal or reorder a line of
// the report. The JSON report keeps the exact text.
func printable(s string) string {
	if !strings.ContainsFunc(s, hidden) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if hidden(r) {
			q := strconv.QuoteRune(r)
			b.WriteString(q[1 : len(q)-1])
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func hidden(r rune) bool {
	switch {
	case unicode.Is(unicode.Cc, r):
		return true
	case r == 0x061C, r == 0x200E, r == 0x200F:
		return true
	case r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
		return true
	}
	return false
}

// preview gives the 1st 60 characters of a quote on 1 line.
func preview(q string) string {
	q = match.Normalize(q, match.Options{})
	r := []rune(q)
	if len(r) > 60 {
		return strconv.Quote(string(r[:60]) + "...")
	}
	return strconv.Quote(q)
}

// longOptions are the long options parse knows, for the "did you mean" hint.
var longOptions = []string{
	"--cache-dir", "--exclude", "--fail-on", "--fold-dashes", "--fold-quotes", "--help", "--ignore-case",
	"--json", "--max-words", "--min-words", "--problems-only", "--quiet", "--refresh", "--skip",
	"--source", "--stdin-name", "--summary", "--version",
}

// unknownOption names an option parse does not know. When 1 long option is within 2 edits of
// it (a typo such as --sorce or --min-word), the error suggests that option.
func unknownOption(a string) error {
	name, _, _ := strings.Cut(a, "=")
	best, bestDist, ties := "", 3, 0
	for _, o := range longOptions {
		switch d := editDistance(name, o); {
		case d < bestDist:
			best, bestDist, ties = o, d, 1
		case d == bestDist:
			ties++
		}
	}
	if best != "" && ties == 1 && strings.HasPrefix(name, "--") {
		return fmt.Errorf("unknown option %s (did you mean %s?)", a, best)
	}
	return fmt.Errorf("unknown option %s", a)
}

// editDistance is the Levenshtein distance: the fewest 1-character inserts, deletes, changes
// that turn a into b.
func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

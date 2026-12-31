package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	markTopicDir = "@@SUBJECT-TOPIC-DIR "
	markTopics   = "@@SUBJECT-TOPICS"
	markHeadOK   = "@@SUBJECT-README "
)

// overview is what a library says about itself: its index README and topics.
type overview struct {
	ReadmePath string
	Title      string
	Scope      string
	TopicDir   string
	Topics     []string
}

const overviewScript = `if [ -f index/README.md ]; then r=index/README.md; elif [ -f README.md ]; then r=README.md; else r=; fi
if [ -n "$r" ]; then echo "` + markHeadOK + `$r"; head -c 6000 "$r"; echo; fi
if [ -d index/topics ]; then t=index/topics; elif [ -d index ]; then t=index; else t=.; fi
echo "` + markTopicDir + `$t"
echo "` + markTopics + `"
ls -1p "$t" | grep -v '^README.md$' | grep -v '^\.' | head -n 201`

func readOverview(l location) (overview, error) {
	res, err := l.run(overviewScript)
	if err != nil {
		return overview{}, err
	}
	if res.Code != 0 {
		return overview{}, fmt.Errorf("could not read the library (exit %d): %s", res.Code, firstLine(res.Stderr))
	}
	var ov overview
	var readme []string
	section := ""
	sc := bufio.NewScanner(bytes.NewReader(res.Stdout))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, markHeadOK):
			ov.ReadmePath, section = strings.TrimPrefix(line, markHeadOK), "readme"
		case strings.HasPrefix(line, markTopicDir):
			ov.TopicDir, section = strings.TrimPrefix(line, markTopicDir), ""
		case line == markTopics:
			section = "topics"
		case section == "readme":
			readme = append(readme, line)
		case section == "topics" && line != "":
			ov.Topics = append(ov.Topics, line)
		}
	}
	if ov.ReadmePath == "" {
		return ov, errors.New("no index/README.md or README.md found; this does not look like a subject library")
	}
	ov.Title, ov.Scope = summarize(readme)
	return ov, nil
}

func summarize(lines []string) (title, scope string) {
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if title == "" && strings.HasPrefix(t, "#") {
			title = strings.TrimSpace(strings.TrimLeft(t, "#"))
			continue
		}
		if title != "" && t != "" && !strings.HasPrefix(t, "#") && !strings.HasPrefix(t, "|") && !strings.HasPrefix(t, "-") {
			scope = t
			_ = i
			break
		}
	}
	return title, clip(scope, 240)
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

func firstLine(b []byte) string {
	s := strings.TrimSpace(string(b))
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if s == "" {
		return "no detail"
	}
	return s
}

// hit is one matching line in the library.
type hit struct {
	File      string `toon:"file"`
	Line      int    `toon:"line"`
	Score     int    `toon:"terms"`
	Text      string `toon:"text"`
	Citations []string
}

var citationRE = regexp.MustCompile("`([^`\\s]+\\.[A-Za-z0-9]+):L?(\\d+)(?:-L?(\\d+))?`")

func citationsIn(text string) []string {
	var out []string
	for _, m := range citationRE.FindAllStringSubmatch(text, -1) {
		c := m[1] + ":" + m[2]
		if m[3] != "" {
			c += "-" + m[3]
		}
		out = append(out, c)
	}
	return out
}

const grepCap = 4000

// search greps the index (scope "index"), the evidence outside the index
// ("evidence") or both, in place, and ranks lines by how many query terms
// they contain.
func search(l location, terms []string, scope string) ([]hit, bool, error) {
	var args []string
	for _, t := range terms {
		args = append(args, "-e", shellQuote(t))
	}
	pattern := strings.Join(args, " ")
	var scripts []string
	if scope == "index" || scope == "all" {
		scripts = append(scripts, "if [ -d index ]; then grep -rnIiF --exclude-dir=.?* "+pattern+" -- index; fi")
	}
	if scope == "evidence" || scope == "all" {
		scripts = append(scripts, "grep -rnIiF --exclude-dir=.git --exclude-dir=index --exclude-dir=node_modules "+pattern+" -- .")
	}
	script := "{ " + strings.Join(scripts, "; ") + "; } | head -n " + strconv.Itoa(grepCap+1)
	res, err := l.run(script)
	if err != nil {
		return nil, false, err
	}
	if res.Code > 1 && len(res.Stdout) == 0 {
		return nil, false, fmt.Errorf("search failed (exit %d): %s", res.Code, firstLine(res.Stderr))
	}
	var hits []hit
	truncated := false
	sc := bufio.NewScanner(bytes.NewReader(res.Stdout))
	sc.Buffer(make([]byte, 1<<20), 4<<20)
	n := 0
	for sc.Scan() {
		n++
		if n > grepCap {
			truncated = true
			break
		}
		file, rest, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		num, text, ok := strings.Cut(rest, ":")
		ln, err := strconv.Atoi(num)
		if !ok || err != nil {
			continue
		}
		file = strings.TrimPrefix(file, "./")
		lower := strings.ToLower(text + " " + file)
		score := 0
		for _, t := range terms {
			if strings.Contains(lower, strings.ToLower(t)) {
				score++
			}
		}
		hits = append(hits, hit{File: file, Line: ln, Score: score, Text: text, Citations: citationsIn(text)})
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return len(hits[i].Citations) > len(hits[j].Citations)
	})
	return hits, truncated, nil
}

// ref is a library-relative file reference with an optional line range.
type ref struct {
	Path       string
	Start, End int
}

func parseRef(s string) (ref, error) {
	r := ref{Path: s}
	if i := strings.LastIndexByte(s, ':'); i > 0 {
		lines := strings.TrimPrefix(s[i+1:], "L")
		a, b, hasRange := strings.Cut(lines, "-")
		start, err := strconv.Atoi(a)
		if err == nil {
			r.Path, r.Start, r.End = s[:i], start, start
			if hasRange {
				end, err := strconv.Atoi(strings.TrimPrefix(b, "L"))
				if err != nil || end < start {
					return ref{}, fmt.Errorf("line range in %q must look like PATH:START-END", s)
				}
				r.End = end
			}
		}
	}
	clean := path.Clean(r.Path)
	if strings.HasPrefix(r.Path, "/") || clean == ".." || strings.HasPrefix(clean, "../") {
		return ref{}, fmt.Errorf("%q is outside the library; give a path relative to the library root", s)
	}
	r.Path = clean
	return r, nil
}

const maxShowLines = 120

type shown struct {
	Kind    string // file or directory
	Total   int
	Start   int
	End     int
	Lines   []string
	Clipped bool
}

func show(l location, r ref) (shown, error) {
	p := shellQuote(r.Path)
	start, end := r.Start, r.End
	if start == 0 {
		start, end = 1, maxShowLines
	}
	if end-start+1 > maxShowLines {
		end = start + maxShowLines - 1
	}
	script := fmt.Sprintf(`if [ -d %[1]s ]; then echo dir; ls -1p %[1]s | head -n 300; elif [ -f %[1]s ]; then echo file; wc -l < %[1]s; sed -n '%[2]d,%[3]dp' %[1]s; else echo missing; exit 3; fi`, p, start, end)
	res, err := l.run(script)
	if err != nil {
		return shown{}, err
	}
	if res.Code == 3 {
		return shown{}, fmt.Errorf("%s does not exist in this library", r.Path)
	}
	if res.Code != 0 {
		return shown{}, fmt.Errorf("could not read %s (exit %d): %s", r.Path, res.Code, firstLine(res.Stderr))
	}
	lines := strings.Split(strings.TrimRight(string(res.Stdout), "\n"), "\n")
	out := shown{Kind: lines[0]}
	if out.Kind == "dir" {
		out.Lines = lines[1:]
		return out, nil
	}
	if len(lines) < 2 {
		return shown{}, errors.New("incomplete result while reading the file")
	}
	out.Total, _ = strconv.Atoi(strings.TrimSpace(lines[1]))
	out.Lines = lines[2:]
	if len(out.Lines) == 1 && out.Lines[0] == "" && out.Total == 0 {
		out.Lines = nil
	}
	out.Start = start
	out.End = start + len(out.Lines) - 1
	out.Clipped = r.End > out.End || (r.Start == 0 && out.Total > out.End)
	if r.Start > out.Total+1 && out.Total > 0 {
		return shown{}, fmt.Errorf("%s has %d lines; line %d is past the end", r.Path, out.Total, r.Start)
	}
	return out, nil
}

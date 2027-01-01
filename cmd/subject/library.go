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
	markTopicDir  = "@@SUBJECT-TOPIC-DIR "
	markTopics    = "@@SUBJECT-TOPICS"
	markHeadOK    = "@@SUBJECT-README "
	markIndex     = "@@SUBJECT-INDEX "
	markRoute     = "@@SUBJECT-ROUTE "
	markRouteNote = "@@SUBJECT-ROUTE-NOTE "
)

type indexTopic struct {
	Name string `toon:"name"`
	Path string `toon:"path"`
}

type indexRoot struct {
	Root       string       `toon:"root"`
	Title      string       `toon:"title"`
	Topics     []indexTopic `toon:"topics,omitempty"`
	TopicsNote string       `toon:"topics_note,omitempty"`
}

var derivedIndexRE = regexp.MustCompile(`^indexes/[a-zA-Z0-9_-]+$`)
var routePathRE = regexp.MustCompile(`^routes/([a-zA-Z0-9_-]+/)*[a-zA-Z0-9_-]+\.md$`)

// overview is what a library says about itself: its index README and topics.
type overview struct {
	ReadmePath string
	Title      string
	Scope      string
	TopicDir   string
	Topics     []string
	Indexes    []indexRoot
}

const overviewScript = `if [ -f index/README.md ]; then r=index/README.md; elif [ -f README.md ]; then r=README.md; else r=; fi
if [ -n "$r" ]; then echo "` + markHeadOK + `$r"; head -c 6000 "$r"; echo; fi
if [ -d index/topics ]; then t=index/topics; elif [ -d index ]; then t=index; else t=.; fi
echo "` + markTopicDir + `$t"
echo "` + markTopics + `"
if [ -n "$r" ]; then ls -1p "$t" | grep -v '^README.md$' | grep -v '^\.' | head -n 201; fi
if [ -d indexes ] && [ ! -L indexes ]; then
  for d in indexes/*; do
    case "${d#indexes/}" in ''|*[!a-zA-Z0-9_-]*) continue;; esac
    [ ! -L "$d" ] && [ -f "$d/README.md" ] && [ ! -L "$d/README.md" ] || continue
    if ! preview=$(head -c 6000 "$d/README.md" && printf .); then
      printf '` + markIndex + `%s\t\n' "$d"
      printf '` + markRouteNote + `%s\n' 'could not read the index README for topic discovery'
      continue
    fi
    preview=${preview%.}
    title=$(printf '%s' "$preview" | awk '/^#[[:space:]]/{sub(/^#[[:space:]]+/, ""); print; exit}')
    printf '` + markIndex + `%s\t%s\n' "$d" "$title"
    [ "$preview_routes" = true ] || continue
    if [ "$(printf '%s' "$preview" | wc -c)" -ge 6000 ]; then
      printf '` + markRouteNote + `%s\n' 'route discovery scanned the first 6000 bytes of the index README'
    fi
    root=$(cd -P "$d" && pwd -P) || continue
    printf '%s' "$preview" | awk '{
      while (match($0, /\[[^][]+\]\((\.\/)?routes\/([a-zA-Z0-9_-]+\/)*[a-zA-Z0-9_-]+\.md\)/)) {
        link=substr($0, RSTART+1, RLENGTH-2)
        $0=substr($0, RSTART+RLENGTH)
        sep=index(link, "](")
        route=substr(link, sep+2)
        sub(/^\.\//, "", route)
        label=substr(link, 1, sep-1)
        gsub(/[[:space:]]+/, " ", label)
        if (!seen[route]++) printf "%s\t%s\n", route, label
      }
    }' | while IFS="$(printf '\t')" read -r route label; do
      target="$d/$route"
      [ -f "$target" ] && [ ! -L "$target" ] || continue
      parent=$(cd -P "${target%/*}" 2>/dev/null && pwd -P) || continue
      case "$parent" in "$root/routes"|"$root/routes/"*)
        printf '` + markRoute + `%s\t%s\n' "$route" "$label";;
      esac
    done
  done
fi`

func readOverview(l location, previewRoutes bool) (overview, error) {
	res, err := l.run("preview_routes=" + strconv.FormatBool(previewRoutes) + "\n" + overviewScript)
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
		case strings.HasPrefix(line, markIndex):
			root, title, _ := strings.Cut(strings.TrimPrefix(line, markIndex), "\t")
			section = ""
			if derivedIndexRE.MatchString(root) {
				ov.Indexes = append(ov.Indexes, indexRoot{Root: root, Title: clip(title, 160)})
				section = "index"
			}
		case section == "index" && strings.HasPrefix(line, markRoute):
			idx := &ov.Indexes[len(ov.Indexes)-1]
			route, label, _ := strings.Cut(strings.TrimPrefix(line, markRoute), "\t")
			if routePathRE.MatchString(route) && strings.TrimSpace(label) != "" {
				idx.Topics = append(idx.Topics, indexTopic{Name: clip(label, 160), Path: path.Join(idx.Root, route)})
			}
		case section == "index" && strings.HasPrefix(line, markRouteNote):
			ov.Indexes[len(ov.Indexes)-1].TopicsNote = strings.TrimPrefix(line, markRouteNote)
		case section == "readme":
			readme = append(readme, line)
		case section == "topics" && line != "":
			ov.Topics = append(ov.Topics, line)
		}
	}
	if err := sc.Err(); err != nil {
		return ov, fmt.Errorf("could not read the library map: %w", err)
	}
	if ov.ReadmePath == "" && len(ov.Indexes) == 0 {
		return ov, errors.New("no index/README.md, README.md, or indexes/NAME/README.md found")
	}
	ov.Title, ov.Scope = summarize(readme)
	for i := range ov.Indexes {
		idx := &ov.Indexes[i]
		if len(idx.Topics) > topicPreview {
			note := fmt.Sprintf("showing %d of %d routes found. Open this index's README for more", topicPreview, len(idx.Topics))
			if idx.TopicsNote != "" {
				note = idx.TopicsNote + ". " + note
			}
			idx.TopicsNote = note
			idx.Topics = idx.Topics[:topicPreview]
		}
	}
	if len(ov.Indexes) > 0 {
		if ov.ReadmePath == "index/README.md" {
			ov.Indexes = append([]indexRoot{{Root: "index", Title: ov.Title}}, ov.Indexes...)
		}
		if ov.Title == "" {
			ov.Title = fmt.Sprintf("%d selectable indexes", len(ov.Indexes))
		}
	}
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

var citationRE = regexp.MustCompile("`[^`\\s]+\\.[A-Za-z0-9]+:L?[0-9]+(?:-L?[0-9]+)?`|[-A-Za-z0-9_./$]+\\.[A-Za-z0-9]+:L[0-9]+(?:-L?[0-9]+)?")

func citationsIn(text string) []string {
	var out []string
	for _, m := range citationRE.FindAllStringIndex(text, -1) {
		raw := text[m[0]:m[1]]
		if !strings.HasPrefix(raw, "`") {
			if m[0] > 0 && !strings.ContainsRune(" \t\r\n([{<\"'", rune(text[m[0]-1])) {
				continue
			}
			if m[1] < len(text) && !strings.ContainsRune(" \t\r\n.,;!?)]}>\"'", rune(text[m[1]])) {
				continue
			}
		}
		r, err := parseRef(strings.Trim(raw, "`"))
		if err != nil || r.Start == 0 || strings.Contains(r.Path, ":") {
			continue
		}
		c := r.Path + ":" + strconv.Itoa(r.Start)
		if r.End != r.Start {
			c += "-" + strconv.Itoa(r.End)
		}
		out = append(out, c)
	}
	return out
}

const grepCap = 4000

// search greps the index (scope "index"), the evidence outside the index
// ("evidence") or both, in place, and ranks lines by how many query terms
// they contain.
func search(l location, terms []string, scope, index string, flatIndex bool) ([]hit, bool, error) {
	var args []string
	for _, t := range terms {
		args = append(args, "-e", shellQuote(t))
	}
	pattern := strings.Join(args, " ")
	var scripts []string
	findMatches := ` -name '.?*' -prune -o -type f -exec grep -nIiFH ` + pattern + " -- {} +"
	if flatIndex {
		scripts = append(scripts, `set --
for file in README.md topics.md; do
  if [ -f "$file" ]; then set -- "$@" "$file"; fi
done
if [ -d topics ]; then set -- "$@" topics; fi
if [ "$#" -gt 0 ]; then find "$@"`+findMatches+"; fi")
	} else if scope == "index" || scope == "all" {
		root := shellQuote(index)
		parent := shellQuote(path.Dir(index))
		scripts = append(scripts, "if [ -d "+root+" ] && [ ! -L "+root+" ] && [ ! -L "+parent+" ]; then find "+root+findMatches+"; fi")
	}
	if scope == "evidence" || scope == "all" {
		scripts = append(scripts, "grep -rnIiF --exclude-dir=.git --exclude-dir=index --exclude-dir=indexes --exclude-dir=node_modules "+pattern+" -- .")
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
			if start < 1 {
				return ref{}, fmt.Errorf("line numbers in %q start at 1", s)
			}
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
	Path    string
	Total   int
	Start   int
	End     int
	Lines   []string
	Clipped bool
}

func show(l location, r ref) (shown, error) {
	start, end := r.Start, r.End
	if start == 0 {
		start, end = 1, maxShowLines
	}
	if end-start+1 > maxShowLines {
		end = start + maxShowLines - 1
	}
	// Prefer the path as cited. The Rex index can omit the library/ prefix
	// from corpus paths. Resolve either spelling inside the same root.
	script := fmt.Sprintf(`p=%s
root=$(pwd -P) || exit 2
check_path() {
  parent=.
  case "$1" in */*) parent="./${1%%/*}";; esac
  dir=$(cd -P "$parent" 2>/dev/null && pwd -P) || return 1
  case "$dir" in "$root"|"${root%%/}"/*) ;; *) exit 4;; esac
  if [ -L "./$1" ]; then exit 4; fi
}
check_path "$p"
if [ ! -e "./$p" ]; then
  case "$p" in library|library/*) ;; *) p="library/$p"; check_path "$p";; esac
fi
printf '%%s\n' "$p"
if [ -d "./$p" ]; then
  echo dir; ls -1p "./$p" | head -n 300
elif [ -f "./$p" ]; then
  echo file; wc -l < "./$p" && sed -n '%d,%dp' "./$p"
else
  exit 3
fi`, shellQuote(r.Path), start, end)
	res, err := l.run(script)
	if err != nil {
		return shown{}, err
	}
	if res.Code == 3 {
		return shown{}, fmt.Errorf("%s does not exist in this library", r.Path)
	}
	if res.Code == 4 {
		return shown{}, fmt.Errorf("%s uses a symbolic link outside the library or in the final path component", r.Path)
	}
	if res.Code != 0 {
		return shown{}, fmt.Errorf("could not read %s (exit %d): %s", r.Path, res.Code, firstLine(res.Stderr))
	}
	lines := strings.Split(strings.TrimSuffix(string(res.Stdout), "\n"), "\n")
	if len(lines) < 2 {
		return shown{}, errors.New("incomplete result while reading the path")
	}
	out := shown{Path: lines[0], Kind: lines[1]}
	if out.Kind == "dir" {
		out.Lines = lines[2:]
		return out, nil
	}
	if out.Kind != "file" || len(lines) < 3 {
		return shown{}, errors.New("incomplete result while reading the file")
	}
	out.Total, _ = strconv.Atoi(strings.TrimSpace(lines[2]))
	out.Lines = lines[3:]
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

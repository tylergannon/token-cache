// Command subject lets people and agents find and use separately managed,
// named subject libraries: local folders or folders on another machine
// reached through Rex. Libraries are never copied or mounted to read them.
package main

import (
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/toon-format/toon-go"
)

var reserved = map[string]bool{"add": true, "list": true, "use": true, "unuse": true, "help": true}

type exitError struct {
	code int
	msg  string
	next []string
}

func (e *exitError) Error() string { return e.msg }

func usageErr(msg string, next ...string) error { return &exitError{code: 2, msg: msg, next: next} }
func failErr(msg string, next ...string) error  { return &exitError{code: 1, msg: msg, next: next} }

func main() {
	os.Exit(run(os.Stdout, os.Args[1:]))
}

func run(out io.Writer, args []string) int {
	data, err := dispatch(args)
	if err != nil {
		e, ok := err.(*exitError)
		if !ok {
			e = &exitError{code: 1, msg: err.Error()}
		}
		if len(e.next) == 0 {
			e.next = []string{"subject  # see libraries and next actions", "subject --help"}
		}
		write(out, errorView{Error: e.msg, Next: nx(e.next...)})
		return e.code
	}
	return write(out, data)
}

func write(out io.Writer, v any) int {
	b, err := toon.Marshal(v)
	if err != nil {
		fmt.Fprintln(out, "error: could not encode the response")
		return 1
	}
	fmt.Fprintln(out, strings.TrimRight(string(b), "\n"))
	return 0
}

type errorView struct {
	Error string `toon:"error"`
	Next  []step `toon:"next"`
}

const helpText = `subject: find and use named subject libraries (local, or on another machine via Rex)
usage:
  subject                         libraries for this project (or all), topics and next actions
  subject list                    every library in your collection
  subject NAME                    a library's map: scope, topics, index
  subject NAME search WORDS...    search in place [--index INDEX_ROOT] [--in index|evidence|all] [--limit N]
  subject NAME show PATH[:L1-L2]  read original evidence by library-relative path or citation
  subject add NAME LOCATION       register an existing library folder (absolute path or rex://HOST/abs/path)
  subject use NAME                associate a library with this project (writes .subjective.json)
  subject unuse NAME              drop the association (the library itself is untouched)`

type helpView struct {
	Help string `toon:"help"`
}

// flags separates --name value options from positional words and rejects
// anything it does not know.
func flags(args []string, known map[string]bool) (map[string]string, []string, error) {
	vals := map[string]string{}
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			pos = append(pos, a)
			continue
		}
		name, val, hasVal := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if !known[name] {
			opts := []string{}
			for k := range known {
				opts = append(opts, "--"+k)
			}
			hint := "this command takes no options"
			sort.Strings(opts)
			if len(opts) > 0 {
				hint = "known options: " + strings.Join(opts, ", ")
			}
			return nil, nil, usageErr(fmt.Sprintf("unknown option %s; %s (use -- before words that start with '-')", a, hint))
		}
		if !hasVal {
			if i+1 >= len(args) {
				return nil, nil, usageErr("option --" + name + " needs a value")
			}
			i++
			val = args[i]
		}
		vals[name] = val
	}
	return vals, pos, nil
}

func dispatch(args []string) (any, error) {
	for _, a := range args {
		if a == "--" {
			break
		}
		if a == "-h" || a == "--help" {
			return helpView{Help: helpText}, nil
		}
	}
	reg, err := loadRegistry()
	if err != nil {
		return nil, failErr(err.Error())
	}
	if len(args) == 0 {
		return home(reg)
	}
	switch args[0] {
	case "help":
		return helpView{Help: helpText}, nil
	case "list":
		if _, pos, err := flags(args[1:], nil); err != nil {
			return nil, err
		} else if len(pos) > 0 {
			return nil, usageErr("list takes no arguments", "subject list")
		}
		return listAll(reg)
	case "add":
		_, pos, err := flags(args[1:], nil)
		if err != nil {
			return nil, err
		}
		if len(pos) != 2 {
			return nil, usageErr("add needs a NAME and a LOCATION", "subject add NAME /absolute/path/to/library", "subject add NAME rex://HOST/absolute/path/to/library")
		}
		return addLibrary(reg, pos[0], pos[1])
	case "use", "unuse":
		_, pos, err := flags(args[1:], nil)
		if err != nil {
			return nil, err
		}
		if len(pos) != 1 {
			return nil, usageErr(args[0]+" needs one library NAME", "subject list  # library names")
		}
		return associate(reg, args[0] == "use", pos[0])
	}
	if strings.HasPrefix(args[0], "-") {
		return nil, usageErr("unknown option "+args[0], "subject --help")
	}
	entry, ok := reg.find(args[0])
	if !ok {
		return nil, unknownLibrary(reg, args[0])
	}
	loc, err := parseLocation(entry.Location)
	if err != nil {
		return nil, failErr(err.Error())
	}
	rest := args[1:]
	if len(rest) == 0 {
		return libraryMap(entry, loc)
	}
	switch rest[0] {
	case "search":
		vals, pos, err := flags(rest[1:], map[string]bool{"in": true, "limit": true, "index": true})
		if err != nil {
			return nil, err
		}
		return searchView(entry, loc, pos, vals)
	case "show":
		_, pos, err := flags(rest[1:], nil)
		if err != nil {
			return nil, err
		}
		if len(pos) != 1 {
			return nil, usageErr("show needs one PATH or citation such as docs/guide.md:10-30", "subject "+entry.Name+"  # topics and index")
		}
		return showView(entry, loc, pos[0])
	}
	return nil, usageErr(fmt.Sprintf("unknown action %q for library %s", rest[0], entry.Name),
		"subject "+entry.Name+" search WORDS...", "subject "+entry.Name+" show PATH[:LINES]")
}

func unknownLibrary(reg *registry, name string) error {
	names := []string{}
	for _, e := range reg.Libraries {
		names = append(names, e.Name)
	}
	if len(names) == 0 {
		return usageErr(fmt.Sprintf("no library named %q; your collection is empty", name),
			"subject add NAME /absolute/path/to/library")
	}
	return usageErr(fmt.Sprintf("no library named %q; available: %s", name, strings.Join(names, ", ")), "subject list")
}

// ----- views -----

type libraryRow struct {
	Name   string `toon:"name"`
	Where  string `toon:"where"`
	Topics string `toon:"topics"`
	Title  string `toon:"title"`
}

type summaryResult struct {
	entry libraryEntry
	ov    overview
	err   error
}

func summarizeAll(entries []libraryEntry) []summaryResult {
	out := make([]summaryResult, len(entries))
	var wg sync.WaitGroup
	for i, e := range entries {
		wg.Add(1)
		go func(i int, e libraryEntry) {
			defer wg.Done()
			out[i].entry = e
			loc, err := parseLocation(e.Location)
			if err != nil {
				out[i].err = err
				return
			}
			out[i].ov, out[i].err = readOverview(loc, true)
		}(i, e)
	}
	wg.Wait()
	return out
}

func row(s summaryResult) libraryRow {
	loc, _ := parseLocation(s.entry.Location)
	r := libraryRow{Name: s.entry.Name, Where: loc.where()}
	if s.err != nil {
		r.Topics = "?"
		r.Title = "UNAVAILABLE: " + clip(s.err.Error(), 160)
		return r
	}
	r.Topics = strconv.Itoa(len(s.ov.Topics))
	if len(s.ov.Indexes) > 0 {
		count := len(s.ov.Topics)
		for _, idx := range s.ov.Indexes {
			count += len(idx.Topics)
		}
		r.Topics = fmt.Sprintf("%d in preview", count)
	}
	r.Title = clip(s.ov.Title, 100)
	return r
}

type listView struct {
	Libraries []libraryRow `toon:"libraries"`
	Note      string       `toon:"note,omitempty"`
	Next      []step       `toon:"next"`
}

func listAll(reg *registry) (any, error) {
	if len(reg.Libraries) == 0 {
		return emptyView(), nil
	}
	v := listView{Next: nx("subject NAME  # open a library's map and search options", "subject use NAME  # associate with this project")}
	for _, s := range summarizeAll(reg.Libraries) {
		v.Libraries = append(v.Libraries, row(s))
	}
	return v, nil
}

type emptyHome struct {
	Libraries int    `toon:"libraries"`
	Note      string `toon:"note"`
	Next      []step `toon:"next"`
}

func emptyView() emptyHome {
	return emptyHome{
		Note: "your subject collection is empty; register an existing library folder with a README or named indexes",
		Next: nx("subject add NAME /absolute/path/to/library", "subject add NAME rex://HOST/absolute/path/to/library  # a library on another machine"),
	}
}

type projectLibrary struct {
	Name    string      `toon:"name"`
	Where   string      `toon:"where"`
	Title   string      `toon:"title"`
	Topics  []string    `toon:"topics,omitempty"`
	More    int         `toon:"more_topics,omitempty"`
	Error   string      `toon:"error,omitempty"`
	Indexes []indexRoot `toon:"indexes,omitempty"`
}

type projectHome struct {
	Project    string           `toon:"project"`
	Associated []projectLibrary `toon:"associated"`
	Other      string           `toon:"other_libraries"`
	Next       []step           `toon:"next"`
}

type plainHome struct {
	Project   string       `toon:"project"`
	Libraries []libraryRow `toon:"libraries"`
	Next      []step       `toon:"next"`
}

const topicPreview = 8

func home(reg *registry) (any, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, failErr(err.Error())
	}
	proj, err := findProject(cwd)
	if err != nil {
		return nil, failErr(err.Error())
	}
	if len(reg.Libraries) == 0 {
		return emptyView(), nil
	}
	if proj == nil || len(proj.Libraries) == 0 {
		v := plainHome{Project: "none associated here; every library below is available"}
		summaries := summarizeAll(reg.Libraries)
		for _, s := range summaries {
			v.Libraries = append(v.Libraries, row(s))
		}
		first := reg.Libraries[0].Name
		searchHint := "subject " + first + " search WORDS..."
		if len(summaries[0].ov.Indexes) > 0 {
			searchHint = "subject " + first + " search --index INDEX_ROOT WORDS..."
		}
		v.Next = nx("subject "+first+"  # open a library's map", searchHint, "subject use "+first+"  # associate with this project")
		return v, nil
	}
	var mine []libraryEntry
	var missing []string
	for _, n := range proj.Libraries {
		if e, ok := reg.find(n); ok {
			mine = append(mine, e)
		} else {
			missing = append(missing, n)
		}
	}
	v := projectHome{Project: proj.Root + "/" + projectFile}
	for _, s := range summarizeAll(mine) {
		loc, _ := parseLocation(s.entry.Location)
		pl := projectLibrary{Name: s.entry.Name, Where: loc.where()}
		if s.err != nil {
			pl.Error = clip(s.err.Error(), 200)
		} else {
			pl.Title = clip(s.ov.Title, 100)
			pl.Indexes = s.ov.Indexes
			pl.Topics = s.ov.Topics
			if len(pl.Topics) > topicPreview {
				pl.More = len(pl.Topics) - topicPreview
				pl.Topics = pl.Topics[:topicPreview]
			}
			if pl.Topics == nil {
				pl.Topics = []string{}
			}
			if len(pl.Indexes) > 0 {
				v.Next = append(v.Next, nx("subject "+pl.Name+" show TOPIC_PATH  # open a listed topic path",
					"subject "+pl.Name+" search --index INDEX_ROOT WORDS...  # search a selected index")...)
			} else {
				v.Next = append(v.Next, nx("subject "+pl.Name+"  # full map and index", "subject "+pl.Name+" search WORDS...")...)
			}
		}
		v.Associated = append(v.Associated, pl)
	}
	for _, n := range missing {
		v.Associated = append(v.Associated, projectLibrary{Name: n, Topics: []string{}, Error: "not in your collection; register it with subject add " + n + " LOCATION, or subject unuse " + n})
	}
	others := len(reg.Libraries) - len(mine)
	v.Other = fmt.Sprintf("%d more in your collection (subject list)", others)
	v.Next = append(v.Next, nx("subject list  # every library", "subject use NAME | subject unuse NAME")...)
	return v, nil
}

func addLibrary(reg *registry, name, raw string) (any, error) {
	loc, err := parseLocation(raw)
	if err != nil {
		return nil, usageErr(err.Error())
	}
	ov, err := readOverview(loc, false)
	if err != nil {
		return nil, failErr("not registered: "+err.Error(), "subject add "+name+" LOCATION  # check the location, then retry")
	}
	e, err := reg.add(strings.ToLower(name), loc.Raw)
	if err != nil {
		return nil, usageErr(err.Error(), "subject list")
	}
	return struct {
		Added    string `toon:"added"`
		Location string `toon:"location"`
		Title    string `toon:"title"`
		Topics   int    `toon:"topics"`
		Note     string `toon:"note"`
		Next     []step `toon:"next"`
	}{e.Name, e.Location, ov.Title, len(ov.Topics), "registered in place; nothing was copied",
		nx("subject "+e.Name, "subject use "+e.Name+"  # associate with this project")}, nil
}

func associate(reg *registry, use bool, name string) (any, error) {
	e, ok := reg.find(name)
	if !ok && use {
		return nil, unknownLibrary(reg, name)
	}
	if ok {
		name = e.Name
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil, failErr(err.Error())
	}
	proj, err := projectRootFor(cwd)
	if err != nil {
		return nil, failErr(err.Error())
	}
	changed := false
	if use && !proj.has(name) {
		proj.Libraries = append(proj.Libraries, name)
		changed = true
	}
	if !use {
		kept := []string{}
		for _, n := range proj.Libraries {
			if strings.EqualFold(n, name) {
				changed = true
				continue
			}
			kept = append(kept, n)
		}
		if !changed {
			return nil, usageErr(fmt.Sprintf("%s is not associated with %s", name, proj.Root), "subject  # associated libraries")
		}
		proj.Libraries = kept
	}
	if changed {
		if err := proj.save(); err != nil {
			return nil, failErr(err.Error())
		}
	}
	state := "associated"
	if !use {
		state = "no longer associated; the library is unchanged and still in your collection"
	} else if !changed {
		state = "already associated"
	}
	return struct {
		Library    string   `toon:"library"`
		State      string   `toon:"state"`
		Project    string   `toon:"project"`
		Associated []string `toon:"associated"`
		Next       []step   `toon:"next"`
	}{name, state, proj.Root + "/" + projectFile, proj.Libraries, nx("subject  # this project's libraries")}, nil
}

type mapView struct {
	Library    string      `toon:"library"`
	Location   string      `toon:"location"`
	Title      string      `toon:"title"`
	Scope      string      `toon:"scope"`
	Index      string      `toon:"index,omitempty"`
	Indexes    []indexRoot `toon:"indexes,omitempty"`
	TopicDir   string      `toon:"topic_dir,omitempty"`
	Topics     []string    `toon:"topics,omitempty"`
	Truncation string      `toon:"truncation,omitempty"`
	Project    string      `toon:"this_project"`
	Next       []step      `toon:"next"`
}

func libraryMap(e libraryEntry, loc location) (any, error) {
	ov, err := readOverview(loc, true)
	if err != nil {
		return nil, failErr(e.Name+" is unavailable: "+err.Error(), "subject list")
	}
	v := mapView{Library: e.Name, Location: e.Location, Title: ov.Title, Scope: ov.Scope, Index: ov.ReadmePath, TopicDir: ov.TopicDir, Topics: ov.Topics}
	if v.Topics == nil {
		v.Topics = []string{}
	}
	if len(v.Topics) > 200 {
		v.Topics = v.Topics[:200]
		v.Truncation = "showing the first 200 topics; subject " + e.Name + " show " + ov.TopicDir + " lists them all"
	}
	v.Project = "not associated (subject use " + e.Name + ")"
	if cwd, err := os.Getwd(); err == nil {
		if p, _ := findProject(cwd); p != nil && p.has(e.Name) {
			v.Project = "associated via " + p.Root + "/" + projectFile
		}
	}
	if len(ov.Indexes) > 0 {
		v.Indexes = ov.Indexes
		if ov.ReadmePath == "" {
			v.TopicDir = ""
		}
		v.Next = nx("subject "+e.Name+" show TOPIC_PATH  # open a listed topic path",
			"subject "+e.Name+" show INDEX_ROOT/README.md  # open an index from the list",
			"subject "+e.Name+" search --index INDEX_ROOT WORDS...  # search the selected index")
		return v, nil
	}
	first := ov.TopicDir
	if len(ov.Topics) > 0 {
		first = strings.TrimPrefix(ov.TopicDir+"/"+ov.Topics[0], "./")
	}
	v.Next = nx(
		"subject "+e.Name+" search WORDS...  # index first; --in evidence|all for source files",
		"subject "+e.Name+" show "+ov.ReadmePath+"  # read the index",
		"subject "+e.Name+" show "+first,
	)
	return v, nil
}

type resultRow struct {
	Ref   string `toon:"ref"`
	Terms int    `toon:"terms"`
	Text  string `toon:"text"`
	Cites string `toon:"cites"`
}

type lineRow struct {
	N    int    `toon:"n"`
	Text string `toon:"text"`
}

type evidenceView struct {
	Ref   string    `toon:"ref"`
	Lines []lineRow `toon:"lines"`
	Note  string    `toon:"note,omitempty"`
}

type searchResult struct {
	Library  string        `toon:"library"`
	Query    string        `toon:"query"`
	In       string        `toon:"in"`
	Index    string        `toon:"index,omitempty"`
	Matches  string        `toon:"matches"`
	Results  []resultRow   `toon:"results"`
	Evidence *evidenceView `toon:"top_evidence,omitempty"`
	Next     []step        `toon:"next"`
}

func searchView(e libraryEntry, loc location, words []string, vals map[string]string) (any, error) {
	scope := vals["in"]
	if scope == "" {
		scope = "index"
	}
	if scope != "index" && scope != "evidence" && scope != "all" {
		return nil, usageErr("--in must be index, evidence or all", "subject "+e.Name+" search --in all WORDS...")
	}
	limit := 8
	if s, ok := vals["limit"]; ok {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 100 {
			return nil, usageErr("--limit must be a number from 1 to 100")
		}
		limit = n
	}
	var terms []string
	for _, w := range words {
		for _, t := range strings.Fields(w) {
			if len([]rune(t)) >= 2 {
				terms = append(terms, t)
			}
		}
	}
	if len(terms) == 0 {
		return nil, usageErr("search needs at least one word of two or more characters", "subject "+e.Name+" search recovery ownership")
	}
	index, hasIndex := vals["index"]
	if hasIndex && scope == "evidence" {
		return nil, usageErr("--index applies to index or all searches", "subject "+e.Name+"  # list the index roots")
	}
	flatIndex := false
	if scope != "evidence" {
		ov, err := readOverview(loc, false)
		if err != nil {
			return nil, failErr(e.Name+": "+err.Error(), "subject "+e.Name)
		}
		roots := []string{"index"}
		if len(ov.Indexes) > 0 {
			roots = nil
			for _, choice := range ov.Indexes {
				roots = append(roots, choice.Root)
			}
		}
		if hasIndex || len(ov.Indexes) > 0 {
			message := fmt.Sprintf("unknown index %q", index)
			if !hasIndex {
				message = "choose an index with --index"
			}
			if !slices.Contains(roots, index) {
				return nil, usageErr(message+": "+strings.Join(roots, ", "),
					"subject "+e.Name+"  # list the index roots and titles",
					"subject "+e.Name+" search --index INDEX_ROOT WORDS...")
			}
		} else {
			index = "index"
		}
		flatIndex = scope == "index" && len(ov.Indexes) == 0 && ov.ReadmePath == "README.md" && ov.TopicDir == "."
	}
	hits, truncated, err := search(loc, terms, scope, index, flatIndex)
	if err != nil {
		return nil, failErr(e.Name+": "+err.Error(), "subject "+e.Name)
	}
	v := searchResult{Library: e.Name, Query: strings.Join(terms, " "), In: scope, Results: []resultRow{}}
	if hasIndex {
		v.Index = index
	}
	total := strconv.Itoa(len(hits))
	if truncated {
		total = "more than " + total + " (scan stopped; narrow the words)"
	}
	shownN := limit
	if len(hits) < shownN {
		shownN = len(hits)
	}
	v.Matches = fmt.Sprintf("%s lines matched; showing %d ranked by distinct words matched", total, shownN)
	for _, h := range hits[:shownN] {
		v.Results = append(v.Results, resultRow{Ref: fmt.Sprintf("%s:%d", h.File, h.Line), Terms: h.Score, Text: clip(h.Text, 280), Cites: strings.Join(h.Citations, " ")})
	}
	if len(hits) == 0 {
		v.Next = nx("subject "+e.Name+" search --in evidence "+strings.Join(terms, " ")+"  # search source files directly", "subject "+e.Name+"  # topics, to pick other words")
		if scope == "all" {
			v.Next = nx("subject "+e.Name+"  # topics, to pick other words", "subject list  # other libraries")
		}
		return v, nil
	}
	// Bring back the original evidence for the best cited result.
	for _, h := range hits[:shownN] {
		if len(h.Citations) == 0 {
			continue
		}
		r, err := parseRef(h.Citations[0])
		if err != nil {
			continue
		}
		if r.End-r.Start+1 > 25 {
			r.End = r.Start + 24
		}
		s, err := show(loc, r)
		ev := &evidenceView{Ref: h.Citations[0] + " (cited at " + h.File + ":" + strconv.Itoa(h.Line) + ")"}
		if err != nil {
			ev.Note = "citation could not be opened: " + err.Error()
		} else {
			for i, line := range s.Lines {
				ev.Lines = append(ev.Lines, lineRow{N: s.Start + i, Text: line})
			}
			if s.Clipped {
				ev.Note = "first lines only; subject " + e.Name + " show " + h.Citations[0] + " for more"
			}
		}
		v.Evidence = ev
		break
	}
	top := v.Results[0]
	v.Next = nx("subject " + e.Name + " show " + top.Ref + "  # read around the top result")
	if top.Cites != "" {
		v.Next = append(v.Next, nx("subject "+e.Name+" show "+shellQuote(strings.Fields(top.Cites)[0])+"  # original evidence")...)
	}
	if scope == "index" {
		v.Next = append(v.Next, nx("subject "+e.Name+" search --in evidence "+strings.Join(terms, " ")+"  # search source files directly")...)
	}
	return v, nil
}

type showResult struct {
	Library string    `toon:"library"`
	Path    string    `toon:"path"`
	Lines   string    `toon:"lines"`
	Content []lineRow `toon:"content,omitempty"`
	Entries []string  `toon:"entries,omitempty"`
	Next    []step    `toon:"next"`
}

func showView(e libraryEntry, loc location, raw string) (any, error) {
	r, err := parseRef(raw)
	if err != nil {
		return nil, usageErr(err.Error(), "subject "+e.Name+" show index/README.md")
	}
	s, err := show(loc, r)
	if err != nil {
		return nil, failErr(e.Name+": "+err.Error(), "subject "+e.Name+" show "+parentOf(r.Path), "subject "+e.Name+" search WORDS...")
	}
	v := showResult{Library: e.Name, Path: s.Path}
	if s.Kind == "dir" {
		v.Lines = fmt.Sprintf("directory with %d entries", len(s.Lines))
		v.Entries = s.Lines
		v.Next = nx("subject " + e.Name + " show " + strings.TrimPrefix(s.Path+"/ENTRY", "./"))
		return v, nil
	}
	for i, line := range s.Lines {
		v.Content = append(v.Content, lineRow{N: s.Start + i, Text: line})
	}
	if len(s.Lines) == 0 {
		v.Lines = fmt.Sprintf("none in range; file has %d lines", s.Total)
	} else {
		v.Lines = fmt.Sprintf("%d-%d of %d", s.Start, s.End, s.Total)
	}
	if s.End < s.Total {
		next := fmt.Sprintf("%s:%d-%d", s.Path, s.End+1, min(s.End+maxShowLines, s.Total))
		v.Next = append(v.Next, nx("subject "+e.Name+" show "+shellQuote(next)+"  # continue")...)
	}
	if cites := citationsIn(strings.Join(s.Lines, "\n")); len(cites) > 0 {
		v.Next = append(v.Next, nx("subject "+e.Name+" show "+shellQuote(cites[0])+"  # cited evidence")...)
	}
	searchHint := "subject " + e.Name + "  # library map and search options"
	if parts := strings.SplitN(s.Path, "/", 3); len(parts) == 3 {
		if root := parts[0] + "/" + parts[1]; derivedIndexRE.MatchString(root) {
			searchHint = "subject " + e.Name + " search --index " + root + " WORDS..."
		}
	}
	v.Next = append(v.Next, nx(searchHint)...)
	return v, nil
}

func parentOf(p string) string {
	if i := strings.LastIndexByte(p, '/'); i > 0 {
		return p[:i]
	}
	return "."
}

// step is one suggested next command and, when useful, what it is for.
type step struct {
	Run string `toon:"run"`
	For string `toon:"for"`
}

func nx(cmds ...string) []step {
	out := make([]step, 0, len(cmds))
	for _, c := range cmds {
		run, why, _ := strings.Cut(c, "  # ")
		out = append(out, step{Run: strings.TrimSpace(run), For: why})
	}
	return out
}

package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"example.com/token-cache/internal/cache"
)

func TestReadableViewsKeepEvidenceInContext(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Topics")
	invoke := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if code := run(&out, "token-cache", append([]string{"--root", root}, args...)); code != 0 {
			t.Fatalf("%v exited %d: %s", args, code, &out)
		}
		return out.String()
	}
	requireText := func(output string, snippets ...string) {
		t.Helper()
		for _, snippet := range snippets {
			if !strings.Contains(output, snippet) {
				t.Errorf("missing %q in:\n%s", snippet, output)
			}
		}
	}
	requireText(invoke(), "0 topics", "No topics yet", "topic create Research")
	invoke("topic", "create", "Field Notes")
	invoke("topic", "create", "--parent", "Field Notes", "--", "-Recovery")
	invoke("source", "add", "Field Notes/-Recovery", "--kind", "text", "--title", "-Review", "--note", "Local evidence.")
	invoke("policy", "set", "Field Notes/-Recovery", "--cadence", "Weekly")
	invoke("index", "build", "Field Notes/-Recovery")

	home := invoke()
	requireText(home, "2 topics · 1 source", "\n  Field Notes — 0 sources here · 1 source in subtopics",
		"\n    -Recovery — 1 source here", "Recent evidence in Field Notes/-Recovery", "index follow -- 'Field Notes/-Recovery' -Review")
	if strings.Contains(home, "indexState") || strings.Contains(home, "<topic-id-or-path>") {
		t.Fatalf("home exposed implementation details: %s", home)
	}
	requireText(invoke("source", "list", "Field Notes/-Recovery"), "Refresh cadence Weekly",
		"source view -- 'Field Notes/-Recovery' -Review")
	requireText(invoke("index", "view", "Field Notes/-Recovery"), "1 citation",
		"index follow -- 'Field Notes/-Recovery' -Review")
	requireText(invoke("index", "view", "Field Notes/-Recovery", "--full"), "Browse by source type.", "Saved text")
	requireText(invoke("topic", "list", "--limit", "1"), "1 source in subtopics", "Show all 2 topics")
	requireText(invoke("topic", "list", "--parent", "Field Notes"), "Subtopics of Field Notes", "1 subtopic")
	requireText(invoke("policy", "view", "Field Notes/-Recovery"), "Refresh cadence Weekly", "Metadata only")
	requireText(invoke("source", "add", "Field Notes/-Recovery", "--help"),
		"Examples", "source add --kind text --title 'Field note' --note 'Your note text' 'Field Notes/-Recovery'")

	requireText(invoke("source", "list", "Field Notes/-Recovery", "--fields", "title"), "sources[1]{title}")
	invoke("source", "add", "Field Notes/-Recovery", "--kind", "text", "--title", "Latest", "--note", "New evidence.")
	stale := invoke("index", "view", "Field Notes/-Recovery")
	requireText(stale, "Index needs rebuild", "index build 'Field Notes/-Recovery'")
	if strings.Contains(stale, "index follow") {
		t.Fatal("a stale index should never suggest following a current citation")
	}
}

func TestActionSelectorsFallbackToExactIDs(t *testing.T) {
	topics := []cache.Topic{
		{ID: "root", Name: "Field Notes"},
		{ID: "child", Name: "Session", ParentID: "root"},
		{ID: "other", Name: "Field Notes/Session"},
	}
	if got := executableSelector(topics[1], topics); got != "child" {
		t.Fatalf("conflicting literal path yielded %q, want exact ID", got)
	}
	sources := []cache.Source{{ID: "one", Title: "Shared"}, {ID: "two", Title: "Shared"}}
	if got := executableSource(sources[1], sources); got != "two" {
		t.Fatalf("ambiguous title yielded %q, want exact ID", got)
	}
}

func TestDisplayEscapesControlBytes(t *testing.T) {
	for _, output := range []string{label("demo\x1b[0m"), readableBody("body\x1b[0m\n"), shellArg("term\x1b[0m")} {
		if strings.ContainsRune(output, '\x1b') {
			t.Fatalf("terminal control remained in %q", output)
		}
	}
}

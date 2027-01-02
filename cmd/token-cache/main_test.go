package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/toon-format/toon-go"
)

func TestSubstantiveMainText(t *testing.T) {
	for _, status := range []string{
		"The field ledger is loading.",
		"Please wait. The field ledger is still loading…",
		"Loading the document…\nPlease wait.",
		"Progress: 70% complete.",
	} {
		if substantiveMainText(status) {
			t.Errorf("accepted a loading-only main: %q", status)
		}
	}
	for _, passage := range []string{
		"The field ledger is loading. The current balance is 230 units.",
		"Loading the document requires a stable network connection.",
		"The field ledger is loading a set of corrected totals.",
		"Progress: 70% complete. The remaining work is the quarterly audit.",
	} {
		if !substantiveMainText(passage) {
			t.Errorf("rejected substantive main text: %q", passage)
		}
	}
}

func TestCommandWorkflow(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "Topics")
	call := func(want int, args ...string) result {
		t.Helper()
		var out bytes.Buffer
		argv := append([]string{"--root", root, "--format", "json"}, args...)
		if code := run(&out, "token-cache", argv); code != want {
			t.Fatalf("%v = exit %d, want %d: %s", args, code, want, &out)
		}
		var data result
		if err := json.Unmarshal(out.Bytes(), &data); err != nil {
			t.Fatalf("%v response is not JSON: %v: %s", args, err, &out)
		}
		return data
	}

	if data := call(0); data["count"] != float64(0) || data["message"] == "" {
		t.Fatalf("missing definitive empty state: %v", data)
	}
	call(0, "topic", "create", "Field notes")
	call(0, "topic", "create", "Audio", "--parent", "Field notes")
	topic := "Field notes/Audio"
	file := filepath.Join(base, "local text.txt")
	body := strings.Repeat("évidence ", 150)
	if err := os.WriteFile(file, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	call(0, "source", "add", topic, "--kind", "text", "--title", "A detail",
		"--file", file, "--note", "Annotated by the archive team")
	call(0, "index", "build", topic)
	citation := call(0, "index", "follow", topic, "A detail")["source"].(map[string]any)
	if citation["note"] != "Annotated by the archive team" || citation["textCharacters"] != float64(len([]rune(body))) {
		t.Fatalf("missing source note or truncation disclosure: %v", citation)
	}
	full := call(0, "index", "follow", topic, "A detail", "--full")["source"].(map[string]any)
	if full["text"] != body {
		t.Fatal("full citation must follow the local stored text")
	}
	rejected := call(1, "source", "add", topic, "--kind", "web", "--title", "An article", "--url", "https://127.0.0.1")
	if !strings.Contains(rejected["error"].(string), "public HTTPS") {
		t.Fatalf("out-of-scope web add did not explain its restriction: %v", rejected)
	}
	call(0, "index", "follow", topic, "A detail")
	call(0, "source", "add", topic, "--kind", "video", "--title", "A recording", "--url", "https://example.org", "--timestamp", "01:40")
	call(1, "index", "follow", topic, "A detail")
	call(0, "policy", "set", topic, "--cadence", "Weekly", "--rate-limit", "One a day")
	after := call(0, "policy", "set", topic, "--cadence=")["policy"].(map[string]any)
	if after["cadence"] != "" || after["rateLimit"] != "One a day" {
		t.Fatalf("partial metadata update lost an omitted option: %v", after)
	}
	call(0, "topic", "clone", topic, "--name", "Working copy")
	original := call(0, "topic", "view", topic)["topic"].(map[string]any)
	clone := call(0, "topic", "view", "Working copy")["topic"].(map[string]any)
	if original["id"] == clone["id"] || original["sourceCount"] != clone["sourceCount"] {
		t.Fatalf("unexpected clone: %v", clone)
	}
	destination := filepath.Join(base, "Portable")
	exported := call(0, "topic", "export", topic, destination)
	if exported["topicID"] != original["id"] {
		t.Fatalf("export did not identify the source topic: %v", exported)
	}
	call(1, "topic", "export", topic, destination)
	call(0, "topic", "import", destination, "--name", "Imported")
	call(0, "index", "follow", "Imported", "A detail")
	call(0, "topic", "create", "Audio")
	call(1, "topic", "view", "Audio")
	call(1, "topic", "view", "Missing")
}

func TestLocalOriginalWorkflow(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "topics")
	const topic = "Field originals"
	call := func(want int, args ...string) result {
		t.Helper()
		var out bytes.Buffer
		argv := append([]string{"--root", root, "--format", "json"}, args...)
		if code := run(&out, "token-cache", argv); code != want {
			t.Fatalf("%v = exit %d, want %d: %s", args, code, want, &out)
		}
		var data result
		if err := json.Unmarshal(out.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		return data
	}
	call(0, "topic", "create", topic)

	const filename = "record_[draft]`.HTML"
	const body = "<!doctype html>\r\n<main>Original café</main><script>fetch('/witness')</script>\n"
	selected := filepath.Join(base, filename)
	if err := os.WriteFile(selected, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	add := func(want int, title, path string, extra ...string) result {
		t.Helper()
		return call(want, append([]string{"source", "add", topic, "--kind", "local", "--title", title, "--file", path}, extra...)...)
	}
	add(2, "URL and file", selected, "--url", "https://127.0.0.1/")
	add(2, "Missing file", "")
	link := filepath.Join(base, "link.html")
	if err := os.Symlink(selected, link); err != nil {
		t.Fatal(err)
	}
	add(1, "Symlink", link)
	disguised := filepath.Join(base, "disguised.png")
	if err := os.WriteFile(disguised, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	add(1, "Mismatched content", disguised)

	const title = "<em>Original</em>"
	source := add(0, title, selected)["source"].(map[string]any)
	id := source["id"].(string)
	path := source["file"].(string)
	if source["reference"] != filename || filepath.Base(path) != id+".html.txt" {
		t.Fatalf("wrong provenance or unsafe stored name: %v", source)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != body {
		t.Fatalf("stored bytes changed: %q, %v", data, err)
	}
	call(0, "index", "build", topic)
	indexData := call(0, "index", "view", topic, "--full")["index"].(map[string]any)
	index := indexData["markdown"].(string)
	if indexData["sourceCount"] != float64(1) || !strings.Contains(index, "Stored original") ||
		!strings.Contains(index, filename) || !strings.Contains(index, id+".html.txt") ||
		strings.Contains(index, title) || strings.Contains(index, body) {
		t.Fatalf("unexpected local original index: %s", index)
	}
	citation := call(0, "index", "follow", topic, id)["source"].(map[string]any)
	if citation["file"] != path || citation["reference"] != filename || citation["text"] != nil || citation["image"] != nil {
		t.Fatalf("unexpected local original citation: %v", citation)
	}
	dest := filepath.Join(base, "portable")
	call(0, "topic", "export", topic, dest)
	call(0, "topic", "import", dest, "--name", "Restored")
	restored := call(0, "index", "follow", "Restored", id)["source"].(map[string]any)
	if restored["reference"] != filename || restored["file"] == path {
		t.Fatalf("portable copy lost identity or reused original location: %v", restored)
	}
	if data, err := os.ReadFile(restored["file"].(string)); err != nil || string(data) != body {
		t.Fatalf("restored bytes changed: %q, %v", data, err)
	}
}

func TestAXIOutputAndUsage(t *testing.T) {
	root := filepath.Join(t.TempDir(), "uncreated")
	var out bytes.Buffer
	invoke := func(args ...string) int {
		t.Helper()
		out.Reset()
		return run(&out, "token-cache", append([]string{"--root", root}, args...))
	}
	if code := invoke("source", "add", "topic", "--typo", "--format", "json"); code != 2 {
		t.Fatalf("unknown flag returned %d: %s", code, &out)
	}
	var data result
	if err := json.Unmarshal(out.Bytes(), &data); err != nil || data["validFlags"] == nil || !strings.Contains(data["error"].(string), "--typo") {
		t.Fatalf("structured error with valid flags missing: %v %s", err, &out)
	}
	if code := invoke("source", "add", "topic", "--kind", "web", "--title", "Title", "--url", "https://example.org", "--frame", "./image.jpg"); code != 2 {
		t.Fatalf("inapplicable flag accepted: %s", &out)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("usage validation opened the library: %v", err)
	}
	if code := invoke("source", "add", "--bad", "--help"); code != 0 || !strings.Contains(out.String(), "Video only") {
		t.Fatalf("command help did not run: %s", &out)
	}
	if code := invoke("topic", "create", "Ada, true"); code != 0 {
		t.Fatalf("command failed: %s", &out)
	}
	if code := invoke("topic", "list", "--format", "toon"); code != 0 || !strings.Contains(out.String(), "topics[1]{") {
		t.Fatalf("topic list is not compact tabular TOON: %s", &out)
	}
	if err := toon.Unmarshal(out.Bytes(), &data); err != nil {
		t.Fatalf("TOON codec rejected emitted output: %v: %s", err, &out)
	}
	if code := invoke("policy", "--help"); code != 0 || !strings.Contains(out.String(), "policy set") || strings.Contains(out.String(), "source add") {
		t.Fatalf("group help was out of scope: %s", &out)
	}
	t.Setenv("TOKEN_CACHE_ROOT", root)
	out.Reset()
	if code := run(&out, "token-cache", nil); code != 0 || !strings.Contains(out.String(), "--root "+shellArg(root)) {
		t.Fatalf("next steps dropped the library scope: %s", &out)
	}

	for _, flag := range []string{"--version", "-V", "-v"} {
		out.Reset()
		if code := run(&out, "token-cache", []string{flag}); code != 0 || out.String() != version+"\n" {
			t.Fatalf("bare %s did not yield a bare version: %s", flag, &out)
		}
	}
}

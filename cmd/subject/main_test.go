package main

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseRef(t *testing.T) {
	cases := map[string]ref{
		"a/b.go:L8-L22": {Path: "a/b.go", Start: 8, End: 22},
		"a/b.go:8":      {Path: "a/b.go", Start: 8, End: 8},
		"index/topics":  {Path: "index/topics"},
	}
	for in, want := range cases {
		got, err := parseRef(in)
		if err != nil || got != want {
			t.Errorf("parseRef(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, bad := range []string{"../x", "/etc/passwd", "a/../../x", "a.go:9-3"} {
		if _, err := parseRef(bad); err == nil {
			t.Errorf("parseRef(%q) accepted", bad)
		}
	}
}

func TestCitations(t *testing.T) {
	got := citationsIn("see (`repos/x/recovery.go:L8-L22`) and `a.md:3`; also web/note.txt:L12. Not `plain`, /abs/path.txt:L1, ../outside.txt:L2, https://example.com/file.txt:L12, or bad.txt:L2-L1.")
	if strings.Join(got, " ") != "repos/x/recovery.go:8-22 a.md:3 web/note.txt:12" {
		t.Fatalf("citations = %v", got)
	}
}

func TestLocations(t *testing.T) {
	l, err := parseLocation("rex://bob/srv/fixtures/example-library")
	if err != nil || !l.Rex || l.Host != "bob" || l.Dir != "/srv/fixtures/example-library" {
		t.Fatalf("got %+v %v", l, err)
	}
	if l, err := parseLocation("rex:///srv/lib"); err != nil || l.Host != "" || l.where() != "rex:default-server" {
		t.Fatalf("got %+v %v", l, err)
	}
	if _, err := parseLocation("s3://bucket/x"); err == nil {
		t.Fatal("s3 accepted")
	}
}

func runCLI(t *testing.T, dir string, args ...string) (string, int) {
	t.Helper()
	old, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(old)
	var out bytes.Buffer
	code := run(&out, args)
	return out.String(), code
}

func makeLibrary(t *testing.T, root, title string) string {
	t.Helper()
	lib := filepath.Join(root, title)
	must(t, os.MkdirAll(filepath.Join(lib, "index/topics/alpha"), 0o755))
	must(t, os.MkdirAll(filepath.Join(lib, "library"), 0o755))
	must(t, os.WriteFile(filepath.Join(lib, "index/README.md"), []byte("# "+title+" index\n\nScope of "+title+".\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(lib, "index/topics/alpha/README.md"), []byte("Fencing token claim: `library/src.go:L2-L3`\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(lib, "library/src.go"), []byte("package x\n// claim with fencing\nfunc claim() {}\n"), 0o644))
	return lib
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestJourney(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("SUBJECT_HOME", filepath.Join(tmp, "home"))
	one := makeLibrary(t, tmp, "one")
	makeLibrary(t, tmp, "two")
	projA, projB := filepath.Join(tmp, "a"), filepath.Join(tmp, "b")
	must(t, os.MkdirAll(projA, 0o755))
	must(t, os.MkdirAll(projB, 0o755))

	if out, code := runCLI(t, projA); code != 0 || !strings.Contains(out, "subject add NAME") {
		t.Fatalf("empty home: %d %s", code, out)
	}
	if out, code := runCLI(t, projA, "add", "one", one); code != 0 {
		t.Fatalf("add: %s", out)
	}
	if out, code := runCLI(t, projA, "add", "two", filepath.Join(tmp, "two")); code != 0 {
		t.Fatalf("add: %s", out)
	}
	if out, _ := runCLI(t, projA); !strings.Contains(out, "none associated") || !strings.Contains(out, "two") {
		t.Fatalf("unassociated home should list every library: %s", out)
	}
	runCLI(t, projA, "use", "one")
	runCLI(t, projB, "use", "one")
	runCLI(t, projB, "use", "two")
	outA, _ := runCLI(t, projA)
	if !strings.Contains(outA, "name: one") || strings.Contains(outA, "name: two") || !strings.Contains(outA, "alpha/") {
		t.Fatalf("project A home: %s", outA)
	}
	out, code := runCLI(t, projB, "one", "search", "fencing", "claim")
	if code != 0 || !strings.Contains(out, "library/src.go:2-3") || !strings.Contains(out, "// claim with fencing") {
		t.Fatalf("search with evidence: %d %s", code, out)
	}
	runCLI(t, projB, "unuse", "one")
	if _, err := os.Stat(filepath.Join(one, "index/README.md")); err != nil {
		t.Fatal("unuse touched the library")
	}
	if out, _ := runCLI(t, projA); !strings.Contains(out, "name: one") {
		t.Fatalf("unuse in B changed A: %s", out)
	}
	if out, code := runCLI(t, projA, "one", "search", "--nope", "x"); code != 2 || !strings.Contains(out, "unknown option --nope") {
		t.Fatalf("unknown option: %d %s", code, out)
	}
}

func TestFlatIndexSearchJourney(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("SUBJECT_HOME", filepath.Join(tmp, "home"))
	lib := filepath.Join(tmp, "guide")
	writeFixture(t, lib, "README.md", "# Guide\n\nFreshness overview\n")
	writeFixture(t, lib, "topics.md", "Freshness map\n")
	writeFixture(t, lib, "topics/updates/README.md", "Freshness topic\n")
	writeFixture(t, lib, "library/source.md", "Freshness source\n")
	assertCLI(t, tmp, 0, "added: guide", "add", "guide", lib)

	indexRefs := []string{"README.md:3", "topics.md:1", "topics/updates/README.md:1"}
	for _, opts := range [][]string{nil, {"--in", "index"}, {"--index", "index"}} {
		args := append([]string{"guide", "search", "Freshness"}, opts...)
		out := assertCLI(t, tmp, 0, "results[3]{", args...)
		for _, ref := range indexRefs {
			if strings.Count(out, "\n  \""+ref+"\",") != 1 {
				t.Fatalf("subject %v: expected exactly one result for %s:\n%s", args, ref, out)
			}
		}
	}
	assertCLI(t, tmp, 2, "unknown index", "guide", "search", "--index", ".", "Freshness")
	out := assertCLI(t, tmp, 0, "results[4]{", "guide", "search", "--in", "all", "Freshness")
	for _, ref := range append(indexRefs, "library/source.md:1") {
		if strings.Count(out, "\n  \""+ref+"\",") != 1 {
			t.Fatalf("all search: expected exactly one result for %s:\n%s", ref, out)
		}
	}
}

func TestShowEncodingFailureReturnsFailureStatus(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("SUBJECT_HOME", filepath.Join(tmp, "home"))
	lib := makeLibrary(t, tmp, "evidence")
	var picture bytes.Buffer
	must(t, png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	must(t, os.WriteFile(filepath.Join(lib, "library", "still.png"), picture.Bytes(), 0o600))
	assertCLI(t, tmp, 0, "added: evidence", "add", "evidence", lib)
	assertCLI(t, tmp, 0, "claim with fencing", "evidence", "show", "library/src.go:2")

	out, code := runCLI(t, tmp, "evidence", "show", "library/still.png")
	if code != 1 || out != "error: could not encode the response\n" {
		t.Fatalf("show PNG = exit %d, output %q; want exit 1 and an encoding error", code, out)
	}
}

func TestNativeCitationJourney(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("SUBJECT_HOME", filepath.Join(tmp, "home"))
	lib := makeLibrary(t, tmp, "rex")
	rel := "web/versions/2026-12-31/rex--docs--reference--cli--sha-ae0f77a26640.txt"
	writeFixture(t, lib, "library/"+rel, strings.Repeat("earlier line\n", 3317)+"[AREA]\nPrint the skill that Rex gives agents.\n"+strings.Repeat("another line\n", 10))
	writeFixture(t, lib, "index/topics/interface-reference.md", "Agent skill context: "+rel+":L3318-L3328.\n")
	assertCLI(t, tmp, 0, "added: rex", "add", "rex", lib)
	assertCLI(t, tmp, 0, rel+":3318-3328", "rex", "search", "Agent skill context")
	assertCLI(t, tmp, 0, "Print the skill that Rex gives agents.", "rex", "search", "Agent skill context")
	assertCLI(t, tmp, 0, rel+":3318-3328", "rex", "show", "index/topics/interface-reference.md")
	assertCLI(t, tmp, 0, "path: library/"+rel, "rex", "show", rel+":L3318-L3328")
	writeFixture(t, lib, "library/web/blank-end.txt", "original passage\n\n")
	out := assertCLI(t, tmp, 0, "lines: 1-2 of 2", "rex", "show", "web/blank-end.txt:L1-L2")
	if strings.Contains(out, "continue") {
		t.Fatalf("an evidence range ending with a blank line should not suggest continuing: %s", out)
	}
	writeFixture(t, lib, rel, "root source takes precedence\n")
	assertCLI(t, tmp, 0, "root source takes precedence", "rex", "show", rel+":L1")

	writeFixture(t, tmp, "outside/secret.txt", "outside sentinel\n")
	must(t, os.Symlink(filepath.Join(tmp, "outside"), filepath.Join(lib, "library", "outside")))
	must(t, os.Symlink(filepath.Join(tmp, "outside", "secret.txt"), filepath.Join(lib, "library", "linked.txt")))
	for _, ref := range []string{"outside/secret.txt:L1", "library/linked.txt:L1"} {
		assertCLI(t, tmp, 1, "outside the library", "rex", "show", ref)
	}
	assertCLI(t, tmp, 2, "outside the library", "rex", "show", "../outside/secret.txt:L1")
}

func TestDerivedIndexesJourney(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("SUBJECT_HOME", filepath.Join(tmp, "home"))
	lib := filepath.Join(tmp, "agent-harness")
	writeFixture(t, lib, "indexes/069030/README.md", "# Application evidence index\n")
	writeFixture(t, lib, "indexes/43d4d/README.md", "# Semantic index: Zig JSON and supporting prior art\n")
	writeFixture(t, lib, "indexes/d07/README.md", "# Semantic index\n")
	writeFixture(t, lib, "indexes/069030/topics/checkout.md", "checkout discriminator in a different index\n")
	writeFixture(t, lib, "indexes/d07/topics/swarm.md", "swarm discriminator in a different index\n")
	writeFixture(t, lib, "indexes/43d4d/topics/json.md", "JSON discriminator: web/versions/guide.txt:L2.\n")
	writeFixture(t, lib, "web/versions/guide.txt", "JSON guide\noriginal shared corpus line\n")
	writeFixture(t, lib, "indexes/43d4d/web/versions/guide.txt", "decoy\nwrong index-relative line\n")
	assertCLI(t, tmp, 0, "added: harness", "add", "harness", lib)
	assertCLI(t, tmp, 0, "harness", "list")
	assertCLI(t, tmp, 0, "search --index INDEX_ROOT")
	assertCLI(t, tmp, 0, "associated", "use", "harness")
	assertCLI(t, tmp, 0, "indexes[3]", "harness")
	assertCLI(t, tmp, 0, "indexes/43d4d,", "harness")
	assertCLI(t, tmp, 0, "search --index INDEX_ROOT")
	for _, root := range []string{"indexes/069030", "indexes/43d4d", "indexes/d07"} {
		assertCLI(t, tmp, 0, root, "harness")
	}
	assertCLI(t, tmp, 0, "Zig JSON and supporting prior art", "harness")
	assertCLI(t, tmp, 0, "search --index indexes/43d4d", "harness", "show", "indexes/43d4d/README.md")
	assertCLI(t, tmp, 2, "choose an index", "harness", "search", "discriminator")
	assertCLI(t, tmp, 2, "unknown index", "harness", "search", "--index", "indexes/../web", "discriminator")
	assertCLI(t, tmp, 0, "original shared corpus line", "harness", "search", "--index", "indexes/43d4d", "discriminator")
	out := assertCLI(t, tmp, 0, "indexes/43d4d/topics/json.md:1", "harness", "search", "--index", "indexes/43d4d", "discriminator")
	if strings.Contains(out, "different index") || strings.Contains(out, "wrong index-relative line") {
		t.Fatalf("search escaped the selected index or resolved the citation against it: %s", out)
	}
	assertCLI(t, tmp, 0, "original shared corpus line", "harness", "show", "web/versions/guide.txt:L2")
	assertCLI(t, tmp, 0, "library map and search options", "harness", "show", "web/versions/guide.txt:L2")
}

func writeFixture(t *testing.T, dir, path, content string) {
	t.Helper()
	target := filepath.Join(dir, path)
	must(t, os.MkdirAll(filepath.Dir(target), 0o755))
	must(t, os.WriteFile(target, []byte(content), 0o644))
}

func assertCLI(t *testing.T, dir string, wantCode int, wantText string, args ...string) string {
	t.Helper()
	out, code := runCLI(t, dir, args...)
	if code != wantCode || !strings.Contains(out, wantText) {
		t.Fatalf("subject %v: exit %d, want %d and %q in output:\n%s", args, code, wantCode, wantText, out)
	}
	return out
}

func TestDerivedIndexRoutesOnProjectHome(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("SUBJECT_HOME", filepath.Join(tmp, "home"))
	rex := makeLibrary(t, tmp, "rex")
	harness := filepath.Join(tmp, "harness")
	app := "indexes/069030"
	zig := "indexes/43d4d"
	writeFixture(t, harness, app+"/README.md", "# Application evidence index\n\n"+
		"- [Build schema-specialized JSON decoding in Zig](routes/json/README.md): topic.\n"+
		"- [Design a coding swarm](routes/swarm/README.md).\n"+
		"- [Coordinate a shared checkout](routes/checkout/README.md): topic.\n"+
		"- [Duplicate link](routes/checkout/README.md).\n"+
		"- [Missing destination](routes/missing/README.md).\n"+
		"- [External destination](https://example.invalid/routes/elsewhere/README.md).\n"+
		"- [Escaping destination](routes/../outside/README.md).\n"+
		"- [Symlinked destination](routes/linked/README.md).\n"+
		"- [Source registers](registers/README.md).\n")
	for _, route := range []string{"json", "swarm", "checkout"} {
		writeFixture(t, harness, app+"/routes/"+route+"/README.md", "# "+route+"\n\nOriginal "+route+" notes.\n")
	}
	writeFixture(t, harness, app+"/outside/README.md", "# Outside the routes\n")
	must(t, os.Symlink(filepath.Join(harness, app, "outside"), filepath.Join(harness, app, "routes", "linked")))
	writeFixture(t, harness, zig+"/README.md", "# Separate Zig index\n\nStart with [Design a coding swarm](routes/swarm/README.md).\n")
	writeFixture(t, harness, zig+"/routes/swarm/README.md", "# Another swarm route\n")
	assertCLI(t, tmp, 0, "added: rex", "add", "rex", rex)
	assertCLI(t, tmp, 0, "added: harness", "add", "harness", harness)
	assertCLI(t, tmp, 0, "associated", "use", "rex")
	assertCLI(t, tmp, 0, "associated", "use", "harness")
	out := assertCLI(t, tmp, 0, "Coordinate a shared checkout")
	for _, expected := range []string{
		"name: rex", "alpha/", "name: harness",
		"Application evidence index", "Build schema-specialized JSON decoding in Zig", "Design a coding swarm",
		app + "/routes/checkout/README.md", app + "/routes/swarm/README.md", zig + "/routes/swarm/README.md",
		"subject rex search WORDS...", "subject harness show TOPIC_PATH", "subject harness search --index INDEX_ROOT",
	} {
		if !strings.Contains(out, expected) {
			t.Errorf("project home missing %q:\n%s", expected, out)
		}
	}
	for _, skipped := range []string{"Duplicate link", "Missing destination", "External destination", "Escaping destination", "Symlinked destination", "Source registers"} {
		if strings.Contains(out, skipped) {
			t.Errorf("project home exposed %q as a topic:\n%s", skipped, out)
		}
	}
	assertCLI(t, tmp, 0, "Original checkout notes.", "harness", "show", app+"/routes/checkout/README.md")
	assertCLI(t, tmp, 2, "choose an index", "harness", "search", "checkout")
}

func TestDerivedRoutePreviewLimits(t *testing.T) {
	lib := t.TempDir()
	root := "indexes/long"
	var readme strings.Builder
	readme.WriteString("# Larger index\n\n")
	for i := 1; i <= 10; i++ {
		route := fmt.Sprintf("routes/topic-%d/README.md", i)
		fmt.Fprintf(&readme, "- [Topic %d](%s)\n", i, route)
		writeFixture(t, lib, root+"/"+route, "# Topic\n")
	}
	readme.WriteString(strings.Repeat("filler text\n", 600) + "- [Beyond preview](routes/last/README.md)\n")
	writeFixture(t, lib, root+"/README.md", readme.String())
	writeFixture(t, lib, root+"/routes/last/README.md", "# Beyond preview\n")
	ov, err := readOverview(location{Dir: lib}, true)
	if err != nil || len(ov.Indexes) != 1 {
		t.Fatalf("overview: %+v, %v", ov, err)
	}
	idx := ov.Indexes[0]
	if len(idx.Topics) != topicPreview || idx.Topics[topicPreview-1].Name != "Topic 8" ||
		!strings.Contains(idx.TopicsNote, "first 6000 bytes") || !strings.Contains(idx.TopicsNote, "8 of 10 routes found") {
		t.Fatalf("bounded route preview: %+v", idx)
	}
}

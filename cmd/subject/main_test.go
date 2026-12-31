package main

import (
	"bytes"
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
	got := citationsIn("see (`repos/x/recovery.go:L8-L22`) and `a.md:3`; not `plain`")
	if strings.Join(got, " ") != "repos/x/recovery.go:8-22 a.md:3" {
		t.Fatalf("citations = %v", got)
	}
}

func TestLocations(t *testing.T) {
	l, err := parseLocation("rex://bob/home/tyler/src/rex-token-cache")
	if err != nil || !l.Rex || l.Host != "bob" || l.Dir != "/home/tyler/src/rex-token-cache" {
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

package cache

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPortableTopicLifecycle(t *testing.T) {
	store := New(t.TempDir())
	apply := func(request Request) Snapshot {
		t.Helper()
		result, err := store.Apply(request)
		if err != nil {
			t.Fatalf("%s: %v", request.Action, err)
		}
		return result
	}
	root := apply(Request{Action: "create", Name: "Developer Tools"}).SelectedID
	child := apply(Request{Action: "create", Name: "Terminal Sessions", ParentID: root}).SelectedID
	apply(Request{Action: "metadata", ID: child, Cadence: "Weekly", RateLimit: "4 per hour"})

	notes := filepath.Join(t.TempDir(), "terminals.md")
	if err := os.WriteFile(notes, []byte("Reconnect to a session after closing its window.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	text := apply(Request{Action: "add", ID: child, Title: "Reconnect", Kind: "text", Path: notes}).Sources[0]
	if data, err := os.ReadFile(text.File); err != nil || !strings.Contains(string(data), "Reconnect to a session") {
		t.Fatalf("saved text %q: %v", data, err)
	}
	apply(Request{Action: "add", ID: child, Title: "Setup reference", Kind: "web", Reference: "https://example.org/setup", Note: "Read the session lifecycle section."})

	file, err := os.Create(filepath.Join(t.TempDir(), "frame.png"))
	if err != nil {
		t.Fatal(err)
	}
	frame := image.NewRGBA(image.Rect(0, 0, 2, 2))
	frame.Set(0, 0, color.White)
	if err := png.Encode(file, frame); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	video := apply(Request{
		Action: "add", ID: child, Title: "Reopen a session", Kind: "video",
		Reference: "https://example.org/demo", Timestamp: "02:17", ImagePath: file.Name(),
	}).Sources[2]

	built := apply(Request{Action: "index", ID: child})
	for _, expected := range []string{"## Video moments", "02:17", "../library/" + filepath.Base(video.Image), "https://example.org/setup"} {
		if !strings.Contains(built.Index, expected) {
			t.Fatalf("index missing %q:\n%s", expected, built.Index)
		}
	}
	apply(Request{Action: "add", ID: child, Title: "Further notes", Kind: "text", Note: "Review recovery after quitting."})
	stale := apply(Request{Action: "list", ID: child})
	if !strings.Contains(stale.Index, "out of date") {
		t.Fatal("index did not show stale after source addition")
	}

	clone := apply(Request{Action: "clone", ID: child, Name: "Terminal Sessions Copy"})
	if clone.SelectedID == child || len(clone.Sources) != 4 || clone.Sources[0].File == text.File ||
		!strings.Contains(clone.Index, "# Terminal Sessions Copy") {
		t.Fatalf("unexpected clone: %+v", clone)
	}
	var clonePath string
	for _, topic := range clone.Topics {
		if topic.ID == clone.SelectedID {
			if topic.ParentID != root || topic.Cadence != "Weekly" || topic.RateLimit != "4 per hour" {
				t.Fatalf("clone lost topic metadata: %+v", topic)
			}
			clonePath = topic.Path
		}
	}
	if clonePath == "" {
		t.Fatal("clone folder not found")
	}
	catalogBefore, err := os.ReadFile(filepath.Join(clonePath, catalogName))
	if err != nil {
		t.Fatal(err)
	}
	imported := apply(Request{Action: "import", Path: clonePath})
	if imported.SelectedID == clone.SelectedID || len(imported.Sources) != 4 || imported.Sources[0].File == clone.Sources[0].File {
		t.Fatalf("unexpected import: %+v", imported)
	}
	catalogAfter, err := os.ReadFile(filepath.Join(clonePath, catalogName))
	if err != nil || string(catalogBefore) != string(catalogAfter) {
		t.Fatal("import changed the source folder")
	}
	if strings.Contains(string(catalogAfter), clonePath) {
		t.Fatal("catalog stored absolute library paths")
	}
}

func TestImportRejectsSymlinkWithoutInstallingTopic(t *testing.T) {
	origin := New(t.TempDir())
	created, err := origin.Apply(Request{Action: "create", Name: "Source"})
	if err != nil {
		t.Fatal(err)
	}
	originPath := created.Topics[0].Path
	if err := os.Symlink(filepath.Join(originPath, manifestName), filepath.Join(originPath, "library", "linked.txt")); err != nil {
		t.Fatal(err)
	}

	target := New(t.TempDir())
	if _, err := target.Apply(Request{Action: "import", Path: originPath}); err == nil {
		t.Fatal("expected import to reject a symbolic link")
	}
	entries, err := os.ReadDir(target.root)
	if err != nil || len(entries) != 0 {
		t.Fatalf("failed import left files behind: %v, %v", entries, err)
	}
}

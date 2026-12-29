package cache

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestSharedWriters(t *testing.T) {
	root := t.TempDir()
	initial, err := New(root).Apply(Request{Action: "create", Name: "Concurrent research"})
	if err != nil {
		t.Fatal(err)
	}
	var writers sync.WaitGroup
	for i := range 20 {
		writers.Go(func() {
			_, err := New(root).Apply(Request{
				Action: "add", ID: initial.SelectedID, Kind: "text",
				Title: fmt.Sprintf("Source %d", i), Note: "Stored text.",
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	writers.Wait()
	result, err := New(root).Apply(Request{Action: "list", ID: initial.SelectedID})
	if err != nil || len(result.Sources) != 20 {
		t.Fatalf("sources after concurrent writes = %d, err = %v", len(result.Sources), err)
	}
}

func TestExportAndPartialPolicy(t *testing.T) {
	root := t.TempDir()
	store := New(filepath.Join(root, "library"))
	apply := func(request Request) Snapshot {
		t.Helper()
		result, err := store.Apply(request)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	empty := apply(Request{Action: "list"})
	if len(empty.Topics) != 0 {
		t.Fatal("expected empty library")
	}
	if _, err := os.Stat(store.root); !os.IsNotExist(err) {
		t.Fatalf("empty read created a library: %v", err)
	}

	parent := apply(Request{Action: "create", Name: "Research"}).SelectedID
	id := apply(Request{
		Action: "create", Name: "Views", ParentID: parent,
		Cadence: "Weekly", RateLimit: "2 per minute",
	}).SelectedID
	updated := apply(Request{Action: "metadata", ID: id, RateLimit: "3 per minute", KeepCadence: true})
	unchanged := apply(Request{Action: "metadata", ID: id, RateLimit: "3 per minute", KeepCadence: true})
	if updated.Message == unchanged.Message {
		t.Fatal("expected a different message for a policy no-op")
	}

	apply(Request{Action: "add", ID: id, Kind: "text", Title: "Method", Note: "A saved source."})
	apply(Request{Action: "index", ID: id})
	dest := filepath.Join(root, "portable")
	exported := apply(Request{Action: "export", ID: id, Path: dest})
	canonicalDest, err := filepath.EvalSymlinks(dest)
	if err != nil || exported.ExportPath != canonicalDest {
		t.Fatalf("export path = %q, expected %q, err = %v", exported.ExportPath, canonicalDest, err)
	}
	for _, rejected := range []string{dest, filepath.Join(store.root, "illegal-export")} {
		if _, err := store.Apply(Request{Action: "export", ID: id, Path: rejected}); err == nil {
			t.Fatalf("expected export to %s to fail", rejected)
		}
	}

	imported := apply(Request{Action: "import", Path: dest, Name: "Imported views"})
	if imported.SelectedID == id || len(imported.Sources) != 1 {
		t.Fatalf("expected an independent copy, got %+v", imported)
	}
	for _, topic := range imported.Topics {
		if topic.ID == imported.SelectedID && (topic.ParentID != "" || topic.Cadence != "Weekly" || topic.RateLimit != "3 per minute" || topic.IndexState != "current") {
			t.Fatalf("portable topic has unexpected metadata: %+v", topic)
		}
	}
	saved, err := os.ReadFile(imported.Sources[0].File)
	if err != nil || string(saved) != "A saved source." {
		t.Fatalf("text after import = %q, err = %v", saved, err)
	}
}

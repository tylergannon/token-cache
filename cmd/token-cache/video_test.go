package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"example.com/token-cache/internal/cache"
)

func TestVideoDerivativesRejectMissingStillOnRetrieval(t *testing.T) {
	root := t.TempDir()
	store := cache.New(root)
	apply := func(request cache.Request) cache.Snapshot {
		t.Helper()
		snapshot, err := store.Apply(request)
		if err != nil {
			t.Fatalf("%s: %v", request.Action, err)
		}
		return snapshot
	}
	command := func(want int, args ...string) result {
		t.Helper()
		var out bytes.Buffer
		argv := append([]string{"--root", root, "--format", "json"}, args...)
		if got := run(&out, "token-cache", argv); got != want {
			t.Fatalf("%v: exit %d, want %d: %s", args, got, want, &out)
		}
		var data result
		if err := json.Unmarshal(out.Bytes(), &data); err != nil {
			t.Fatalf("decode output for %v: %v", args, err)
		}
		return data
	}

	topic := apply(cache.Request{Action: "create", Name: "Video"}).Topics[0]
	original := []byte("\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom")
	input := filepath.Join(t.TempDir(), "movie.mp4")
	if err := os.WriteFile(input, original, 0600); err != nil {
		t.Fatal(err)
	}
	source := apply(cache.Request{Action: "add", ID: topic.ID, Title: "Speech", Kind: "local", Path: input}).Sources[0]
	var frame bytes.Buffer
	if err := png.Encode(&frame, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	output := &cache.GeneratedVideo{
		SourceID: source.ID, SourceSHA256: fmt.Sprintf("%x", sha256.Sum256(original)),
		Transcript: []byte("WEBVTT\n\n00:00:00.100 --> 00:00:01.900\nOpening remarks\n\n"),
		Frames:     []cache.GeneratedStill{{TimeMS: 1000, PNG: frame.Bytes()}},
	}
	apply(cache.Request{Action: "derive", ID: topic.ID, VideoOutput: output})
	apply(cache.Request{Action: "index", ID: topic.ID})
	clone := apply(cache.Request{Action: "clone", ID: topic.ID, Name: "Video Copy"})
	cloneSource := clone.Sources[0]
	cloneFolder := filepath.Dir(filepath.Dir(cloneSource.File))
	still := filepath.Join(cloneFolder, cloneSource.Video.FramePath(1000))
	indexView := func() map[string]any {
		t.Helper()
		response := command(0, "index", "view", clone.SelectedID, "--full")
		idx, ok := response["index"].(map[string]any)
		if !ok {
			t.Fatalf("missing index details: %v", response)
		}
		return idx
	}
	healthy := indexView()
	if healthy["state"] != "current" || !strings.Contains(fmt.Sprint(healthy["markdown"]), "[Still at") {
		t.Fatalf("healthy index is missing its still citation: %v", healthy)
	}

	good := [][]string{
		{"source", "view", clone.SelectedID, source.ID},
		{"index", "follow", clone.SelectedID, source.ID},
		{"source", "derive", clone.SelectedID, source.ID},
	}
	for _, args := range good {
		command(0, args...)
	}
	if err := os.Remove(still); err != nil {
		t.Fatal(err)
	}
	unavailable := indexView()
	markdown := fmt.Sprint(unavailable["markdown"])
	if unavailable["state"] != "stale" || !strings.Contains(markdown, "unavailable") ||
		!strings.Contains(markdown, filepath.Base(still)) || strings.Contains(markdown, "[Still at") {
		t.Fatalf("index presented an unavailable still as current or linked: %v", unavailable)
	}
	for _, args := range append(good, []string{"index", "build", clone.SelectedID}) {
		data := command(1, args...)
		message, _ := data["error"].(string)
		if !strings.Contains(message, filepath.Base(still)) || !strings.Contains(message, "unavailable") || data["source"] != nil {
			t.Fatalf("%v did not report the unavailable still: %v", args, data)
		}
	}
	if _, err := os.Stat(still); !os.IsNotExist(err) {
		t.Fatalf("a failed retrieval changed the missing still: %v", err)
	}
	if err := os.WriteFile(still, frame.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	restored := indexView()
	if restored["state"] != "current" || restored["built"] != healthy["built"] || restored["markdown"] != healthy["markdown"] {
		t.Fatalf("restoration did not recover the same index: %v", restored)
	}
	for _, args := range good {
		command(0, args...)
	}
}

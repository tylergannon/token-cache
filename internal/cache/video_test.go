package cache

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVideoDerivativesPreserveOriginalAndTravelWithTopic(t *testing.T) {
	store := New(t.TempDir())
	apply := func(request Request) Snapshot {
		t.Helper()
		state, err := store.Apply(request)
		if err != nil {
			t.Fatalf("%s: %v", request.Action, err)
		}
		return state
	}
	topic := apply(Request{Action: "create", Name: "Local video"}).Topics[0]
	original := []byte("\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom")
	input := filepath.Join(t.TempDir(), "original.mp4")
	if err := os.WriteFile(input, original, 0600); err != nil {
		t.Fatal(err)
	}
	source := apply(Request{Action: "add", ID: topic.ID, Title: "Recording", Kind: "local", Path: input}).Sources[0]
	apply(Request{Action: "index", ID: topic.ID})
	var frame bytes.Buffer
	if err := png.Encode(&frame, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	transcript := []byte("WEBVTT\n\n00:00:00.500 --> 00:00:01.500\nOpening remarks\n\n")
	output := &GeneratedVideo{
		SourceID: source.ID, SourceSHA256: "mismatched",
		Transcript: transcript, Frames: []GeneratedStill{{TimeMS: 1000, PNG: frame.Bytes()}},
	}
	request := Request{Action: "derive", ID: topic.ID, VideoOutput: output}
	if _, err := store.Apply(request); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("mismatched original accepted: %v", err)
	}
	output.SourceSHA256 = fmt.Sprintf("%x", sha256.Sum256(original))
	output.Frames = append(output.Frames, output.Frames[0])
	if _, err := store.Apply(request); err == nil {
		t.Fatal("duplicate still time accepted")
	}
	if entries, err := os.ReadDir(filepath.Join(topic.Path, "library")); err != nil || len(entries) != 1 {
		t.Fatalf("a failed generation left artifacts: %v, %v", entries, err)
	}
	output.Frames = output.Frames[:1]
	derived := apply(request)
	video := derived.Sources[0].Video
	if len(derived.Sources) != 1 || derived.Sources[0].File != source.File || derived.Topics[0].IndexState != "stale" {
		t.Fatalf("derivation changed the original or left the index current: %+v", derived)
	}
	repeated := apply(request)
	if repeated.Sources[0].Video.Directory != video.Directory || repeated.Topics[0].Refreshed != derived.Topics[0].Refreshed {
		t.Fatal("repeat published another artifact set")
	}
	built := apply(Request{Action: "index", ID: topic.ID})
	if !strings.Contains(built.Index, video.TranscriptPath()) || !strings.Contains(built.Index, video.FramePath(1000)) {
		t.Fatal("derivative citations are missing")
	}
	export := filepath.Join(t.TempDir(), "portable")
	apply(Request{Action: "export", ID: topic.ID, Path: export})
	restored := apply(Request{Action: "import", Path: export, Name: "Restored"})
	restoredDir := filepath.Dir(filepath.Dir(restored.Sources[0].File))
	for relative, want := range map[string][]byte{
		"library/" + source.ID + ".mp4": original,
		video.TranscriptPath():          transcript,
		video.FramePath(1000):           frame.Bytes(),
	} {
		got, err := os.ReadFile(filepath.Join(restoredDir, relative))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("restored artifact %s differs: %v", relative, err)
		}
	}
	if restored.Sources[0].ID != source.ID || restored.Sources[0].Video.Directory != video.Directory {
		t.Fatal("portable topic lost video source identity")
	}
}

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"example.com/token-cache/internal/cache"
)

func TestRootHelpIsHomePlusManualPointer(t *testing.T) {
	root := filepath.Join(t.TempDir(), "empty library")
	bin := filepath.Join(t.TempDir(), "local CLI", "token-cache")
	invoke := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if code := run(&out, bin, append([]string{"--root", root}, args...)); code != 0 {
			t.Fatalf("%v exited %d: %s", args, code, &out)
		}
		return out.String()
	}
	verifyHomeHelp := func() {
		t.Helper()
		body := invoke()
		want := body + "for full documentation issue `" + shellPath(bin) + " --root " + shellPath(root) + " --manual`\n"
		for _, args := range [][]string{{"--help"}, {"-h"}, {"help"}} {
			if got := invoke(args...); got != want {
				t.Fatalf("%v did not append only the manual pointer:\n%s", args, got)
			}
		}
	}
	verifyHomeHelp()
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("help created a library: %v", err)
	}
	manual := invoke("--manual")
	for _, expected := range []string{"Commands", "source add TOPIC", "policy set TOPIC", "Options"} {
		if !strings.Contains(manual, expected) {
			t.Fatalf("root manual missing %q: %s", expected, manual)
		}
	}
	for _, format := range []string{"json", "toon"} {
		if got, want := invoke("--format", format, "--manual"), invoke("--format", format, "--help"); got != want {
			t.Fatalf("structured manual differs from existing %s help", format)
		}
	}
	invoke("topic", "create", "Field Notes")
	invoke("source", "add", "Field Notes", "--kind", "text", "--title", "Observation", "--note", "Keep the restored session.")
	invoke("policy", "set", "Field Notes", "--cadence", "Weekly")
	verifyHomeHelp()
	if got := invoke(); !strings.Contains(got, "Keep the restored session.") || !strings.Contains(got, "Refresh cadence Weekly") {
		t.Fatalf("home is missing the evidence and policy: %s", got)
	}
	for _, group := range []string{"source", "policy"} {
		action := "add"
		if group == "policy" {
			action = "set"
		}
		if invoke(group, action, "Field Notes", "--manual") != invoke(group, action, "Field Notes", "--help") {
			t.Fatalf("%s contextual help is no longer the detailed reference", group)
		}
	}
	invoke("topic", "create", "--", "--manual")
	if got := invoke("topic", "view", "--", "--manual"); !strings.Contains(got, "--manual · 0 sources") {
		t.Fatalf("--manual after the positional delimiter was lost: %s", got)
	}
}

func TestLatestEvidenceTopicUsesTimestampAndIgnoresEmpty(t *testing.T) {
	at := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	topics := []cache.Topic{
		{ID: "earlier", SourceCount: 1, Refreshed: at.Format(time.RFC3339Nano)},
		{ID: "later", SourceCount: 1, Refreshed: at.Add(time.Nanosecond).Format(time.RFC3339Nano)},
		{ID: "empty", Refreshed: at.Add(time.Hour).Format(time.RFC3339Nano)},
	}
	if got := latestEvidenceTopic(topics); got != "later" {
		t.Fatalf("featured topic = %s, want later", got)
	}
}

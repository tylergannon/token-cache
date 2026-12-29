package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestExecutableRecordsOneInvocationPair(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "token-cache")
	build := exec.Command("go", "build", "-o", binary, ".")
	build.Env = append(os.Environ(), "GOWORK=off")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v\n%s", err, output)
	}

	state := filepath.Join(dir, "state")
	env := slices.DeleteFunc(os.Environ(), func(value string) bool {
		key, _, _ := strings.Cut(value, "=")
		return slices.Contains([]string{"AXOLOTL_CALLER", "CLAUDECODE", "CODEX_THREAD_ID", "ANTIGRAVITY_AGENT"}, key)
	})
	env = append(env, "XDG_STATE_HOME="+state, "TOKEN_CACHE_ROOT="+filepath.Join(dir, "library"), "AXOLOTL_LOG=1")

	cases := []struct {
		args                   []string
		settings               []string
		caller, source, marker string
		status                 int
	}{
		{nil, []string{"CODEX_THREAD_ID=synthetic-thread"}, "codex", "inferred", "bare", 0},
		{[]string{"--help"}, []string{"AXOLOTL_CALLER=manual", "CLAUDECODE=1"}, "manual", "explicit", "help", 0},
		{[]string{"--manual"}, nil, "unknown", "unknown", "manual", 0},
		{[]string{"--version"}, nil, "unknown", "unknown", "version", 0},
		{[]string{"--format", "json", "--bad=two words\n\"quoted\""}, nil, "unknown", "unknown", "invalid", 2},
		{[]string{"topic", "view", "Missing topic"}, nil, "unknown", "unknown", "missing", 1},
	}
	log := filepath.Join(state, "axolotl", "invocations.log")
	seen := make(map[string]bool)
	for i, tc := range cases {
		cmd := exec.Command(binary, tc.args...)
		cmd.Env = append(slices.Clone(env), "AXOLOTL_SESSION="+tc.marker)
		cmd.Env = append(cmd.Env, tc.settings...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		stdout, err := cmd.Output()
		exit := cmd.ProcessState.ExitCode()
		if exit != tc.status || len(stdout) == 0 || stderr.Len() != 0 {
			t.Fatalf("%v: exit=%d err=%v stdout=%q stderr=%q", tc.args, exit, err, stdout, &stderr)
		}
		data, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
		if len(lines) != 2*(i+1) {
			t.Fatalf("%v: got %d total lines, want %d", tc.args, len(lines), 2*(i+1))
		}
		attempt := strings.SplitN(lines[2*i], " ", 9)
		result := strings.SplitN(lines[2*i+1], " ", 9)
		if len(attempt) != 9 || len(result) != 8 {
			t.Fatalf("wrong ledger format: %q", lines[2*i:])
		}
		id := attempt[4]
		if seen[id] || len(id) != 32 {
			t.Fatalf("duplicate or invalid invocation ID %q", id)
		}
		seen[id] = true
		if !slices.Equal(attempt[1:8], []string{tc.caller, tc.source, strconv.Quote(tc.marker), id, "attempt", "-", "-"}) {
			t.Fatalf("wrong attempt prefix: %q", attempt)
		}
		argv := []string{strconv.Quote(binary)}
		for _, arg := range tc.args {
			argv = append(argv, strconv.Quote(arg))
		}
		if attempt[8] != strings.Join(argv, " ") {
			t.Fatalf("wrong argv: %q, expected %q", attempt[8], argv)
		}
		if !slices.Equal(result[:7], []string{"-", "-", "-", "-", id, "result", strconv.Itoa(tc.status)}) {
			t.Fatalf("wrong result prefix: %q", result)
		}
	}

	probe := func(envOverrides ...string) string {
		t.Helper()
		cmd := exec.Command(binary, "--help")
		cmd.Env = append(slices.Clone(env), envOverrides...)
		got, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("help with ledger configuration %v: %v %s", envOverrides, err, got)
		}
		return string(got)
	}
	disabled := filepath.Join(dir, "disabled")
	withoutLog := probe("AXOLOTL_LOG=0", "XDG_STATE_HOME="+disabled)
	if _, err := os.Stat(disabled); !os.IsNotExist(err) {
		t.Fatalf("logging opt-out accessed the state directory: %v", err)
	}
	blocked := filepath.Join(dir, "state-is-a-file")
	if err := os.WriteFile(blocked, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := probe("XDG_STATE_HOME=" + blocked); got != withoutLog {
		t.Fatalf("unavailable state changed help output: %q", got)
	}
}

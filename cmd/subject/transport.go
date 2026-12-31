package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// location says where a library's files live. A library is never copied or
// mounted: every read runs as a short POSIX shell script inside its directory,
// either here or on a Rex server.
type location struct {
	Raw  string
	Host string // Rex -S value; empty means Rex's default server
	Dir  string
	Rex  bool
}

func parseLocation(raw string) (location, error) {
	if strings.HasPrefix(raw, "rex://") {
		u, err := url.Parse(raw)
		if err != nil || u.Path == "" || !strings.HasPrefix(u.Path, "/") {
			return location{}, fmt.Errorf("a Rex location looks like rex://HOST/absolute/path (rex:///path uses Rex's default server)")
		}
		return location{Raw: raw, Host: u.Host, Dir: filepath.Clean(u.Path), Rex: true}, nil
	}
	if strings.Contains(raw, "://") {
		return location{}, fmt.Errorf("unsupported location %q; use an absolute local path or rex://HOST/absolute/path", raw)
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return location{}, err
	}
	return location{Raw: abs, Dir: abs}, nil
}

func (l location) where() string {
	if !l.Rex {
		return "local"
	}
	if l.Host == "" {
		return "rex:default-server"
	}
	return "rex:" + l.Host
}

type execResult struct {
	Stdout []byte
	Stderr []byte
	Code   int
}

const scriptTimeout = 2 * time.Minute

// run executes script with the library directory as its working directory.
func (l location) run(script string) (execResult, error) {
	if l.Rex {
		return rexRun(l, script)
	}
	ctx, cancel := context.WithTimeout(context.Background(), scriptTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", script)
	cmd.Dir = l.Dir
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	res := execResult{Stdout: out.Bytes(), Stderr: errb.Bytes()}
	var exitErr *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exitErr):
		res.Code = exitErr.ExitCode()
	default:
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			return res, fmt.Errorf("library directory %s is not available: %v", l.Dir, pathErr.Err)
		}
		return res, err
	}
	return res, nil
}

// rexClient finds the installed Rex command-line client.
func rexClient() (string, error) {
	if p := os.Getenv("SUBJECT_REX"); p != "" {
		return p, nil
	}
	if p, err := exec.LookPath("rex"); err == nil {
		return p, nil
	}
	if home, err := os.UserHomeDir(); err == nil {
		p := filepath.Join(home, "Library/Application Support/com.superlogical.rex/RexServer/Versions/Current/Rex Server.app/Contents/MacOS/rex")
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	return "", errors.New("no Rex client found: install Rex or set SUBJECT_REX to the rex executable")
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func randomID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// rexRun runs a script where the library lives, using only ordinary Rex
// commands: a detached session runs the script, wait returns its status, cp
// brings back its stdout, stderr and status files (never the library), and
// the session and the temporary result folder are removed afterwards.
func rexRun(l location, script string) (execResult, error) {
	rex, err := rexClient()
	if err != nil {
		return execResult{}, err
	}
	id := randomID()
	remoteTmp := "/tmp/subject-" + id
	q := shellQuote(remoteTmp)
	// Keep the script's exit (including explicit exit commands) inside the
	// subshell so Rex can return the captured status and diagnostics.
	wrapped := fmt.Sprintf("umask 077; mkdir -p %s || exit 90; if cd %s; then ( %s ) >%s/out 2>%s/err; echo $? >%s/rc; else echo 'library directory is not available' >%s/err; echo 66 >%s/rc; : >%s/out; fi",
		q, shellQuote(l.Dir), script, q, q, q, q, q, q)
	base := []string{"--autostart=false"}
	if l.Host != "" {
		base = append(base, "-S", l.Host)
	}
	call := func(timeout time.Duration, args ...string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, rex, append(append([]string{}, base...), args...)...)
		var out, errb bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errb
		if err := cmd.Run(); err != nil {
			msg := strings.TrimSpace(errb.String())
			if msg == "" {
				msg = err.Error()
			}
			return out.Bytes(), fmt.Errorf("rex %s: %s", args[0], msg)
		}
		return out.Bytes(), nil
	}
	label := "subject-" + id
	// runBlock starts argv in a detached session, waits for it and returns
	// the session ID so the caller can end it.
	runBlock := func(name string, wait time.Duration, argv ...string) (string, error) {
		created, err := call(30*time.Second, append([]string{"new", name, "--keep-open", "--shell=none", "--json", "--"}, argv...)...)
		if err != nil {
			return "", err
		}
		var session struct {
			SessionID string `json:"session_id"`
			Windows   []struct {
				Blocks []string `json:"block_ids"`
			} `json:"initial_windows"`
		}
		if err := json.Unmarshal(created, &session); err != nil || session.SessionID == "" || len(session.Windows) == 0 || len(session.Windows[0].Blocks) == 0 {
			return "", fmt.Errorf("rex new returned an unexpected result")
		}
		if _, err := call(wait+10*time.Second, "wait", "--for", wait.String(), "--json", session.Windows[0].Blocks[0]); err != nil {
			return session.SessionID, fmt.Errorf("remote command did not finish: %w", err)
		}
		return session.SessionID, nil
	}
	sessionID, err := runBlock(label, scriptTimeout, "/bin/sh", "-c", wrapped)
	if sessionID != "" {
		defer func() {
			_, _ = call(15*time.Second, "kill", sessionID)
			if cleanup, _ := runBlock(label+"-cleanup", 30*time.Second, "/bin/rm", "-rf", remoteTmp); cleanup != "" {
				_, _ = call(15*time.Second, "kill", cleanup)
			}
		}()
	}
	if err != nil {
		return execResult{}, err
	}
	localTmp, err := os.MkdirTemp("", "subject-result-")
	if err != nil {
		return execResult{}, err
	}
	defer os.RemoveAll(localTmp)
	if _, err := call(scriptTimeout, "cp", "-r", ":"+remoteTmp, localTmp); err != nil {
		return execResult{}, err
	}
	got := filepath.Join(localTmp, filepath.Base(remoteTmp))
	rcText, err := os.ReadFile(filepath.Join(got, "rc"))
	if err != nil {
		return execResult{}, errors.New("remote command left no exit status; the result is incomplete")
	}
	res := execResult{}
	res.Code, err = strconv.Atoi(strings.TrimSpace(string(rcText)))
	if err != nil {
		return execResult{}, errors.New("remote exit status is unreadable; the result is incomplete")
	}
	res.Stdout, _ = os.ReadFile(filepath.Join(got, "out"))
	res.Stderr, _ = os.ReadFile(filepath.Join(got, "err"))
	if res.Code == 66 {
		return res, fmt.Errorf("library directory %s is not available on %s", l.Dir, l.where())
	}
	return res, nil
}

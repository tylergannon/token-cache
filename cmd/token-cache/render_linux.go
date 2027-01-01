package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"
)

const lightPandaSHA256 = "a7b96c2317f02e88c268587a1907834b88dcb89705d402bdd8928620202cb060"

//go:embed render_extract.js
var extractMainText string

type lightPanda struct {
	binary       *os.File
	bwrap, socat string
}

func findLightPanda() (*lightPanda, error) {
	if runtime.GOARCH != "amd64" {
		return nil, errors.New("the LightPanda experiment requires Linux x86-64")
	}
	browser := &lightPanda{}
	for _, program := range []struct {
		name string
		path *string
	}{
		{"bwrap", &browser.bwrap},
		{"socat", &browser.socat},
	} {
		path, err := exec.LookPath(program.name)
		if err != nil {
			return nil, fmt.Errorf("the LightPanda experiment requires %s: %w", program.name, err)
		}
		*program.path = path
	}
	path := os.Getenv("TOKEN_CACHE_LIGHTPANDA")
	if path == "" {
		var err error
		path, err = exec.LookPath("lightpanda")
		if err != nil {
			return nil, errors.New("set TOKEN_CACHE_LIGHTPANDA to the official LightPanda 1.0.12 Linux x86-64 executable")
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("open LightPanda executable: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() != 79492424 {
		return nil, errors.New("LightPanda executable does not match the pinned 1.0.12 Linux x86-64 artifact")
	}
	binary, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open LightPanda executable: %w", err)
	}
	digest := sha256.New()
	n, err := io.Copy(digest, io.LimitReader(binary, info.Size()+1))
	if err != nil || n != info.Size() || hex.EncodeToString(digest.Sum(nil)) != lightPandaSHA256 {
		binary.Close()
		return nil, errors.New("LightPanda executable does not match the pinned 1.0.12 Linux x86-64 SHA-256")
	}
	if _, err := binary.Seek(0, io.SeekStart); err != nil {
		binary.Close()
		return nil, err
	}
	browser.binary = binary
	return browser, nil
}

func (b *lightPanda) close() {
	b.binary.Close()
}

const startLightPanda = `
set -eu
/socat TCP4-LISTEN:18080,bind=127.0.0.1,fork UNIX-CONNECT:/fixture.sock &
for ((i=0; i<20; i++)); do
    if (exec 4<>/dev/tcp/127.0.0.1/18080) 2>/dev/null; then
        exec /lightpanda "$@"
    fi
    /sleep .025
done
echo "LightPanda fixture relay failed to start" >&2
exit 1
`

func (b *lightPanda) render(ctx context.Context, profile, socket string, target *url.URL) (string, error) {
	marker := "fixture-" + rand.Text()
	script := strings.ReplaceAll(extractMainText, "FIXTURE_CAPTURE_ID", marker)
	extract := filepath.Join(profile, "extract.js")
	if err := os.WriteFile(extract, []byte(script), 0600); err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, b.bwrap,
		"--die-with-parent", "--new-session", "--unshare-user", "--unshare-net", "--unshare-pid", "--cap-drop", "ALL",
		"--clearenv", "--setenv", "HOME", "/tmp", "--setenv", "LIGHTPANDA_DISABLE_TELEMETRY", "true",
		"--dev", "/dev", "--proc", "/proc", "--tmpfs", "/tmp",
		"--ro-bind-try", "/lib", "/lib", "--ro-bind-try", "/lib64", "/lib64",
		"--ro-bind-try", "/usr/lib", "/usr/lib", "--ro-bind-try", "/usr/lib64", "/usr/lib64",
		"--ro-bind", "/bin/bash", "/bash", "--ro-bind", "/bin/sleep", "/sleep",
		"--ro-bind", b.socat, "/socat", "--ro-bind", socket, "/fixture.sock", "--ro-bind", extract, "/extract.js",
		"--perms", "0500", "--ro-bind-data", "3", "/lightpanda",
		"/bash", "-c", startLightPanda, "lightpanda",
		"fetch", target.String(), "--http-proxy", "http://127.0.0.1:18080", "--user-agent", renderUserAgent,
		"--obey-robots", "--fail-on-http-error", "--http-connect-timeout", "1500", "--http-timeout", "3000",
		"--http-max-response-size", "1048576", "--load-resources", "stylesheet", "--load-resources", "image", "--load-resources", "iframe",
		"--wait-until", "done", "--wait-ms", "5000", "--terminate-ms", "5500", "--wait-script-file", "/extract.js",
		"--v8-max-heap-mb", "64",
		"--json", "--dump", "html", "--dump-selector", "#"+marker, "--dump-max-bytes", "9437184",
	)
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	cmd.ExtraFiles = []*os.File{b.binary}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	output, runErr := cmd.Output()
	if ctx.Err() != nil {
		return "", fmt.Errorf("LightPanda render deadline: %w", ctx.Err())
	}
	var fetch struct {
		URL          string          `json:"url"`
		Status       int             `json:"http_status"`
		Content      string          `json:"content"`
		Error        string          `json:"error"`
		Terminated   bool            `json:"terminated"`
		BotChallenge json.RawMessage `json:"bot_challenge"`
		PageStatus   struct {
			ResourceChallenge json.RawMessage `json:"resource_challenge"`
			JSErrors          int             `json:"js_errors"`
			Failed            renderFailures  `json:"failed"`
			Blocked           renderFailures  `json:"blocked"`
		} `json:"page_status"`
	}
	if err := json.Unmarshal(output, &fetch); err != nil {
		return "", fmt.Errorf("could not run isolated LightPanda: %s", clipRendererLog(stderr.String(), runErr))
	}
	if fetch.Terminated {
		return "", errors.New("LightPanda terminated rendering at its deadline")
	}
	if hasChallenge(fetch.BotChallenge) || hasChallenge(fetch.PageStatus.ResourceChallenge) {
		return "", errors.New("LightPanda reported an access challenge")
	}
	if runErr != nil || fetch.Error != "" {
		return "", fmt.Errorf("LightPanda render failed: %s", clipRendererLog(fetch.Error, runErr))
	}
	if fetch.Status != 200 {
		return "", fmt.Errorf("LightPanda reported page HTTP status %d", fetch.Status)
	}
	if fetch.PageStatus.JSErrors != 0 || fetch.PageStatus.Failed != (renderFailures{}) || fetch.PageStatus.Blocked != (renderFailures{}) {
		return "", errors.New("LightPanda reported JavaScript or resource errors")
	}
	final, err := url.Parse(fetch.URL)
	if err != nil || !sameFixtureOrigin(final, target) || final.RequestURI() != target.RequestURI() || final.Fragment != "" {
		return "", errors.New("LightPanda reported a different document URL")
	}
	encoded, opened := strings.CutPrefix(fetch.Content, `<pre id="`+marker+`">`)
	encoded, closed := strings.CutSuffix(encoded, "</pre>")
	capture, err := url.PathUnescape(encoded)
	if !opened || !closed || err != nil {
		return "", errors.New("LightPanda did not return a rendered text capture")
	}
	if capture == "main" {
		return "", errors.New("LightPanda requires exactly one visible main element")
	}
	if capture == "busy" {
		return "", errors.New("LightPanda returned an incomplete main element marked busy")
	}
	body, captured := strings.CutPrefix(capture, "text:")
	if capture == "oversized" || len(body) > renderMaxBytes {
		return "", errors.New("rendered main text exceeds the 1 MiB limit")
	}
	if !captured || !utf8.ValidString(body) || strings.ContainsRune(body, 0) {
		return "", errors.New("rendered main text must be UTF-8 text")
	}
	if !substantiveMainText(body) {
		return "", errors.New("LightPanda returned no substantive visible main text")
	}
	return strings.TrimSpace(body), nil
}

type renderFailures struct {
	Script int `json:"script"`
	Fetch  int `json:"fetch"`
	XHR    int `json:"xhr"`
}

func hasChallenge(value json.RawMessage) bool {
	return len(value) > 0 && string(value) != "null"
}

func clipRendererLog(detail string, runErr error) string {
	detail = strings.TrimSpace(detail)
	if detail == "" && runErr != nil {
		return runErr.Error()
	}
	if len(detail) > 512 {
		return detail[:512]
	}
	return detail
}

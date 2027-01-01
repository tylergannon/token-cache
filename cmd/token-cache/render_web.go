package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
)

const (
	renderAgent     = "Lightpanda"
	renderUserAgent = renderAgent + "/1.0.12"
	renderDeadline  = 8 * time.Second
	renderRequests  = 8
	renderMaxBytes  = 1 << 20
	robotMaxBytes   = 32 << 10
)

// Match only a complete status message, never a sentence within a longer passage.
var loadingMainText = regexp.MustCompile(`(?i)^(?:please wait[ ,.!…:]+)?(?:` +
	`(?:[\p{L}\p{N}'’-]+ ){1,5}(?:is|are) (?:still |currently )?loading|` +
	`(?:still )?loading(?: (?:the |your )?(?:page|content|data|results|document|resources))?|` +
	`(?:loading|progress):? [0-9]{1,3}%(?: complete)?|please wait` +
	`)[.!…]*(?:[ ,.!…]+please wait[.!…]*)?$`)

func substantiveMainText(body string) bool {
	if loadingMainText.MatchString(strings.Join(strings.Fields(body), " ")) {
		return false
	}
	letters := 0
	for _, r := range body {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			letters++
			if letters >= 16 {
				return true
			}
		}
	}
	return false
}

func renderURL(raw string) (*url.URL, error) {
	target, err := url.Parse(raw)
	if err == nil && raw == strings.TrimSpace(raw) && target.Scheme == "http" && target.User == nil && !strings.ContainsAny(raw, "#\\") {
		ip, ipErr := netip.ParseAddr(target.Hostname())
		port, portErr := strconv.ParseUint(target.Port(), 10, 16)
		if ipErr == nil && ip.Is4() && ip.IsLoopback() &&
			(target.Host == ip.String() || (portErr == nil && port > 0 && target.Host == ip.String()+":"+strconv.FormatUint(port, 10))) {
			return target, nil
		}
	}
	return nil, errors.New("web sources require an HTTP URL with a numeric IPv4 loopback host and no credentials or fragment")
}

func sameFixtureOrigin(candidate, target *url.URL) bool {
	return candidate.Scheme == "http" && candidate.User == nil &&
		strings.TrimSuffix(candidate.Host, ":80") == strings.TrimSuffix(target.Host, ":80")
}

func acquireRenderedWeb(raw string) (string, error) {
	target, err := renderURL(raw)
	if err != nil {
		return "", err
	}
	browser, err := findLightPanda()
	if err != nil {
		return "", err
	}
	defer browser.close()
	ctx, cancel := context.WithTimeout(context.Background(), renderDeadline)
	defer cancel()

	fixture := fixtureProxy{
		ctx: ctx, cancel: cancel, target: target,
		// A fresh socket per GET prevents transport retries on reused connections.
		transport: http.Transport{DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 32 << 10},
	}
	robots := &url.URL{Scheme: target.Scheme, Host: target.Host, Path: "/robots.txt"}
	policy, err := fixture.get(robots, robotMaxBytes)
	if err != nil {
		return "", fmt.Errorf("robots preflight: %w", err)
	}
	if mediaType, _, _ := mime.ParseMediaType(policy.headers.Get("Content-Type")); policy.headers.Get("Content-Type") != "" && mediaType != "text/plain" {
		return "", errors.New("robots preflight: expected a text/plain robots.txt response")
	}
	fixture.policy = policy
	fixture.rules, err = fixtureRobots(string(policy.body))
	if err != nil {
		return "", fmt.Errorf("robots preflight: %w", err)
	}
	if !fixture.allowed(target) {
		return "", fmt.Errorf("robots.txt disallows %s", target.RequestURI())
	}

	fixture.document, err = fixture.get(target, renderMaxBytes)
	if err != nil {
		return "", fmt.Errorf("page preflight: %w", err)
	}
	if mediaType, _, _ := mime.ParseMediaType(fixture.document.headers.Get("Content-Type")); mediaType != "text/html" {
		return "", fmt.Errorf("page preflight: unsupported media type %q (expected text/html)", mediaType)
	}
	if disposition := fixture.document.headers.Get("Content-Disposition"); disposition != "" {
		if mode, _, _ := mime.ParseMediaType(disposition); mode != "inline" {
			return "", errors.New("page preflight: download or unsupported Content-Disposition")
		}
	}

	// Unix socket pathnames have a short limit.
	profile, err := os.MkdirTemp("/tmp", "token-cache-render-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(profile)
	socket := filepath.Join(profile, "fixture.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return "", err
	}
	defer listener.Close()
	server := &http.Server{
		Handler: &fixture, ReadHeaderTimeout: time.Second, MaxHeaderBytes: 16 << 10,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	defer server.Close()
	go server.Serve(listener)

	body, err := browser.render(ctx, profile, socket, target)
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	cancel()
	if fixture.failure != nil {
		return "", fixture.failure
	}
	if err != nil {
		return "", err
	}
	if !fixture.servedDocument {
		return "", errors.New("LightPanda did not load the preflighted fixture document")
	}
	return body, nil
}

type fixtureReply struct {
	headers http.Header
	body    []byte
}

var fixtureResponseHeaders = []string{
	"Content-Type",
	"Cross-Origin-Embedder-Policy", "Cross-Origin-Embedder-Policy-Report-Only",
	"Cross-Origin-Opener-Policy", "Cross-Origin-Opener-Policy-Report-Only",
	"Cross-Origin-Resource-Policy", "Origin-Agent-Cluster", "Permissions-Policy",
	"Referrer-Policy", "X-Content-Type-Options", "X-Frame-Options",
}

var fixturePolicyHeaders = []string{
	"Content-Security-Policy", "Content-Security-Policy-Report-Only", "Content-Signal",
	"Refresh", "Retry-After", "X-Robots-Tag", "X-Content-Signal",
	"X-No-AI", "X-NoAI", "NoAI", "X-No-Agents", "X-AI-Opt-Out", "X-AI-Policy",
	"X-AI-Training", "X-Agent-Policy", "X-LLM-Policy",
}

type fixtureProxy struct {
	ctx       context.Context
	cancel    context.CancelFunc
	target    *url.URL
	transport http.Transport
	rules     []fixtureRobotRule
	policy    fixtureReply
	document  fixtureReply

	mu             sync.Mutex
	requests       int
	servedPolicy   bool
	servedDocument bool
	failure        error
}

// get is called only during preflight or with mu held by the proxy.
func (p *fixtureProxy) get(target *url.URL, limit int64) (fixtureReply, error) {
	if p.requests >= renderRequests {
		return fixtureReply{}, fmt.Errorf("fixture request budget exhausted (%d upstream requests)", renderRequests)
	}
	p.requests++
	req, err := http.NewRequestWithContext(p.ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return fixtureReply{}, err
	}
	req.Header.Set("User-Agent", renderUserAgent)
	resp, err := p.transport.RoundTrip(req)
	if err != nil {
		return fixtureReply{}, fmt.Errorf("GET %s: %w", target.RequestURI(), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return fixtureReply{}, fmt.Errorf("GET %s returned HTTP %s; redirects are blocked", target.RequestURI(), resp.Status)
	}
	if resp.StatusCode != http.StatusOK {
		return fixtureReply{}, fmt.Errorf("GET %s returned HTTP %s", target.RequestURI(), resp.Status)
	}
	if strings.EqualFold(resp.Header.Get("CF-Mitigated"), "challenge") || len(resp.Header.Values("WWW-Authenticate")) != 0 {
		return fixtureReply{}, fmt.Errorf("GET %s returned an access challenge", target.RequestURI())
	}
	for _, policy := range fixturePolicyHeaders {
		if len(resp.Header.Values(policy)) != 0 {
			return fixtureReply{}, fmt.Errorf("GET %s returned unsupported %s policy", target.RequestURI(), policy)
		}
	}
	if encoding := resp.Header.Get("Content-Encoding"); encoding != "" && encoding != "identity" {
		return fixtureReply{}, fmt.Errorf("GET %s returned unsupported content encoding", target.RequestURI())
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return fixtureReply{}, fmt.Errorf("read %s: %w", target.RequestURI(), err)
	}
	if int64(len(body)) > limit {
		return fixtureReply{}, fmt.Errorf("GET %s exceeded the %d-byte response limit", target.RequestURI(), limit)
	}
	if mediaType, params, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); mediaType == "text/html" {
		charset := params["charset"]
		if (charset != "" && !strings.EqualFold(charset, "utf-8")) || !utf8.Valid(body) || bytes.IndexByte(body, 0) >= 0 {
			return fixtureReply{}, fmt.Errorf("GET %s returned HTML outside the UTF-8 fixture scope", target.RequestURI())
		}
		if err := checkHTMLPolicy(body); err != nil {
			return fixtureReply{}, fmt.Errorf("GET %s: %w", target.RequestURI(), err)
		}
	}
	return fixtureReply{headers: resp.Header, body: body}, nil
}

// LightPanda's policy support is incomplete. Reject these declarations before
// the browser can receive the document or run any of its scripts.
func checkHTMLPolicy(body []byte) error {
	tokens := html.NewTokenizer(bytes.NewReader(body))
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			if err := tokens.Err(); err != io.EOF {
				return err
			}
			return nil
		case html.StartTagToken, html.SelfClosingTagToken:
			tag, attributes := tokens.TagName()
			if string(tag) != "meta" {
				continue
			}
			for attributes {
				var key, value []byte
				key, value, attributes = tokens.TagAttr()
				policy := strings.ToLower(strings.TrimSpace(string(value)))
				switch string(key) {
				case "http-equiv":
					switch policy {
					case "content-security-policy", "content-security-policy-report-only", "refresh":
						return fmt.Errorf("unsupported HTML meta %s policy", policy)
					}
				case "name":
					switch policy {
					case "robots", "lightpanda", "noai", "noimageai", "ai-policy", "content-signal":
						return fmt.Errorf("unsupported HTML meta %s policy", policy)
					}
				}
			}
		}
	}
}

func (p *fixtureProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failure != nil || p.ctx.Err() != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}

	reply, err := p.browserReply(r)
	if err != nil {
		p.failure = err
		w.WriteHeader(http.StatusForbidden)
		p.cancel()
		return
	}
	for _, name := range fixtureResponseHeaders {
		for _, value := range reply.headers.Values(name) {
			w.Header().Add(name, value)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Write(reply.body)
}

func (p *fixtureProxy) browserReply(r *http.Request) (fixtureReply, error) {
	if r.Method == http.MethodConnect || !sameFixtureOrigin(r.URL, p.target) {
		return fixtureReply{}, fmt.Errorf("LightPanda off-origin request blocked: %s %s", r.Method, r.URL.Redacted())
	}
	if r.Method != http.MethodGet || r.Header.Get("Upgrade") != "" {
		return fixtureReply{}, fmt.Errorf("LightPanda request blocked by fixture proxy: %s %s", r.Method, r.URL.Redacted())
	}
	path := r.URL.RequestURI()
	switch r.Header.Get("Sec-Fetch-Dest") {
	case "document":
		if !p.servedPolicy {
			return fixtureReply{}, errors.New("LightPanda did not check robots.txt")
		}
		if path != p.target.RequestURI() || p.servedDocument {
			return fixtureReply{}, fmt.Errorf("browser navigation blocked by fixture proxy: %s", path)
		}
		p.servedDocument = true
		return p.document, nil
	case "iframe", "frame":
		return fixtureReply{}, errors.New("browser frame navigation blocked by fixture proxy")
	}
	if path == "/robots.txt" && !p.servedPolicy && !p.servedDocument {
		p.servedPolicy = true
		return p.policy, nil
	}
	if !p.allowed(r.URL) {
		return fixtureReply{}, fmt.Errorf("robots.txt disallows browser resource %s", path)
	}
	return p.get(r.URL, renderMaxBytes)
}

type fixtureRobotRule struct {
	allow   bool
	length  int
	pattern *regexp.Regexp
}

// This parser is for controlled fixtures. It supports wildcard and fixture-agent
// groups, case-sensitive path/query patterns, '*' and terminal '$'.
func fixtureRobots(body string) ([]fixtureRobotRule, error) {
	if !utf8.ValidString(body) || strings.ContainsRune(body, 0) {
		return nil, errors.New("expected UTF-8 robots.txt")
	}
	var groups [3][]fixtureRobotRule
	var unsupported [3]string
	group, preferred := 0, 0
	hadRules := false
	for line := range strings.SplitSeq(strings.TrimPrefix(body, "\uFEFF"), "\n") {
		line, _, _ = strings.Cut(line, "#")
		key, value, _ := strings.Cut(line, ":")
		key, value = strings.ToLower(strings.TrimSpace(key)), strings.TrimSpace(value)
		switch key {
		case "user-agent":
			if hadRules {
				group, hadRules = 0, false
			}
			switch {
			case strings.EqualFold(value, renderAgent):
				group = 2
			case value == "*" && group < 1:
				group = 1
			}
			preferred = max(group, preferred)
		case "allow", "disallow", "crawl-delay", "request-rate", "visit-time", "content-signal":
			hadRules = true
			if group == 0 || value == "" {
				continue
			}
			if key != "allow" && key != "disallow" {
				unsupported[group] = key
				continue
			}
			if !strings.HasPrefix(value, "/") {
				return nil, fmt.Errorf("unsupported robots.txt path %q", value)
			}
			path, end := strings.CutSuffix(normalizeRobotPath(value), "$")
			pattern := "^" + strings.ReplaceAll(regexp.QuoteMeta(path), `\*`, ".*")
			if end {
				pattern += "$"
			}
			groups[group] = append(groups[group], fixtureRobotRule{
				allow: key == "allow", length: len(path), pattern: regexp.MustCompile(pattern),
			})
		}
	}
	if unsupported[preferred] != "" {
		return nil, fmt.Errorf("robots.txt %s policy is unsupported by the bounded render experiment", unsupported[preferred])
	}
	return groups[preferred], nil
}

var robotEncodedByte = regexp.MustCompile(`%[0-9a-fA-F]{2}|[^\x00-\x7F]`)

func normalizeRobotPath(path string) string {
	return robotEncodedByte.ReplaceAllStringFunc(path, func(part string) string {
		if part[0] != '%' {
			return url.PathEscape(part)
		}
		value, _ := strconv.ParseUint(part[1:], 16, 8)
		b := byte(value)
		if b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || strings.ContainsRune("-._~", rune(b)) {
			return string(b)
		}
		return strings.ToUpper(part)
	})
}

func (p *fixtureProxy) allowed(target *url.URL) bool {
	allow, length := true, -1
	path := normalizeRobotPath(target.RequestURI())
	for _, rule := range p.rules {
		if rule.length >= length && rule.pattern.MatchString(path) {
			if rule.length > length || rule.allow {
				allow, length = rule.allow, rule.length
			}
		}
	}
	return allow
}

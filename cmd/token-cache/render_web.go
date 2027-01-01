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
	"regexp"
	"strconv"
	"strings"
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

// The loopback allowance is supplied only by package tests.
type renderPolicy struct {
	testLoopback bool
}

func acquireRenderedWeb(raw string) (string, error) {
	return renderPolicy{}.acquire(raw)
}

func (policy renderPolicy) acquire(raw string) (string, error) {
	target, err := parseRenderURL(raw)
	if err != nil {
		return "", err
	}
	ip, _ := netip.ParseAddr(target.Hostname())
	if policy.testLoopback {
		if target.Scheme != "http" || !ip.Is4() || !ip.IsLoopback() {
			return "", errors.New("test web origin must be IPv4 HTTP loopback")
		}
	} else if target.Scheme != "https" ||
		(ip.IsValid() && !publicRenderIP(ip)) ||
		(!ip.IsValid() && (!strings.Contains(target.Hostname(), ".") ||
			strings.HasSuffix(strings.ToLower(target.Hostname()), ".localhost"))) {
		return "", errors.New("web sources require a public HTTPS URL")
	}

	ctx, cancel := context.WithTimeout(context.Background(), renderDeadline)
	defer cancel()
	browser, err := findLightPanda(ctx)
	if err != nil {
		return "", err
	}
	defer browser.close()

	rules, err := policy.robots(ctx, target)
	if err != nil {
		return "", fmt.Errorf("robots preflight: %w", err)
	}
	if !robotsAllow(rules, target) {
		return "", fmt.Errorf("robots.txt disallows %s", target.RequestURI())
	}
	return browser.render(ctx, target, rules, policy)
}

var renderDNSName = regexp.MustCompile(`(?i)^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*$`)

func parseRenderURL(raw string) (*url.URL, error) {
	target, err := url.Parse(raw)
	if err == nil && (target.Scheme == "https" || target.Scheme == "http") &&
		target.User == nil && !strings.ContainsAny(raw, "#\\") &&
		strings.IndexFunc(raw, func(r rune) bool { return r <= ' ' || r >= 0x7f }) == -1 {
		host, port := target.Hostname(), target.Port()
		ip, ipErr := netip.ParseAddr(host)
		hostOnly := host
		if ipErr == nil && ip.Is6() {
			hostOnly = "[" + host + "]"
		}
		if (ipErr == nil && ip.Zone() == "" || len(host) <= 253 && renderDNSName.MatchString(host)) &&
			(target.Host == hostOnly || (validRenderPort(port) && target.Host == hostOnly+":"+port)) {
			return target, nil
		}
	}
	return nil, errors.New("web sources require an absolute HTTP(S) URL without credentials or a fragment")
}

func validRenderPort(port string) bool {
	value, err := strconv.ParseUint(port, 10, 16)
	return err == nil && value > 0 && strconv.FormatUint(value, 10) == port
}

func sameRenderOrigin(a, b *url.URL) bool {
	defaultPort := ":443"
	if b.Scheme == "http" {
		defaultPort = ":80"
	}
	return a.Scheme == b.Scheme &&
		strings.EqualFold(strings.TrimSuffix(a.Host, defaultPort), strings.TrimSuffix(b.Host, defaultPort))
}

func sameRenderDocument(a, b *url.URL) bool {
	return sameRenderOrigin(a, b) && a.RequestURI() == b.RequestURI()
}

// IsGlobalUnicast also returns true for several reserved and local-use ranges.
var nonPublicRenderNets = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("fec0::/10"),
}

func publicRenderIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, reserved := range nonPublicRenderNets {
		if reserved.Contains(ip) {
			return false
		}
	}
	return true
}

func (policy renderPolicy) dialRobots(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	for _, ip := range ips {
		if !(publicRenderIP(ip) || policy.testLoopback && ip.Unmap().Is4() && ip.IsLoopback()) {
			return nil, errors.New("web origin resolved to a private or reserved address")
		}
	}
	dialer := net.Dialer{Timeout: 1500 * time.Millisecond}
	var dialErr error = errors.New("web origin did not resolve")
	for _, ip := range ips {
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		dialErr = err
	}
	return nil, dialErr
}

func (policy renderPolicy) robots(ctx context.Context, target *url.URL) ([]robotRule, error) {
	robots := (&url.URL{Scheme: target.Scheme, Host: target.Host, Path: "/robots.txt"}).String()
	transport := http.Transport{
		DialContext: policy.dialRobots, DisableKeepAlives: true, DisableCompression: true,
		MaxResponseHeaderBytes: 32 << 10, ResponseHeaderTimeout: 3 * time.Second,
		TLSHandshakeTimeout: 1500 * time.Millisecond,
	}
	defer transport.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, robots, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", renderUserAgent)
	// RoundTrip never follows redirects. The transport dials only checked IPs.
	resp, err := transport.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if err := validateRenderResponse(resp.StatusCode, resp.Header); err != nil {
		return nil, err
	}
	if mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); mediaType != "text/plain" {
		return nil, errors.New("expected a text/plain robots.txt response")
	}
	if encoding := resp.Header.Get("Content-Encoding"); encoding != "" && !strings.EqualFold(encoding, "identity") {
		return nil, errors.New("robots.txt returned unsupported content encoding")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, robotMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > robotMaxBytes {
		return nil, errors.New("robots.txt exceeds the 32 KiB limit")
	}
	return parseRenderRobots(string(body))
}

var renderPolicyHeaders = []string{
	"Content-Security-Policy", "Content-Security-Policy-Report-Only", "Content-Signal",
	"Refresh", "Retry-After", "X-Robots-Tag", "X-Content-Signal",
	"X-No-AI", "X-NoAI", "NoAI", "X-No-Agents", "X-AI-Opt-Out", "X-AI-Policy",
	"X-AI-Training", "X-Agent-Policy", "X-LLM-Policy",
}

func validateRenderResponse(status int, headers http.Header) error {
	if status >= 300 && status < 400 {
		return fmt.Errorf("HTTP %d: redirects are blocked", status)
	}
	if status != http.StatusOK {
		return fmt.Errorf("HTTP %d %s", status, http.StatusText(status))
	}
	if strings.EqualFold(headers.Get("CF-Mitigated"), "challenge") || len(headers.Values("WWW-Authenticate")) != 0 ||
		len(headers.Values("Proxy-Authenticate")) != 0 {
		return errors.New("access challenge")
	}
	for _, name := range renderPolicyHeaders {
		if len(headers.Values(name)) != 0 {
			return fmt.Errorf("unsupported %s policy", name)
		}
	}
	return nil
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

type robotRule struct {
	allow   bool
	length  int
	pattern *regexp.Regexp
}

// The parser supports wildcard and LightPanda-specific
// groups, case-sensitive path/query patterns, '*' and terminal '$'.
func parseRenderRobots(body string) ([]robotRule, error) {
	if !utf8.ValidString(body) || strings.ContainsRune(body, 0) {
		return nil, errors.New("expected UTF-8 robots.txt")
	}
	var groups [3][]robotRule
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
			groups[group] = append(groups[group], robotRule{
				allow: key == "allow", length: len(path), pattern: regexp.MustCompile(pattern),
			})
		}
	}
	if unsupported[preferred] != "" {
		return nil, fmt.Errorf("robots.txt %s policy is unsupported", unsupported[preferred])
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

func robotsAllow(rules []robotRule, target *url.URL) bool {
	allow, length := true, -1
	path := normalizeRobotPath(target.RequestURI())
	for _, rule := range rules {
		if rule.length >= length && rule.pattern.MatchString(path) {
			if rule.length > length || rule.allow {
				allow, length = rule.allow, rule.length
			}
		}
	}
	return allow
}

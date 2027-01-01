//go:build linux && amd64

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestLightPandaControlledRender(t *testing.T) {
	if os.Getenv("TOKEN_CACHE_LIGHTPANDA_TEST_BINARY") == "" {
		t.Skip("set TOKEN_CACHE_LIGHTPANDA_TEST_BINARY to the pinned LightPanda executable")
	}
	t.Setenv("TOKEN_CACHE_LIGHTPANDA", os.Getenv("TOKEN_CACHE_LIGHTPANDA_TEST_BINARY"))

	checks := []struct {
		name     string
		path     string
		wantText string
		wantErr  string
		wantGET  []string
	}{
		{"delayed JavaScript", "/page?q=west%2Fcoast", "Rendered field ledger for the harbor.", "", []string{"/robots.txt", "/page?q=west%2Fcoast", "/ledger.js"}},
		{"delayed body without main", "/body?q=west%2Fcoast", "Rendered harbor evidence and a chart.", "", []string{"/robots.txt", "/body?q=west%2Fcoast", "/body.js"}},
		{"multiple mains", "/multiple-mains", "The north channel opens today.\nThe south channel remains closed.", "", []string{"/robots.txt", "/multiple-mains"}},
		{"empty main with useful body", "/empty-main", "Field measurements resumed Tuesday.", "", []string{"/robots.txt", "/empty-main"}},
		{"navigation only", "/nav-only", "", "no substantive visible page text", []string{"/robots.txt", "/nav-only"}},
		{"empty page", "/empty", "", "no substantive visible page text", []string{"/robots.txt", "/empty"}},
		{"incomplete main", "/never-rendered", "", "timed out waiting for visible page text", []string{"/robots.txt", "/never-rendered"}},
		{"response policy", "/header", "", "X-No-AI", []string{"/robots.txt", "/header"}},
		{"HTML policy", "/meta", "", "HTML meta robots", []string{"/robots.txt", "/meta"}},
		{"same-origin redirect", "/redirect", "", "HTTP 302", []string{"/robots.txt", "/redirect"}},
		{"child rate limit", "/child", "", "HTTP 429", []string{"/robots.txt", "/child", "/limited.css"}},
		{"delayed child rate limit", "/late-child", "", "HTTP 429", []string{"/robots.txt", "/late-child", "/limited.css"}},
		{"robots denial", "/denied", "", "robots.txt disallows", []string{"/robots.txt"}},
		{"off-origin script", "/off-origin", "", "off-origin", []string{"/robots.txt", "/off-origin"}},
		{"off-origin popup", "/popup", "", "off-origin", []string{"/robots.txt", "/popup"}},
		{"same-origin popup", "/owned-popup", "", "outside the owned frame", []string{"/robots.txt", "/owned-popup"}},
		{"WebSocket and worker suppression", "/socket", "The WebSocket and worker control page.", "", []string{"/robots.txt", "/socket"}},
	}
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		t.Errorf("unexpected off-origin request: %s %s", req.Method, req.URL)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer peer.Close()

	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			var mu sync.Mutex
			var ledger []string
			site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				mu.Lock()
				ledger = append(ledger, req.URL.RequestURI())
				mu.Unlock()
				if req.Method != http.MethodGet || req.Header.Get("User-Agent") != renderUserAgent {
					t.Errorf("unexpected request identity: %s %s", req.Method, req.Header.Get("User-Agent"))
				}
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				witness := `<main>Fixture content for policy checks.</main><script>fetch("/witness")</script>`
				switch req.URL.Path {
				case "/robots.txt":
					w.Header().Set("Content-Type", "text/plain")
					fmt.Fprintln(w, "User-agent: *\nDisallow: /denied")
				case "/page":
					fmt.Fprintln(w, `<main aria-busy="true">Loading the page</main><script src="/ledger.js"></script>`)
				case "/ledger.js":
					w.Header().Set("Content-Type", "application/javascript")
					fmt.Fprintln(w, `setTimeout(() => {
						const main = document.querySelector("main");
						main.textContent = "Rendered field ledger for the harbor.";
						main.removeAttribute("aria-busy");
					}, 425);`)
				case "/body":
					fmt.Fprintln(w, `<header>Harbor navigation</header><nav>Catalog and help</nav>
						<div id="report">Loading the page</div><p style="opacity:0">Unpainted text</p>
						<footer>Publisher navigation</footer><script src="/body.js"></script>`)
				case "/body.js":
					w.Header().Set("Content-Type", "application/javascript")
					fmt.Fprintln(w, `setTimeout(() => {
						document.querySelector("#report").innerHTML = "Rendered harbor evidence and <a href='/chart'>a chart</a>.";
					}, 425);`)
				case "/multiple-mains":
					fmt.Fprintln(w, `<main>The north channel opens today.</main><p hidden>Hidden reference.</p><main>The south channel remains closed.</main>`)
				case "/empty-main":
					fmt.Fprintln(w, `<main></main><article>Field measurements resumed Tuesday.</article>`)
				case "/nav-only":
					fmt.Fprintln(w, `<header>Publisher name and tagline</header>
						<div role="navigation">Browse documentation and examples</div>
						<ul><li><a href="/guides">All technical guides</a></li><li><a href="/news">Latest publication news</a></li></ul>
						<footer>More links and contacts</footer>`)
				case "/empty":
					fmt.Fprintln(w, `<body><p style="display:none">There is only unpainted text here.</p></body>`)
				case "/never-rendered":
					fmt.Fprintln(w, `<main>Loading the page</main>`)
				case "/late-child":
					fmt.Fprintln(w, `<main>Loading the page</main><script>setTimeout(() => {
						const link = document.createElement('link');
						link.rel = 'stylesheet';
						link.href = '/limited.css';
						document.head.appendChild(link);
					}, 300);</script>`)
				case "/header":
					w.Header().Set("X-No-AI", "true")
					fmt.Fprintln(w, witness)
				case "/meta":
					fmt.Fprintln(w, `<meta name="robots" content="noai">`+witness)
				case "/redirect":
					w.Header().Set("Location", "/witness")
					w.WriteHeader(http.StatusFound)
				case "/child":
					fmt.Fprintln(w, `<main>Stylesheet rate limit test page.</main><link href="/limited.css" rel="stylesheet">`)
				case "/limited.css":
					w.Header().Set("Retry-After", "30")
					w.Header().Set("Content-Type", "text/css")
					w.WriteHeader(http.StatusTooManyRequests)
				case "/off-origin":
					fmt.Fprintf(w, `<main>External script scope test page.</main><script src="%s/script.js"></script>`, peer.URL)
				case "/popup":
					fmt.Fprintf(w, `<main>Popup scope test page, external.</main><script>window.open(%q)</script>`, peer.URL+"/popup")
				case "/owned-popup":
					fmt.Fprintln(w, `<main>Popup scope test page, same origin.</main><script>window.open("/witness")</script>`)
				case "/socket":
					fmt.Fprintf(w, `<main>The WebSocket and worker control page.</main><script>
						try { new WebSocket(%q); } catch {}
						try { new Worker("/worker.js"); } catch {}
						try { new SharedWorker("/worker.js"); } catch {}
					</script>`, "ws"+strings.TrimPrefix(peer.URL, "http")+"/socket")
				default:
					t.Errorf("unexpected fixture request: %s", req.URL)
					w.WriteHeader(http.StatusNotFound)
				}
			}))

			got, err := (renderPolicy{testLoopback: true}).acquire(site.URL + check.path)
			site.Close()
			if check.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), check.wantErr) || got != "" {
					t.Errorf("capture = %q, %v, want %q", got, err, check.wantErr)
				}
			} else if err != nil || got != check.wantText {
				t.Errorf("capture = %q, %v, want %q", got, err, check.wantText)
			}
			mu.Lock()
			defer mu.Unlock()
			if !reflect.DeepEqual(ledger, check.wantGET) {
				t.Errorf("upstream GETs = %q, want %q", ledger, check.wantGET)
			}
		})
	}
}

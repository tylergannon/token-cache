package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/net/websocket"
)

//go:embed render_extract.js
var extractVisibleText string

type cdpParams map[string]any

type cdpController struct {
	ctx     context.Context
	ws      *websocket.Conn
	id      int
	replies map[int]func(json.RawMessage) error
	onEvent func(string, string, json.RawMessage) error
}

func (c *cdpController) send(session, method string, params cdpParams, receive func(json.RawMessage) error) error {
	if err := c.ctx.Err(); err != nil {
		return err
	}
	c.id++
	message := struct {
		ID      int       `json:"id"`
		Method  string    `json:"method"`
		Session string    `json:"sessionId,omitempty"`
		Params  cdpParams `json:"params,omitempty"`
	}{c.id, method, session, params}
	if err := websocket.JSON.Send(c.ws, message); err != nil {
		return fmt.Errorf("send %s to LightPanda: %w", method, err)
	}
	c.replies[c.id] = receive
	return nil
}

func (c *cdpController) step() error {
	if err := c.ctx.Err(); err != nil {
		return err
	}
	var message struct {
		ID      int             `json:"id"`
		Session string          `json:"sessionId"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
		Result  json.RawMessage `json:"result"`
		Error   *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := websocket.JSON.Receive(c.ws, &message); err != nil {
		return fmt.Errorf("read LightPanda CDP: %w", err)
	}
	if message.Error != nil {
		return fmt.Errorf("LightPanda CDP rejected a command: %s", message.Error.Message)
	}
	if message.Method != "" {
		return c.onEvent(message.Session, message.Method, message.Params)
	}
	receive, ok := c.replies[message.ID]
	if !ok || len(message.Result) == 0 {
		return errors.New("unexpected LightPanda CDP reply")
	}
	delete(c.replies, message.ID)
	if receive != nil {
		return receive(message.Result)
	}
	return nil
}

func (c *cdpController) until(done func() bool) error {
	for !done() {
		if err := c.step(); err != nil {
			return err
		}
	}
	return c.ctx.Err()
}

func (c *cdpController) call(session, method string, params cdpParams, result any) error {
	done := false
	err := c.send(session, method, params, func(raw json.RawMessage) error {
		done = true
		if result == nil {
			return nil
		}
		return json.Unmarshal(raw, result)
	})
	if err != nil {
		return err
	}
	if err := c.until(func() bool { return done }); err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}
	return nil
}

type cdpRender struct {
	cdp           *cdpController
	target        *url.URL
	rules         []robotRule
	session       string
	frame         string
	document      string
	documentOK    bool
	requestCount  int
	inFlight      map[string]cdpPause
	settledLoader string
}

type cdpFrame struct {
	ID       string `json:"id"`
	LoaderID string `json:"loaderId"`
	URL      string `json:"url"`
}

func renderCDP(ctx context.Context, ws *websocket.Conn, target *url.URL, rules []robotRule) (string, error) {
	c := &cdpController{ctx: ctx, ws: ws, replies: make(map[int]func(json.RawMessage) error)}
	r := &cdpRender{cdp: c, target: target, rules: rules, inFlight: make(map[string]cdpPause)}
	c.onEvent = r.event

	// Browser-level interception includes popup and worker HTTP traffic, even
	// before a new target could be attached. Both stages must be registered.
	patterns := []cdpParams{
		{"urlPattern": "*", "requestStage": "Request"},
		{"urlPattern": "*", "requestStage": "Response"},
	}
	if err := c.call("", "Fetch.enable", cdpParams{"patterns": patterns}, nil); err != nil {
		return "", err
	}
	var browser struct {
		ID string `json:"browserContextId"`
	}
	if err := c.call("", "Target.createBrowserContext", nil, &browser); err != nil {
		return "", err
	}
	if browser.ID == "" {
		return "", errors.New("LightPanda did not create a browser context")
	}
	var tab struct {
		ID string `json:"targetId"`
	}
	if err := c.call("", "Target.createTarget", cdpParams{"url": "about:blank", "browserContextId": browser.ID}, &tab); err != nil {
		return "", err
	}
	if tab.ID == "" {
		return "", errors.New("LightPanda did not create a rendering target")
	}
	var attached struct {
		Session string `json:"sessionId"`
	}
	if err := c.call("", "Target.attachToTarget", cdpParams{"targetId": tab.ID, "flatten": true}, &attached); err != nil {
		return "", err
	}
	if attached.Session == "" {
		return "", errors.New("LightPanda did not attach to the rendering target")
	}
	r.session = attached.Session
	initial, err := r.getFrame()
	if err != nil {
		return "", err
	}
	r.frame = initial.ID
	if r.frame == "" || initial.URL != "about:blank" {
		return "", errors.New("LightPanda did not start with a blank frame")
	}
	for _, command := range []struct {
		method string
		params cdpParams
	}{
		{"Page.enable", nil},
		{"Runtime.enable", nil},
		{"Page.setLifecycleEventsEnabled", cdpParams{"enabled": true}},
	} {
		if err := c.call(r.session, command.method, command.params, nil); err != nil {
			return "", err
		}
	}
	var nav struct {
		FrameID   string `json:"frameId"`
		LoaderID  string `json:"loaderId"`
		ErrorText string `json:"errorText"`
	}
	if err := c.call(r.session, "Page.navigate", cdpParams{"url": target.String()}, &nav); err != nil {
		return "", err
	}
	if nav.ErrorText != "" {
		return "", fmt.Errorf("LightPanda navigation failed: %s", nav.ErrorText)
	}
	if nav.FrameID != r.frame || nav.LoaderID == "" || !r.documentOK {
		return "", errors.New("LightPanda did not load the requested document")
	}
	if err := c.until(func() bool {
		return r.settledLoader == nav.LoaderID && len(r.inFlight) == 0 && len(c.replies) == 0
	}); err != nil {
		return "", fmt.Errorf("wait for LightPanda settled lifecycle: %w", err)
	}
	if err := r.verifyFrame(nav.LoaderID); err != nil {
		return "", err
	}
	body, err := r.capture()
	if err != nil {
		return "", err
	}
	if err := r.verifyFrame(nav.LoaderID); err != nil {
		return "", err
	}
	if len(r.inFlight) != 0 || len(c.replies) != 0 {
		return "", errors.New("LightPanda started more network activity during capture")
	}
	return body, nil
}

func (r *cdpRender) getFrame() (cdpFrame, error) {
	var response struct {
		Tree struct {
			Frame cdpFrame `json:"frame"`
		} `json:"frameTree"`
	}
	err := r.cdp.call(r.session, "Page.getFrameTree", nil, &response)
	return response.Tree.Frame, err
}

func (r *cdpRender) verifyFrame(loader string) error {
	frame, err := r.getFrame()
	if err != nil {
		return err
	}
	current, err := parseRenderURL(frame.URL)
	if err != nil || frame.ID != r.frame || frame.LoaderID != loader || !sameRenderDocument(current, r.target) {
		return errors.New("LightPanda reported a different document URL")
	}
	return nil
}

func (r *cdpRender) event(session, method string, params json.RawMessage) error {
	switch method {
	case "Fetch.requestPaused":
		if session != "" {
			return errors.New("LightPanda paused a request outside browser interception")
		}
		var pause cdpPause
		if err := json.Unmarshal(params, &pause); err != nil {
			return err
		}
		return r.onPause(pause)
	case "Runtime.exceptionThrown":
		if session == r.session {
			return errors.New("LightPanda reported an uncaught JavaScript exception")
		}
	case "Target.targetCrashed", "Inspector.targetCrashed", "Target.detachedFromTarget":
		return errors.New("LightPanda rendering target disconnected")
	case "Page.lifecycleEvent":
		if session == r.session {
			var lifecycle struct {
				FrameID  string `json:"frameId"`
				LoaderID string `json:"loaderId"`
				Name     string `json:"name"`
			}
			if err := json.Unmarshal(params, &lifecycle); err != nil {
				return err
			}
			if lifecycle.Name == "settled" && lifecycle.FrameID == r.frame {
				r.settledLoader = lifecycle.LoaderID
			}
		}
	}
	return nil
}

type cdpPause struct {
	ID      string `json:"requestId"`
	Network string `json:"networkId"`
	Frame   string `json:"frameId"`
	Kind    string `json:"resourceType"`
	Request struct {
		URL     string            `json:"url"`
		Method  string            `json:"method"`
		Headers map[string]string `json:"headers"`
	} `json:"request"`
	Status  int    `json:"responseStatusCode"`
	Error   string `json:"responseErrorReason"`
	Headers []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	} `json:"responseHeaders"`
}

func (r *cdpRender) onPause(p cdpPause) error {
	params := cdpParams{"requestId": p.ID}
	if p.ID == "" || p.Network == "" {
		return errors.New("LightPanda paused an unidentified request")
	}
	if p.Status == 0 && p.Error == "" {
		if err := r.allowRequest(p); err != nil {
			return r.refuse(p, err)
		}
		r.inFlight[p.Network] = p
		r.requestCount++
		return r.cdp.send("", "Fetch.continueRequest", params, nil)
	}

	request, ok := r.inFlight[p.Network]
	if !ok || request.Request.URL != p.Request.URL || request.Kind != p.Kind || request.Frame != p.Frame {
		return r.refuse(p, errors.New("response has no matching authorized request"))
	}
	if p.Error != "" {
		return r.refuse(p, fmt.Errorf("network failure (%s)", p.Error))
	}
	headers := make(http.Header, len(p.Headers))
	for _, header := range p.Headers {
		headers.Add(header.Name, header.Value)
	}
	if err := validateRenderResponse(p.Status, headers); err != nil {
		return r.refuse(p, err)
	}
	if disposition := headers.Get("Content-Disposition"); disposition != "" {
		if mode, _, _ := mime.ParseMediaType(disposition); mode != "inline" {
			return r.refuse(p, errors.New("download or unsupported Content-Disposition"))
		}
	}
	mediaType, mediaParams, _ := mime.ParseMediaType(headers.Get("Content-Type"))
	if p.Kind == "Document" && (p.Network != r.document || mediaType != "text/html") {
		return r.refuse(p, errors.New("expected the exact document with media type text/html"))
	}
	if mediaType != "text/html" {
		return r.release(p)
	}
	if charset := mediaParams["charset"]; charset != "" && !strings.EqualFold(charset, "utf-8") {
		return r.refuse(p, errors.New("HTML declares a non-UTF-8 charset"))
	}
	return r.cdp.send("", "Fetch.getResponseBody", params, func(result json.RawMessage) error {
		var payload struct {
			Body    string `json:"body"`
			Encoded bool   `json:"base64Encoded"`
		}
		if err := json.Unmarshal(result, &payload); err != nil {
			return err
		}
		body, err := base64.StdEncoding.DecodeString(payload.Body)
		if err != nil || !payload.Encoded || len(body) > renderMaxBytes || !utf8.Valid(body) || bytes.IndexByte(body, 0) >= 0 {
			return r.refuse(p, errors.New("HTML response exceeds the size or UTF-8 limits"))
		}
		if err := checkHTMLPolicy(body); err != nil {
			return r.refuse(p, err)
		}
		if p.Network == r.document {
			r.documentOK = true
		}
		return r.release(p)
	})
}

func (r *cdpRender) allowRequest(p cdpPause) error {
	target, err := parseRenderURL(p.Request.URL)
	if err != nil || !sameRenderOrigin(target, r.target) {
		return errors.New("off-origin browser request blocked")
	}
	if p.Frame != r.frame || p.Frame == "" {
		return errors.New("browser request outside the owned frame blocked")
	}
	if p.Request.Method != http.MethodGet {
		return errors.New("browser request is not a GET")
	}
	for name := range p.Request.Headers {
		switch strings.ToLower(name) {
		case "upgrade", "authorization", "proxy-authorization":
			return fmt.Errorf("browser request with %s header blocked", name)
		}
	}
	if r.requestCount >= renderRequests-1 {
		return fmt.Errorf("browser request budget exhausted (%d upstream requests including robots.txt)", renderRequests)
	}
	if !robotsAllow(r.rules, target) {
		return errors.New("robots.txt disallows browser request")
	}
	if p.Kind == "Document" {
		if r.document != "" || !sameRenderDocument(target, r.target) {
			return errors.New("browser navigation outside the exact document blocked")
		}
		r.document = p.Network
	} else if !r.documentOK {
		return errors.New("browser resource requested before document validation")
	}
	return nil
}

func (r *cdpRender) refuse(p cdpPause, reason error) error {
	// The process is killed while interception is still enabled, even if the
	// refusal command cannot be delivered or the remote end closes first.
	_ = r.cdp.send("", "Fetch.failRequest", cdpParams{"requestId": p.ID, "errorReason": "Aborted"}, nil)
	return fmt.Errorf("LightPanda %s request refused: %w", p.Kind, reason)
}

func (r *cdpRender) release(p cdpPause) error {
	return r.cdp.send("", "Fetch.continueResponse", cdpParams{"requestId": p.ID}, func(json.RawMessage) error {
		delete(r.inFlight, p.Network)
		return nil
	})
}

func (r *cdpRender) capture() (string, error) {
	var world struct {
		Context int `json:"executionContextId"`
	}
	if err := r.cdp.call(r.session, "Page.createIsolatedWorld", cdpParams{
		"frameId": r.frame, "worldName": "token-cache-evidence",
	}, &world); err != nil {
		return "", err
	}
	if world.Context == 0 {
		return "", errors.New("LightPanda did not create an evidence extraction context")
	}
	tick := time.NewTicker(80 * time.Millisecond)
	defer tick.Stop()
	var incomplete incompleteRender
	for {
		body, err := r.captureVisible(world.Context, false)
		if errors.Is(err, errNoSubstantiveText) {
			body, err = r.captureVisible(world.Context, true)
		}
		if err == nil {
			return body, nil
		}
		if !errors.As(err, &incomplete) {
			if incomplete != "" && (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded)) {
				return "", fmt.Errorf("LightPanda timed out waiting for visible page text: %w", incomplete)
			}
			return "", err
		}
		// The native settled lifecycle does not cover every application timer.
		// Fetch remains enabled and paused events are handled on every CDP call.
		select {
		case <-tick.C:
		case <-r.cdp.ctx.Done():
			if errors.Is(r.cdp.ctx.Err(), context.DeadlineExceeded) {
				return "", fmt.Errorf("LightPanda timed out waiting for visible page text: %w", incomplete)
			}
			return "", r.cdp.ctx.Err()
		}
	}
}

type incompleteRender string

func (err incompleteRender) Error() string { return string(err) }

var errNoSubstantiveText = incompleteRender("LightPanda returned no substantive visible page text")

func (r *cdpRender) captureVisible(contextID int, fallback bool) (string, error) {
	var evaluated struct {
		Result struct {
			Value struct {
				State    string  `json:"state"`
				Text     string  `json:"text"`
				Unlinked *string `json:"unlinked"`
			} `json:"value"`
		} `json:"result"`
		Exception json.RawMessage `json:"exceptionDetails"`
	}
	if err := r.cdp.call(r.session, "Runtime.evaluate", cdpParams{
		"expression": extractVisibleText + "(" + strconv.FormatBool(fallback) + ")",
		"contextId":  contextID, "returnByValue": true,
	}, &evaluated); err != nil {
		return "", err
	}
	if len(evaluated.Exception) != 0 && string(evaluated.Exception) != "null" {
		return "", errors.New("LightPanda could not read the visible page text")
	}
	capture := evaluated.Result.Value
	switch capture.State {
	case "empty":
		return "", errNoSubstantiveText
	case "busy":
		return "", incompleteRender("LightPanda returned incomplete page content marked busy")
	case "oversized":
		return "", errors.New("rendered page text exceeds the 1 MiB limit")
	}
	body := capture.Text
	if len(body) > renderMaxBytes || !utf8.ValidString(body) || strings.ContainsRune(body, 0) {
		return "", errors.New("LightPanda did not return a bounded UTF-8 text capture")
	}
	if !substantiveMainText(body) || (capture.Unlinked != nil && !substantiveMainText(*capture.Unlinked)) {
		return "", errNoSubstantiveText
	}
	return strings.TrimSpace(body), nil
}

package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"example.com/token-cache/internal/cache"
)

const previewLength = 1000
const maxTextSize = 8 << 20

func (call invocation) execute() (any, int) {
	if call.group == "settings" {
		return result{"root": call.root, "rootPrecedence": "--root, then TOKEN_CACHE_ROOT, then the macOS default library", "refresh": "metadata only", "acquisition": "local originals and text, LightPanda rendering for eligible and authorized public HTTPS pages, and video references", "portability": "one topic per folder"}, 0
	}
	if problem := call.validate(); problem != "" {
		return call.usageError(problem)
	}

	store := cache.New(call.root)
	library, err := store.Apply(cache.Request{Action: "list"})
	if err != nil {
		return call.failure(err, "Check the library path and that its topic manifests and source catalogs are readable.", call.hint("settings", "show"))
	}
	if call.spec == nil && call.text() {
		id := latestEvidenceTopic(library.Topics)
		if id != "" && id != library.SelectedID {
			library, err = store.Apply(cache.Request{Action: "list", ID: id})
			if err != nil {
				return call.failure(err, call.hint("topic", "list"))
			}
		}
		return call.topicTreeView(library, "", true), 0
	}
	if call.spec == nil || call.spec.group == "topic" {
		return call.topic(store, library)
	}

	topic, snapshot, err := call.selectTopic(store, library.Topics, call.args[0])
	if err != nil {
		return call.failure(err, call.hint("topic", "list"))
	}
	switch call.group {
	case "source":
		return call.source(store, topic, snapshot)
	case "index":
		return call.index(store, topic, snapshot)
	case "policy":
		return call.policy(store, topic)
	default:
		return call.usageError("Select a command.")
	}
}

func (call invocation) validate() string {
	if call.spec == nil {
		return ""
	}
	if value, exists := call.values["fields"]; exists {
		known := topicFields
		if call.group == "source" {
			known = sourceFields
		}
		for _, field := range splitFields(value) {
			if !slices.Contains(known, field) {
				return fmt.Sprintf("Unknown field %q. Available fields: %s.", field, strings.Join(known, ", "))
			}
		}
	}
	switch call.spec.group + " " + call.spec.action {
	case "source list":
		if kind, exists := call.values["kind"]; exists && !validKind(kind) {
			return "--kind must be text, local, web, or video."
		}
	case "source add":
		return call.validateAdd()
	case "policy set":
		_, hasCadence := call.values["cadence"]
		_, hasLimit := call.values["rate-limit"]
		if !hasCadence && !hasLimit {
			return "Provide --cadence, --rate-limit, or both."
		}
	}
	return ""
}

var timestampPattern = regexp.MustCompile(`^(?:[0-9]+:)?[0-9]{1,2}:[0-5][0-9]$`)

func (call invocation) validateAdd() string {
	kind := call.values["kind"]
	if !validKind(kind) {
		return "--kind is required. Choose text, local, web, or video."
	}
	if strings.TrimSpace(call.values["title"]) == "" {
		return "--title is required."
	}
	inapplicable := map[string][]string{
		"text":  {"url", "timestamp", "frame"},
		"local": {"url", "reference", "timestamp", "frame"},
		"web":   {"file", "reference", "timestamp", "frame"},
		"video": {"file", "reference"},
	}
	for _, flag := range inapplicable[kind] {
		if _, present := call.values[flag]; present {
			return fmt.Sprintf("--%s does not apply to %s sources.", flag, kind)
		}
	}
	if kind == "text" && call.values["file"] == "" && strings.TrimSpace(call.values["note"]) == "" {
		return "A text source needs --file or --note."
	}
	if kind == "local" && call.values["file"] == "" {
		return "A local original needs --file."
	}
	if (kind == "web" || kind == "video") && strings.TrimSpace(call.values["url"]) == "" {
		return "Web and video sources need --url."
	}
	if kind == "video" && !timestampPattern.MatchString(strings.TrimSpace(call.values["timestamp"])) {
		return "Video sources need --timestamp in MM:SS or H:MM:SS format (for example 01:40)."
	}
	return ""
}

func validKind(value string) bool {
	return value == "text" || value == "local" || value == "web" || value == "video"
}

func (call invocation) failure(err error, help ...string) (result, int) {
	return result{"error": err.Error(), "help": help}, 1
}

func (call invocation) topic(store *cache.Store, library cache.Snapshot) (any, int) {
	var action string
	if call.spec != nil {
		action = call.spec.action
	}
	if action == "" || action == "list" {
		return call.topicList(library, action == "")
	}
	req := cache.Request{Action: action, Name: call.values["name"]}
	switch action {
	case "create":
		req.Name = call.args[0]
		if parentID, exists := call.values["parent"]; exists {
			topic, err := findTopic(library.Topics, parentID)
			if err != nil {
				return call.failure(err, call.hint("topic", "list"))
			}
			req.ParentID = topic.ID
		}
	case "import":
		req.Path = call.args[0]
	default:
		topic, err := findTopic(library.Topics, call.args[0])
		if err != nil {
			return call.failure(err, call.hint("topic", "list"))
		}
		req.ID = topic.ID
		if action == "view" {
			if call.text() {
				return call.topicView(topic, library.Topics, ""), 0
			}
			return result{
				"topic": topicDetails(topic, library.Topics),
				"help": []string{
					call.command("source list", nil, call.args[0]),
					call.hint("index", "view", shellArg(call.args[0])),
					call.command("policy view", nil, call.args[0]),
				},
			}, 0
		}
		if action == "export" {
			req.Path = call.args[1]
		}
	}

	snapshot, err := store.Apply(req)
	if err != nil {
		help := call.hint("topic", action, "--help")
		if action == "import" {
			help = "Choose a portable folder containing topic.json, sources.json, and library/."
		}
		if action == "export" && errors.Is(err, fs.ErrExist) {
			help = call.hint("topic", "export", shellArg(call.args[0]), "'<new-folder>'")
		}
		return call.failure(err, help)
	}
	topic := selectedTopic(snapshot)
	if action == "export" {
		return result{
			"exported": snapshot.ExportPath, "topicID": req.ID, "message": snapshot.Message,
			"help": []string{call.hintWithRoot("<destination-library>", "topic", "import", shellArg(snapshot.ExportPath))},
		}, 0
	}
	if call.text() {
		return call.topicView(topic, snapshot.Topics, snapshot.Message), 0
	}
	return result{
		"topic":   topicDetails(topic, snapshot.Topics),
		"message": snapshot.Message,
		"help": []string{
			call.hint("source", "add", "--help"),
			call.hint("topic", "create", "'<subtopic>'", "--parent", topic.ID),
		},
	}, 0
}

func findTopic(topics []cache.Topic, selector string) (cache.Topic, error) {
	if index := slices.IndexFunc(topics, func(topic cache.Topic) bool { return topic.ID == selector }); index != -1 {
		return topics[index], nil
	}
	byID := topicsByID(topics)
	matches := []cache.Topic{}
	for _, topic := range topics {
		if topic.Name == selector || topicPath(topic, byID) == selector {
			matches = append(matches, topic)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return cache.Topic{}, fmt.Errorf("no topic matches %q", selector)
	default:
		return cache.Topic{}, fmt.Errorf("topic %q is ambiguous; use an exact ID from topic list", selector)
	}
}

func topicsByID(topics []cache.Topic) map[string]cache.Topic {
	byID := make(map[string]cache.Topic, len(topics))
	for _, topic := range topics {
		byID[topic.ID] = topic
	}
	return byID
}

func topicPath(topic cache.Topic, byID map[string]cache.Topic) string {
	parts := []string{topic.Name}
	seen := map[string]bool{topic.ID: true}
	for parentID := topic.ParentID; parentID != "" && !seen[parentID]; {
		ancestor, found := byID[parentID]
		if !found {
			break
		}
		seen[parentID] = true
		parts = append(parts, ancestor.Name)
		parentID = ancestor.ParentID
	}
	slices.Reverse(parts)
	return strings.Join(parts, "/")
}

func (call invocation) selectTopic(store *cache.Store, topics []cache.Topic, selector string) (cache.Topic, cache.Snapshot, error) {
	topic, err := findTopic(topics, selector)
	if err != nil {
		return cache.Topic{}, cache.Snapshot{}, err
	}
	snapshot, err := store.Apply(cache.Request{Action: "list", ID: topic.ID})
	if err != nil {
		return cache.Topic{}, cache.Snapshot{}, err
	}
	if snapshot.SelectedID != topic.ID {
		return cache.Topic{}, cache.Snapshot{}, fmt.Errorf("topic %q is no longer available", selector)
	}
	return selectedTopic(snapshot), snapshot, nil
}

func selectedTopic(snapshot cache.Snapshot) cache.Topic {
	for _, topic := range snapshot.Topics {
		if topic.ID == snapshot.SelectedID {
			return topic
		}
	}
	return cache.Topic{}
}

func (call invocation) source(store *cache.Store, topic cache.Topic, snapshot cache.Snapshot) (any, int) {
	switch call.spec.action {
	case "list":
		return call.sourceList(topic, snapshot)
	case "view":
		return call.sourceView(topic, snapshot, false)
	case "derive":
		return call.deriveVideo(store, topic, snapshot)
	}
	ref := call.values["url"]
	if call.values["kind"] == "text" {
		ref = call.values["reference"]
	}
	request := cache.Request{
		Action: "add", ID: topic.ID, Kind: call.values["kind"], Title: call.values["title"],
		Reference: ref, Note: call.values["note"], Path: call.values["file"],
		Timestamp: call.values["timestamp"], ImagePath: call.values["frame"],
	}
	if request.Kind == "web" {
		body, err := acquireRenderedWeb(ref)
		if err != nil {
			return call.failure(err, call.hint("source", "add", "--help"))
		}
		request.RenderedText = body
	}
	update, err := store.Apply(request)
	if err != nil {
		return call.failure(err, call.hint("source", "add", "--help"))
	}
	source := update.Sources[len(update.Sources)-1]
	if call.text() {
		var out strings.Builder
		fmt.Fprintf(&out, "Saved %s · %s\n%s\n", label(source.Title), evidenceKind(source), indexStatus(selectedTopic(update).IndexState))
		if request.RenderedText != "" {
			fmt.Fprintln(&out, "Stored rendered main text.")
		}
		next(&out, "Build the index", call.command("index build", nil, call.args[0]))
		return textView(out.String()), 0
	}
	return result{
		"source":     sourceFieldsFor(source, []string{"id", "title", "kind", "reference", "timestamp", "file", "image"}),
		"topicID":    topic.ID,
		"message":    update.Message,
		"indexState": selectedTopic(update).IndexState,
		"help":       []string{call.hint("index", "build", shellArg(call.args[0]))},
	}, 0
}

func (call invocation) index(store *cache.Store, topic cache.Topic, snapshot cache.Snapshot) (any, int) {
	rebuild := call.command("index build", nil, call.args[0])
	switch call.spec.action {
	case "build":
		updated, err := store.Apply(cache.Request{Action: "index", ID: topic.ID})
		if err != nil {
			return call.failure(err, call.command("topic view", nil, call.args[0]))
		}
		if call.text() {
			var out strings.Builder
			fmt.Fprintf(&out, "Index built for %s · %s\n", label(call.args[0]), quantity(len(updated.Sources), "citation"))
			next(&out, "Read the index", call.command("index view", nil, call.args[0]))
			return textView(out.String()), 0
		}
		return result{
			"topicID": topic.ID, "index": indexDetails(selectedTopic(updated)), "message": updated.Message,
			"help": []string{call.hint("index", "view", shellArg(call.args[0]))},
		}, 0
	case "view":
		if call.text() {
			return call.indexView(topic, snapshot), 0
		}
		data := indexDetails(topic)
		if topic.IndexState == "missing" {
			return result{"index": data, "message": "This topic has no index yet.", "help": []string{rebuild}}, 0
		}
		preview, total := bodyPreview(snapshot.Index, call.values["full"] == "true")
		data["markdown"] = preview
		hints := []string{}
		if topic.IndexState == "stale" && topic.IndexArtifactError == "" {
			hints = append(hints, rebuild)
		}
		if topic.IndexState == "current" && topic.SourceCount != 0 {
			hints = append(hints, call.hint("index", "follow", shellArg(call.args[0]), "'<source-id-or-title>'"))
		}
		if total != 0 {
			data["markdownCharacters"] = total
			hints = append(hints, call.hint("index", "view", shellArg(call.args[0]), "--full"))
		}
		return result{"index": data, "help": hints}, 0
	default:
		if topic.IndexArtifactError != "" {
			return call.failure(fmt.Errorf("the index is stale: %s", topic.IndexArtifactError))
		}
		if topic.IndexState != "current" {
			return call.failure(fmt.Errorf("the index is %s; build it before following citations", topic.IndexState), rebuild)
		}
		return call.sourceView(topic, snapshot, true)
	}
}

func (call invocation) policy(store *cache.Store, topic cache.Topic) (any, int) {
	data := result{"topicID": topic.ID}
	if call.spec.action == "set" {
		cadence, changeCadence := call.values["cadence"]
		rateLimit, changeLimit := call.values["rate-limit"]
		updated, err := store.Apply(cache.Request{
			Action: "metadata", ID: topic.ID, Cadence: cadence, RateLimit: rateLimit,
			KeepCadence: !changeCadence, KeepRateLimit: !changeLimit,
		})
		if err != nil {
			return call.failure(err, call.command("policy view", nil, call.args[0]))
		}
		topic = selectedTopic(updated)
		data["message"] = updated.Message
	}
	if call.text() {
		message, _ := data["message"].(string)
		return call.policyView(topic, message), 0
	}
	data["policy"] = policyDetails(topic)
	return data, 0
}

func findSource(sources []cache.Source, selector string) (cache.Source, error) {
	if index := slices.IndexFunc(sources, func(source cache.Source) bool { return source.ID == selector }); index != -1 {
		return sources[index], nil
	}
	matches := []cache.Source{}
	for _, source := range sources {
		if source.Title == selector {
			matches = append(matches, source)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return cache.Source{}, fmt.Errorf("no source matches %q in this topic", selector)
	default:
		return cache.Source{}, fmt.Errorf("source title %q is ambiguous; use an exact ID from source list", selector)
	}
}

func (call invocation) sourceView(topic cache.Topic, snapshot cache.Snapshot, citation bool) (any, int) {
	source, err := findSource(snapshot.Sources, call.args[1])
	if err != nil {
		return call.failure(err, call.command("source list", nil, call.args[0]))
	}
	content := sourceFieldsFor(source, []string{"id", "title", "kind", "reference", "timestamp", "file", "image"})
	data := result{"topicID": topic.ID, "source": content}
	if citation {
		data["indexPath"] = filepath.Join(topic.Path, "index", "README.md")
	}
	if call.spec.action == "derive" {
		data["indexState"] = topic.IndexState
	}
	showFull := call.values["full"] == "true"
	truncated := false
	var text string
	if source.File != "" && source.Kind != "local" {
		text, err = readStoredText(topic.Path, source.File)
		if err != nil {
			return call.failure(fmt.Errorf("could not read the source's stored text: %w", err), call.command("topic view", nil, call.args[0]))
		}
		preview, total := bodyPreview(text, showFull)
		content["text"] = preview
		if total != 0 {
			content["textCharacters"] = total
			truncated = true
		}
	}
	if source.Video != nil {
		if err := source.CheckVideoDerivativeFiles(topic.Path); err != nil {
			return call.failure(err)
		}
		video := source.Video
		transcript := filepath.Join(topic.Path, video.TranscriptPath())
		body, err := readStoredText(topic.Path, transcript)
		if err != nil {
			return call.failure(fmt.Errorf("could not read the stored transcript: %w", err))
		}
		frames := make([]result, 0, len(video.FrameTimesMS))
		for _, at := range video.FrameTimesMS {
			frames = append(frames, result{"timeMS": at, "timestamp": cache.VideoTime(at),
				"file": filepath.Join(topic.Path, video.FramePath(at))})
		}
		content["derivatives"] = result{"transcript": transcript, "frames": frames, "sourceSHA256": video.SourceSHA256}
		preview, total := bodyPreview(body, showFull)
		content["transcriptText"] = preview
		if total != 0 {
			content["transcriptTextCharacters"] = total
			truncated = true
		}
	}
	// A file import uses its original preview as the note when no annotation
	// was supplied. Keep independently supplied annotations without duplicating text.
	if source.Note != "" && !sameAsStoredPreview(source.Note, text) {
		note, total := bodyPreview(source.Note, showFull)
		content["note"] = note
		if total != 0 {
			content["noteCharacters"] = total
			truncated = true
		}
	}
	if truncated {
		action := []string{call.group, call.spec.action}
		if call.spec.action == "derive" {
			action = []string{"source", "view"}
		}
		data["help"] = []string{call.hint(action[0], action[1], shellArg(call.args[0]), shellArg(call.args[1]), "--full")}
	}
	if call.text() {
		return call.sourceDetailView(topic, source, content, truncated, citation), 0
	}
	return data, 0
}

func readStoredText(topic, path string) (string, error) {
	name, err := filepath.Rel(topic, path)
	if err != nil || !filepath.IsLocal(name) || !strings.HasPrefix(name, "library"+string(filepath.Separator)) {
		return "", errors.New("the text is outside the topic library")
	}
	root, err := os.OpenRoot(topic)
	if err != nil {
		return "", err
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > maxTextSize {
		return "", errors.New("expected local text no larger than 8 MB")
	}
	file, err := root.Open(name)
	if err != nil {
		return "", err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxTextSize+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxTextSize || !utf8.Valid(data) {
		return "", errors.New("expected UTF-8 text no larger than 8 MB")
	}
	return string(data), nil
}

func sameAsStoredPreview(note, text string) bool {
	const marker = "\n\n[Preview. Open the local file for the rest.]"
	prefix, isPreview := strings.CutSuffix(note, marker)
	return note == text || (isPreview && len(prefix) >= 4093 && strings.HasPrefix(text, prefix))
}

func bodyPreview(body string, showFull bool) (string, int) {
	size := utf8.RuneCountInString(body)
	if showFull || size <= previewLength {
		return body, 0
	}
	return string([]rune(body)[:previewLength]) + "…", size
}

func splitFields(raw string) []string {
	items := strings.Split(raw, ",")
	for index := range items {
		items[index] = strings.TrimSpace(items[index])
	}
	return items
}

func (call invocation) rowsLimit() int {
	if raw, ok := call.values["limit"]; ok {
		n, _ := strconv.Atoi(raw)
		return n
	}
	return 100
}

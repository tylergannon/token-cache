package main

import (
	"fmt"
	"strings"
	"unicode"

	"example.com/token-cache/internal/cache"
)

func (call invocation) sourceListView(topic cache.Topic, snapshot cache.Snapshot) textView {
	var out strings.Builder
	path := topicPath(topic, topicsByID(snapshot.Topics))
	kind := call.values["kind"]
	filtered := make([]cache.Source, 0, len(snapshot.Sources))
	for _, source := range snapshot.Sources {
		if kind == "" || source.Kind == kind {
			filtered = append(filtered, source)
		}
	}
	fmt.Fprintf(&out, "%s · %s\n", label(path), quantity(len(filtered), "source"))
	hasPolicy := topic.Cadence != "" || topic.RateLimit != ""
	if hasPolicy {
		fmt.Fprintln(&out, policyLine(topic))
	}
	if kind != "" {
		fmt.Fprintf(&out, "Showing %s sources only.\n", kind)
	}
	visible := filtered
	if limit := call.rowsLimit(); limit > 0 && len(visible) > limit {
		visible = visible[:limit]
	}
	selector := executableSelector(topic, snapshot.Topics)
	if len(visible) == 0 {
		next(&out, "No matching sources. See how to add one", call.command("source add", []string{"--manual"}, selector))
	} else {
		writeEvidenceRows(&out, visible)
		call.evidenceNext(&out, "source view", selector, visible, snapshot.Sources)
	}
	if len(visible) < len(filtered) {
		options := []string{"--limit", "0"}
		if kind != "" {
			options = append(options, "--kind", shellArg(kind))
		}
		next(&out, "Show all "+quantity(len(filtered), "source"), call.command("source list", options, selector))
	}
	if !hasPolicy {
		next(&out, "See topic details and refresh policy", call.command("topic view", nil, selector))
	}
	return textView(out.String())
}

func writeEvidenceRows(out *strings.Builder, sources []cache.Source) {
	for _, source := range sources {
		fmt.Fprintf(out, "  %s — %s\n", label(source.Title), evidenceKind(source))
	}
}

func evidenceKind(source cache.Source) string {
	kind := label(source.Kind)
	if source.Timestamp != "" {
		kind += " at " + label(source.Timestamp)
	}
	if source.Image != "" {
		kind += " · saved frame"
	} else if source.Kind == "local" && source.File != "" {
		kind += " · stored original"
	} else if source.Kind == "text" && source.File != "" {
		kind += " · stored locally"
	}
	return kind
}

func (call invocation) evidenceNext(out *strings.Builder, verb, selector string, visible, all []cache.Source) {
	chosen := visible[0]
	for _, source := range visible {
		if source.Image != "" {
			chosen = source
			break
		}
	}
	next(out, "Inspect "+label(chosen.Title), call.command(verb, nil, selector, executableSource(chosen, all)))
}

func (call invocation) indexView(topic cache.Topic, snapshot cache.Snapshot) textView {
	var out strings.Builder
	path := topicPath(topic, topicsByID(snapshot.Topics))
	fmt.Fprintf(&out, "%s · %s\n", label(path), indexStatus(topic.IndexState))
	if topic.IndexArtifactError != "" {
		fmt.Fprintf(&out, "\n%s", readableBody(snapshot.Index))
		return textView(out.String())
	}
	selector := executableSelector(topic, snapshot.Topics)
	if topic.IndexState != "current" {
		next(&out, "Build the index before following citations", call.command("index build", nil, selector))
	} else {
		sources := snapshot.Sources
		fmt.Fprintln(&out, quantity(len(sources), "citation"))
		if len(sources) > 20 {
			sources = sources[:20]
		}
		writeEvidenceRows(&out, sources)
		if len(sources) > 0 {
			call.evidenceNext(&out, "index follow", selector, sources, snapshot.Sources)
		}
		if len(sources) < len(snapshot.Sources) {
			fmt.Fprintf(&out, "\nShowing %d of %d citation titles.\n", len(sources), len(snapshot.Sources))
		}
	}
	if snapshot.Index != "" {
		if call.values["full"] == "true" {
			fmt.Fprintf(&out, "\n%s", readableBody(snapshot.Index))
		} else {
			next(&out, "Read the Markdown index", call.command("index view", []string{"--full"}, selector))
		}
	}
	return textView(out.String())
}

func (call invocation) sourceDetailView(topic cache.Topic, source cache.Source, content result, truncated, citation bool) textView {
	var out strings.Builder
	fmt.Fprintf(&out, "%s · %s\nTopic %s\n", label(source.Title), evidenceKind(source), label(call.args[0]))
	if source.Reference != "" {
		fmt.Fprintf(&out, "Reference %s\n", label(source.Reference))
	}
	if source.Image != "" {
		fmt.Fprintf(&out, "Saved frame %s\n", label(shortPath(source.Image)))
	}
	if source.File != "" {
		if source.Kind == "local" {
			fmt.Fprintf(&out, "Stored original %s\n", label(shortPath(source.File)))
		} else {
			fmt.Fprintf(&out, "Stored text %s\n", label(shortPath(source.File)))
		}
	}
	if citation {
		fmt.Fprintf(&out, "Current index %s/index/README.md\n", label(shortPath(topic.Path)))
	}
	if video, ok := content["derivatives"].(result); ok {
		fmt.Fprintf(&out, "Timestamped transcript %s\n", label(shortPath(video["transcript"].(string))))
		for _, frame := range video["frames"].([]result) {
			fmt.Fprintf(&out, "Still at %s %s\n", frame["timestamp"], label(shortPath(frame["file"].(string))))
		}
	}
	for _, key := range []string{"note", "text", "transcriptText"} {
		if body, exists := content[key].(string); exists {
			fmt.Fprintf(&out, "\n%s\n", readableBody(body))
			if total, truncated := content[key+"Characters"].(int); truncated {
				fmt.Fprintf(&out, "(Preview of %d characters)\n", total)
			}
		}
	}
	if truncated {
		verb := call.group + " " + call.spec.action
		if call.spec.action == "derive" {
			verb = "source view"
		}
		next(&out, "Read the full source", call.command(verb, []string{"--full"}, call.args...))
	}
	if call.spec.action == "derive" && topic.IndexState != "current" {
		next(&out, "Build the index to publish the derivative citations", call.command("index build", nil, call.args[0]))
	}
	return textView(out.String())
}

func readableBody(value string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return '�'
		}
		return r
	}, value)
}

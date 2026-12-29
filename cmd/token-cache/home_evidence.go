package main

import (
	"fmt"
	"strings"
	"time"

	"example.com/token-cache/internal/cache"
)

func latestEvidenceTopic(topics []cache.Topic) string {
	var id string
	var newest time.Time
	for _, topic := range topics {
		if topic.SourceCount == 0 {
			continue
		}
		refreshed, _ := time.Parse(time.RFC3339Nano, topic.Refreshed)
		if id == "" || refreshed.After(newest) {
			id = topic.ID
			newest = refreshed
		}
	}
	return id
}

func (call invocation) homeEvidence(out *strings.Builder, topic cache.Topic, library cache.Snapshot) {
	path := topicPath(topic, topicsByID(library.Topics))
	fmt.Fprintf(out, "\nRecent evidence in %s", label(path))
	if refreshed, err := time.Parse(time.RFC3339Nano, topic.Refreshed); err == nil {
		fmt.Fprintf(out, " · Sources updated %s", refreshed.UTC().Format(time.DateOnly))
	}
	fmt.Fprintln(out)
	fmt.Fprintln(out, policyLine(topic))

	// Show the newest saved frame when available. Fill the remaining preview
	// with recent evidence, without reading stored bodies or attaching images.
	sources := library.Sources
	featured := len(sources) - 1
	for i := len(sources) - 1; i >= 0; i-- {
		if sources[i].Image != "" {
			featured = i
			break
		}
	}
	source := sources[featured]
	fmt.Fprintf(out, "  %s — %s\n", label(source.Title), evidenceKind(source))
	if source.Reference != "" {
		fmt.Fprintf(out, "    Reference %s\n", label(source.Reference))
	}
	if source.Image != "" {
		fmt.Fprintf(out, "    Saved frame %s\n", label(shortPath(source.Image)))
	}
	if source.File != "" {
		fmt.Fprintf(out, "    Stored text %s\n", label(shortPath(source.File)))
	}
	if note := strings.Join(strings.Fields(source.Note), " "); note != "" {
		runes := []rune(note)
		if len(runes) > 160 {
			note = string(runes[:160]) + "…"
		}
		fmt.Fprintf(out, "    %s\n", label(note))
	}

	shown := 1
	for i := len(sources) - 1; i >= 0 && shown < 3; i-- {
		if i != featured {
			fmt.Fprintf(out, "  %s — %s\n", label(sources[i].Title), evidenceKind(sources[i]))
			shown++
		}
	}
	selector := executableSelector(topic, library.Topics)
	if topic.IndexState == "current" {
		next(out, "Follow the citation for "+label(source.Title), call.command("index follow", nil, selector, executableSource(source, sources)))
	} else {
		next(out, "Inspect "+label(source.Title), call.command("source view", nil, selector, executableSource(source, sources)))
		next(out, "Build the index for this topic", call.command("index build", nil, selector))
	}
	if shown < len(sources) {
		next(out, "Browse all "+quantity(len(sources), "source")+" in this topic", call.command("source list", nil, selector))
	}
}

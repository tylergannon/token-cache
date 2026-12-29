package main

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"example.com/token-cache/internal/cache"
)

type textView string

func (call invocation) text() bool { return call.values["format"] == "" }

func (call invocation) command(action string, options []string, selectors ...string) string {
	args := append(strings.Fields(action), options...)
	for _, value := range selectors {
		if strings.HasPrefix(value, "-") {
			args = append(args, "--")
			break
		}
	}
	for _, value := range selectors {
		args = append(args, shellArg(value))
	}
	return call.hint(args...)
}

func executableSelector(topic cache.Topic, topics []cache.Topic) string {
	path := topicPath(topic, topicsByID(topics))
	match, err := findTopic(topics, path)
	if err == nil && match.ID == topic.ID {
		return path
	}
	return topic.ID
}

func executableSource(source cache.Source, sources []cache.Source) string {
	match, err := findSource(sources, source.Title)
	if err == nil && match.ID == source.ID {
		return source.Title
	}
	return source.ID
}

func label(value string) string {
	if strings.ContainsFunc(value, unicode.IsControl) {
		return strconv.Quote(value)
	}
	return value
}

func quantity(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}

type topicLine struct {
	topic cache.Topic
	depth int
	below int
}

func topicTree(topics []cache.Topic) []topicLine {
	children := make(map[string][]cache.Topic)
	for _, topic := range topics {
		children[topic.ParentID] = append(children[topic.ParentID], topic)
	}
	lines := make([]topicLine, 0, len(topics))
	seen := make(map[string]bool)
	var visit func(cache.Topic, int) int
	visit = func(topic cache.Topic, depth int) int {
		if seen[topic.ID] {
			return 0
		}
		seen[topic.ID] = true
		i := len(lines)
		lines = append(lines, topicLine{topic: topic, depth: depth})
		n := 0
		for _, child := range children[topic.ID] {
			n += visit(child, depth+1)
		}
		lines[i].below = n
		return n + topic.SourceCount
	}
	for _, root := range children[""] {
		visit(root, 0)
	}
	// Retain caches whose ancestors are unavailable.
	for _, topic := range topics {
		visit(topic, 0)
	}
	return lines
}

func (call invocation) topicTreeView(library cache.Snapshot, parentID string, home bool) textView {
	topics := library.Topics
	lines := topicTree(topics)
	title := "Token Cache"
	noun := "topic"
	parentOption := ""
	if parentID != "" {
		byID := topicsByID(topics)
		parent := byID[parentID]
		title = "Subtopics of " + label(topicPath(parent, byID))
		parentOption = shellArg("--parent=" + executableSelector(parent, topics))
		noun = "subtopic"
		var direct []topicLine
		for _, line := range lines {
			if line.topic.ParentID == parentID {
				line.depth = 0
				direct = append(direct, line)
			}
		}
		lines = direct
	}
	var out strings.Builder
	total := 0
	for _, line := range lines {
		total += line.topic.SourceCount
	}
	counts := quantity(total, "source")
	if parentID != "" {
		counts += " stored directly in these subtopics"
	}
	fmt.Fprintf(&out, "%s · %s · %s\n", title, quantity(len(lines), noun), counts)

	shown := lines
	if limit := call.rowsLimit(); limit > 0 && len(shown) > limit {
		shown = shown[:limit]
	}
	var suggested cache.Topic
	for _, line := range shown {
		topic := line.topic
		fmt.Fprintf(&out, "%s%s — %s here", strings.Repeat("  ", line.depth+1), label(topic.Name), quantity(topic.SourceCount, "source"))
		if line.below > 0 {
			fmt.Fprintf(&out, " · %s in subtopics", quantity(line.below, "source"))
		}
		if topic.SourceCount > 0 {
			fmt.Fprintf(&out, " · %s", indexStatus(topic.IndexState))
		}
		fmt.Fprintln(&out)
		if suggested.ID == "" || (suggested.SourceCount == 0 && topic.SourceCount > 0) {
			suggested = topic
		}
	}
	if len(shown) < len(lines) {
		options := []string{"--limit", "0"}
		if parentID != "" {
			options = append(options, parentOption)
		}
		next(&out, "Show all "+quantity(len(lines), noun), call.command("topic list", options))
	}
	switch {
	case home && len(library.Sources) != 0:
		call.homeEvidence(&out, selectedTopic(library), library)
	case suggested.ID != "":
		selector := executableSelector(suggested, topics)
		if suggested.SourceCount > 0 {
			next(&out, "Browse sources in "+label(suggested.Name), call.command("source list", nil, selector))
		} else {
			next(&out, "See how to add a source to "+label(suggested.Name), call.command("source add", []string{"--manual"}, selector))
		}
		if !home {
			next(&out, "See topic details and refresh policy", call.command("topic view", nil, selector))
		}
	case parentID != "":
		next(&out, "No subtopics yet. Create one", call.command("topic create", []string{parentOption}, "Research"))
	default:
		next(&out, "No topics yet. Create a topic named Research", call.command("topic create", nil, "Research"))
		next(&out, "See how to import an existing cache folder", call.command("topic import", []string{"--manual"}))
	}
	fmt.Fprintf(&out, "\nLibrary %s", label(shortPath(call.root)))
	return textView(out.String())
}

func next(out *strings.Builder, action, command string) {
	fmt.Fprintf(out, "\n%s\n  %s\n", action, command)
}

func indexStatus(state string) string {
	switch state {
	case "current":
		return "Index current"
	case "stale":
		return "Index needs rebuild"
	default:
		return "No index yet"
	}
}

func (call invocation) topicView(topic cache.Topic, topics []cache.Topic, message string) textView {
	var out strings.Builder
	if message != "" {
		fmt.Fprintln(&out, message)
	}
	path := topicPath(topic, topicsByID(topics))
	fmt.Fprintf(&out, "%s · %s here · %s\n", label(path), quantity(topic.SourceCount, "source"), indexStatus(topic.IndexState))
	fmt.Fprintln(&out, policyLine(topic))
	for _, line := range topicTree(topics) {
		if line.topic.ParentID == topic.ID {
			fmt.Fprintf(&out, "  %s — %s here", label(line.topic.Name), quantity(line.topic.SourceCount, "source"))
			if line.below > 0 {
				fmt.Fprintf(&out, " · %s in subtopics", quantity(line.below, "source"))
			}
			fmt.Fprintln(&out)
		}
	}
	selector := executableSelector(topic, topics)
	if topic.SourceCount > 0 {
		next(&out, "Browse this topic’s sources", call.command("source list", nil, selector))
	} else {
		next(&out, "See how to add a source to this topic", call.command("source add", []string{"--manual"}, selector))
	}
	if topic.IndexState == "current" {
		next(&out, "Read the index", call.command("index view", nil, selector))
	} else if topic.SourceCount > 0 {
		next(&out, "Build the index", call.command("index build", nil, selector))
	}
	fmt.Fprintf(&out, "\nTopic folder %s", label(shortPath(topic.Path)))
	return textView(out.String())
}

func policyLine(topic cache.Topic) string {
	cadence := topic.Cadence
	if cadence == "" {
		cadence = "unset"
	}
	rate := topic.RateLimit
	if rate == "" {
		rate = "unset"
	}
	return fmt.Sprintf("Refresh cadence %s · Rate limit %s · Metadata only", label(cadence), label(rate))
}

func (call invocation) policyView(topic cache.Topic, message string) textView {
	var out strings.Builder
	if message != "" {
		fmt.Fprintln(&out, message)
	}
	fmt.Fprintf(&out, "Refresh policy for %s\n%s\n", label(call.args[0]), policyLine(topic))
	next(&out, "See how to change the policy", call.command("policy set", []string{"--manual"}, call.args[0]))
	return textView(strings.TrimRight(out.String(), "\n"))
}

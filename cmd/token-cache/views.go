package main

import (
	"path/filepath"

	"example.com/token-cache/internal/cache"
)

var topicFields = []string{"id", "name", "topicPath", "parentID", "sourceCount", "revision", "cadence", "rateLimit", "refreshed", "indexed", "indexState", "path"}
var sourceFields = []string{"id", "title", "kind", "reference", "timestamp", "file", "image"}

func (call invocation) topicList(library cache.Snapshot, home bool) (any, int) {
	cols := []string{"id", "name", "topicPath", "sourceCount"}
	if requested, exists := call.values["fields"]; exists {
		cols = splitFields(requested)
	}
	var parentID string
	if requested, exists := call.values["parent"]; exists {
		parent, err := findTopic(library.Topics, requested)
		if err != nil {
			return call.failure(err, call.hint("topic", "list"))
		}
		parentID = parent.ID
	}
	if call.text() && call.values["fields"] == "" {
		return call.topicTreeView(library, parentID, false), 0
	}
	byID := topicsByID(library.Topics)
	rows := []result{}
	count := 0
	maxRows := call.rowsLimit()
	for _, topic := range library.Topics {
		if parentID != "" && topic.ParentID != parentID {
			continue
		}
		count++
		if maxRows == 0 || len(rows) < maxRows {
			rows = append(rows, pickColumns(topicDetailsWithMap(topic, byID), cols))
		}
	}
	out := result{"root": call.root, "count": count, "topics": rows}
	if home {
		out["bin"] = shortPath(call.executable)
		out["description"] = description
	}
	hints := []string{}
	if count == 0 {
		if parentID != "" {
			out["message"] = "This parent has no subtopics."
			hints = append(hints, call.hint("topic", "create", "'<topic name>'", "--parent", parentID))
		} else {
			out["message"] = "This library has no topics."
			hints = append(hints, call.hint("topic", "create", "'<topic name>'"), call.hint("topic", "import", "'<folder>'"))
		}
	} else {
		hints = append(hints, call.hint("topic", "view", "'<topic-id-or-path>'"), call.hint("source", "list", "'<topic-id-or-path>'"))
	}
	if count > len(rows) {
		all := []string{"topic", "list", "--limit", "0"}
		if parentID != "" {
			all = append(all, "--parent", parentID)
		}
		if requested, exists := call.values["fields"]; exists {
			all = append(all, "--fields", shellArg(requested))
		}
		hints = append(hints, call.hint(all...))
		out["returned"] = len(rows)
	}
	if home {
		hints = append(hints, call.hint("--help"))
	}
	out["help"] = hints
	return out, 0
}

func (call invocation) sourceList(topic cache.Topic, snapshot cache.Snapshot) (any, int) {
	sources := snapshot.Sources
	if call.text() && call.values["fields"] == "" {
		return call.sourceListView(topic, snapshot), 0
	}
	cols := []string{"id", "kind", "title", "timestamp"}
	if requested, exists := call.values["fields"]; exists {
		cols = splitFields(requested)
	}
	kind := call.values["kind"]
	rows := []result{}
	count := 0
	maxRows := call.rowsLimit()
	for _, source := range sources {
		if kind != "" && kind != source.Kind {
			continue
		}
		count++
		if maxRows == 0 || len(rows) < maxRows {
			rows = append(rows, pickColumns(sourceFieldsFor(source, sourceFields), cols))
		}
	}
	out := result{"topicID": topic.ID, "count": count, "sources": rows}
	hints := []string{}
	if count == 0 {
		out["message"] = "No sources match in this topic."
		hints = append(hints, call.hint("source", "add", "--help"))
	} else {
		hints = append(hints, call.hint("source", "view", shellArg(call.args[0]), "'<source-id-or-title>'"))
	}
	if count > len(rows) {
		all := []string{"source", "list", shellArg(call.args[0]), "--limit", "0"}
		if kind != "" {
			all = append(all, "--kind", kind)
		}
		if requested, exists := call.values["fields"]; exists {
			all = append(all, "--fields", shellArg(requested))
		}
		hints = append(hints, call.hint(all...))
		out["returned"] = len(rows)
	}
	out["help"] = hints
	return out, 0
}

func pickColumns(data result, cols []string) result {
	row := make(result, len(cols))
	for _, col := range cols {
		if value, ok := data[col]; ok {
			row[col] = value
		} else {
			row[col] = ""
		}
	}
	return row
}

func topicDetails(topic cache.Topic, topics []cache.Topic) result {
	return topicDetailsWithMap(topic, topicsByID(topics))
}

func topicDetailsWithMap(topic cache.Topic, byID map[string]cache.Topic) result {
	details := result{
		"id": topic.ID, "name": topic.Name, "topicPath": topicPath(topic, byID),
		"sourceCount": topic.SourceCount, "revision": topic.Revision,
		"indexState": topic.IndexState, "path": topic.Path,
	}
	for key, value := range map[string]string{"parentID": topic.ParentID, "cadence": topic.Cadence,
		"rateLimit": topic.RateLimit, "refreshed": topic.Refreshed, "indexed": topic.Indexed} {
		if value != "" {
			details[key] = value
		}
	}
	return details
}

func sourceFieldsFor(source cache.Source, cols []string) result {
	data := result{
		"id": source.ID, "title": source.Title, "kind": source.Kind, "reference": source.Reference,
		"timestamp": source.Timestamp, "file": source.File, "image": source.Image,
	}
	selected := result{}
	for _, col := range cols {
		if data[col] != "" {
			selected[col] = data[col]
		}
	}
	return selected
}

func indexDetails(topic cache.Topic) result {
	data := result{"state": topic.IndexState, "sourceCount": topic.SourceCount}
	if topic.IndexState != "missing" {
		data["path"] = filepath.Join(topic.Path, "index", "README.md")
		data["built"] = topic.Indexed
	}
	return data
}

func policyDetails(topic cache.Topic) result {
	return result{"cadence": topic.Cadence, "rateLimit": topic.RateLimit, "mode": "metadata only", "refreshed": topic.Refreshed}
}

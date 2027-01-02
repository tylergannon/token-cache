package cache

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

func indexStamp(sources catalog) string {
	return fmt.Sprintf("<!-- sources %d %s -->", len(sources.Sources), sources.Refreshed)
}

func currentIndexState(path string, sources catalog) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	reader := bufio.NewReader(io.LimitReader(file, 1024))
	stamp, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	if stamp == indexStamp(sources)+"\n" {
		next, err := reader.ReadByte()
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		if next == '\n' {
			return "current", nil
		}
	}
	return "stale", nil
}

func readIndex(topic Topic, sources catalog) (string, error) {
	if topic.IndexArtifactError != "" {
		return "This index is out of date. Restore the unavailable video artifacts before following citations.\n\n" +
			topic.IndexArtifactError + "\n", nil
	}
	data, err := readFile(filepath.Join(topic.Path, indexName))
	if err != nil {
		return "", err
	}
	stamp, body, tagged := strings.Cut(string(data), "\n\n")
	if !tagged || !strings.HasPrefix(stamp, "<!-- sources ") {
		body = string(data)
	}
	if stamp != indexStamp(sources) {
		body = "This index is out of date. Build the index to include the current source catalog.\n\n" + body
	}
	return body, nil
}

func rebuildIndex(dir string) error {
	var item manifest
	if err := readJSON(filepath.Join(dir, manifestName), &item); err != nil {
		return err
	}
	var sources catalog
	if err := readJSON(filepath.Join(dir, catalogName), &sources); err != nil {
		return err
	}

	var index strings.Builder
	fmt.Fprintf(&index, "%s\n\n# %s\n\nLocal source index · %d sources\n\n", indexStamp(sources), item.Name, len(sources.Sources))
	index.WriteString("Browse by source type. Citations point to saved files and original URLs.\n\n")
	if len(sources.Sources) == 0 {
		index.WriteString("Add a source and rebuild to populate the index.\n")
	}
	for _, group := range []struct{ kind, title string }{
		{"text", "Text and notes"},
		{"local", "Local originals"},
		{"web", "Web references"},
		{"video", "Video moments"},
	} {
		heading := false
		for _, source := range sources.Sources {
			if source.Kind != group.kind {
				continue
			}
			if !heading {
				fmt.Fprintf(&index, "## %s\n\n", group.title)
				heading = true
			}
			title := source.Title
			if source.Kind == "local" {
				title = literalMarkdown.Replace(title)
			}
			fmt.Fprintf(&index, "- **%s**", title)
			if source.Timestamp != "" {
				fmt.Fprintf(&index, " at %s", source.Timestamp)
			}
			if source.File != "" {
				label := "Saved text"
				if source.Kind == "local" {
					label = "Stored original"
				}
				fmt.Fprintf(&index, " · %s", libraryLink(label, source.File))
			}
			if source.Image != "" {
				fmt.Fprintf(&index, " · %s", libraryLink("Screenshot", source.Image))
			}
			if source.Kind == "local" {
				fence := "`"
				for strings.Contains(source.Reference, fence) {
					fence += "`"
				}
				fmt.Fprintf(&index, " · %s %s %s", fence, source.Reference, fence)
			} else if source.Kind != "text" {
				fmt.Fprintf(&index, " · <%s>", source.Reference)
			}
			if source.Video != nil {
				if err := source.CheckVideoDerivativeFiles(dir); err != nil {
					return err
				}
				fmt.Fprintf(&index, " · %s", libraryLink("Timestamped transcript", source.Video.TranscriptPath()))
				for _, at := range source.Video.FrameTimesMS {
					fmt.Fprintf(&index, " · %s", libraryLink("Still at "+VideoTime(at), source.Video.FramePath(at)))
				}
			}
			excerpt := []rune(strings.Join(strings.Fields(source.Note), " "))
			if len(excerpt) > 180 {
				excerpt = append(excerpt[:180], '…')
			}
			if len(excerpt) > 0 {
				note := string(excerpt)
				if source.Kind == "local" {
					note = literalMarkdown.Replace(note)
				}
				fmt.Fprintf(&index, "\n  %s", note)
			}
			index.WriteString("\n")
		}
		if heading {
			index.WriteString("\n")
		}
	}
	index.WriteString("Source catalog: [sources.json](../sources.json).\n")
	return writeFile(filepath.Join(dir, indexName), []byte(index.String()))
}

var literalMarkdown = strings.NewReplacer(
	"\\", "\\\\", "<", "\\<", ">", "\\>", "&", "\\&", "`", "\\`", "*", "\\*",
	"_", "\\_", "[", "\\[", "]", "\\]", "!", "\\!", "~", "\\~",
)

func libraryLink(label, name string) string {
	link := url.URL{Path: "../" + name}
	return fmt.Sprintf("[%s](<%s>)", label, link.String())
}

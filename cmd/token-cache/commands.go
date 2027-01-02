package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

type option struct {
	name        string
	value       string
	description string
}

func (flag option) label() string {
	if flag.value == "" {
		return "--" + flag.name
	}
	return "--" + flag.name + " " + flag.value
}

var globals = []option{
	{"root", "DIRECTORY", "Choose the library. Defaults to TOKEN_CACHE_ROOT or the macOS app library."},
	{"format", "toon|json", "Choose a machine-readable format. With no flag, common views display readable text."},
}
var limit = option{"limit", "N", "Limit returned rows. Default 100; 0 returns all."}
var fields = option{"fields", "LIST", "Choose comma-separated output fields."}
var full = option{"full", "", "Include untruncated content."}
var name = option{"name", "NAME", "Give the new copy a different name."}
var parent = option{"parent", "TOPIC", "Select a parent by ID, exact name, or topic path."}
var cadence = option{"cadence", "TEXT", "Record refresh cadence. Empty clears it."}
var rateLimit = option{"rate-limit", "TEXT", "Record a rate limit. Empty clears it."}
var sourceKind = option{"kind", "text|local|web|video", "Select the source type."}

type command struct {
	group       string
	action      string
	positional  string
	description string
	options     []option
	examples    []string
}

var commands = []command{
	{"topic", "list", "", "List topic IDs, names, topic paths, and source counts.", []option{limit, fields, parent}, []string{"topic list", "topic list --parent 'Rex' --fields id,name,indexState"}},
	{"topic", "create", "NAME", "Create a topic. Set a parent to create a subtopic.", []option{parent}, []string{"topic create 'Rex'", "topic create 'Desktop UI' --parent 'Rex'"}},
	{"topic", "view", "TOPIC", "Inspect a topic, its revision, refresh metadata, and index state.", nil, []string{"topic view 'Rex'", "topic view 'Rex/Desktop UI'"}},
	{"topic", "clone", "TOPIC", "Copy one topic within this library. The copy gets a fresh ID.", []option{name}, []string{"topic clone 'Rex/Desktop UI'", "topic clone 'Rex' --name 'Rex working copy'"}},
	{"topic", "import", "FOLDER", "Import a portable folder containing topic.json, sources.json, and library/ as a new root topic.", []option{name}, []string{"topic import ./rex-bundle", "topic import ./rex-bundle --name 'Rex restored'"}},
	{"topic", "export", "TOPIC DESTINATION", "Export one topic to a new portable folder. The destination must not already exist.", nil, []string{"topic export 'Rex' ./rex-bundle", "topic export 'Rex/Desktop UI' './Desktop UI export'"}},

	{"source", "list", "TOPIC", "List source IDs, kinds, titles, and timestamps for a topic.", []option{limit, fields, sourceKind}, []string{"source list 'Rex'", "source list 'Rex' --kind video --fields id,title,timestamp,image"}},
	{"source", "add", "TOPIC", "Add evidence. Local copies a selected original. Text accepts a local UTF-8 file or note. Web renders an eligible public HTTPS page with LightPanda. Video requires a timestamp and accepts a local PNG/JPEG frame.", []option{
		sourceKind,
		{"title", "TITLE", "Source title. Required."},
		{"note", "TEXT", "Inline text or an annotation on a file or reference."},
		{"file", "PATH", "File to copy. Text accepts UTF-8. Local accepts PNG, JPEG, GIF, WebP, MP4, UTF-8 TXT, HTML and PDF."},
		{"reference", "TEXT", "Text provenance such as a URL or original filename. Text only."},
		{"url", "URL", "For web, an eligible public HTTPS page you are authorized to access. For video, an HTTP(S) reference. Required for both."},
		{"timestamp", "MM:SS", "Video moment in MM:SS or H:MM:SS. Required for video."},
		{"frame", "PATH", "Local PNG or JPEG screenshot to copy. Video only."},
	}, []string{
		"source add 'Rex' --kind text --title 'Resume protocol' --file ./resume.txt",
		"source add 'Rex' --kind local --title 'Original field report' --file ./report.pdf",
		"source add 'Rex' --kind web --title 'Documentation' --url 'https://example.org/docs?version=current'",
		"source add 'Rex' --kind video --title 'Demo moment' --url https://example.org/demo --timestamp 01:40 --frame ./frame.png",
	}},
	{"source", "derive", "TOPIC SOURCE", "Generate a timestamped transcript and stills from a retained local MP4.", []option{
		{"model", "DIRECTORY", "An existing local faster-whisper CTranslate2 model directory."},
		{"python", "PATH", "A local Python interpreter with faster-whisper. Defaults to python3."},
	}, []string{"source derive 'Rex' 'Recorded demo' --model ./whisper-model"}},
	{"source", "view", "TOPIC SOURCE", "Read source provenance, a text excerpt, or the path to a stored original or frame.", []option{full}, []string{"source view 'Rex' 'Resume protocol'", "source view 'Rex' 'Resume protocol' --full"}},
	{"index", "build", "TOPIC", "Rebuild the Markdown routing index for a topic.", nil, []string{"index build 'Rex'", "index build 'Rex/Desktop UI'"}},
	{"index", "view", "TOPIC", "Show index freshness and the Markdown routing index.", []option{full}, []string{"index view 'Rex'", "index view 'Rex' --full"}},
	{"index", "follow", "TOPIC SOURCE", "Follow a citation from a current index to its evidence. Use the source title or ID.", []option{full}, []string{"index follow 'Rex' 'Demo moment'", "index follow 'Rex' 'Resume protocol' --full"}},
	{"policy", "view", "TOPIC", "Show the topic's recorded refresh cadence and rate limit.", nil, []string{"policy view 'Rex'", "policy view 'Rex/Desktop UI'"}},
	{"policy", "set", "TOPIC", "Update refresh metadata. Omitted fields keep their values. At least one flag is required.", []option{cadence, rateLimit}, []string{"policy set 'Rex' --cadence Weekly --rate-limit '1 request/minute'", "policy set 'Rex' --rate-limit=''"}},
	{"settings", "show", "", "Show the selected library and supported cache behavior.", nil, []string{"settings show", "--root ./topics settings show"}},
}

func parse(executable string, args []string) (invocation, string) {
	call := invocation{executable: executable, values: map[string]string{}}
	call.root, _ = resolveRoot("")
	args, call.wantsHelp, call.wantsManual = takeDocumentation(args)
	onlyPositionals := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !onlyPositionals && arg == "--" {
			onlyPositionals = true
			continue
		}
		if !onlyPositionals && strings.HasPrefix(arg, "-") {
			key, value, assigned := strings.Cut(arg, "=")
			flag := call.findOption(key)
			if flag == nil {
				return call, fmt.Sprintf("Unknown flag %q.", key)
			}
			if _, exists := call.values[flag.name]; exists {
				return call, fmt.Sprintf("Use --%s once.", flag.name)
			}
			if flag.value != "" && !assigned {
				i++
				if i == len(args) || strings.HasPrefix(args[i], "--") {
					return call, fmt.Sprintf("--%s needs a value. Use --%s=VALUE if it begins with --.", flag.name, flag.name)
				}
				value = args[i]
			}
			if flag.value == "" {
				if assigned {
					return call, fmt.Sprintf("--%s takes no value.", flag.name)
				}
				value = "true"
			}
			if flag.name == "format" && value != "toon" && value != "json" {
				return call, "--format must be toon or json."
			}
			if flag.name == "root" && strings.TrimSpace(value) == "" {
				return call, "--root requires a directory."
			}
			call.values[flag.name] = value
			if flag.name == "root" {
				call.root, _ = resolveRoot(value)
			}
			continue
		}
		if call.group == "" {
			if arg == "help" && !onlyPositionals && !call.wantsHelp {
				call.wantsHelp = true
				continue
			}
			if !slices.ContainsFunc(commands, func(cmd command) bool { return cmd.group == arg }) {
				return call, fmt.Sprintf("Unknown command group %q.", arg)
			}
			call.group = arg
			continue
		}
		if call.spec == nil {
			for _, cmd := range commands {
				if arg == cmd.action && call.group == cmd.group {
					call.spec = &cmd
					break
				}
			}
			if call.spec == nil {
				return call, fmt.Sprintf("Unknown %s action %q.", call.group, arg)
			}
			continue
		}
		call.args = append(call.args, arg)
	}
	var err error
	call.root, err = resolveRoot(call.values["root"])
	if err != nil {
		return call, "Could not resolve the library directory. Pass an absolute --root."
	}
	if call.spec == nil {
		return call, ""
	}
	want := len(strings.Fields(call.spec.positional))
	switch {
	case len(call.args) < want:
		return call, "Required arguments: " + call.spec.positional + "."
	case len(call.args) > want:
		return call, "Unexpected argument " + fmt.Sprintf("%q.", call.args[want])
	}
	for _, arg := range call.args {
		if strings.TrimSpace(arg) == "" {
			return call, "Command arguments cannot be empty."
		}
	}
	if raw, ok := call.values["limit"]; ok {
		if n, err := strconv.Atoi(raw); err != nil || n < 0 {
			return call, "--limit must be a nonnegative integer. Use --limit 0 for all rows."
		}
	}
	return call, ""
}

func takeDocumentation(args []string) ([]string, bool, bool) {
	rest := make([]string, 0, len(args))
	help, manual := false, false
	for i, arg := range args {
		switch {
		case arg == "--":
			return append(rest, args[i:]...), help, manual
		case arg == "--help" || arg == "-h":
			help = true
		case arg == "--manual":
			manual = true
		default:
			rest = append(rest, arg)
		}
	}
	return rest, help, manual
}

func (call invocation) options() []option {
	if call.spec == nil {
		return globals
	}
	return append(slices.Clone(globals), call.spec.options...)
}

func (call invocation) findOption(key string) *option {
	for _, flag := range call.options() {
		if key == "--"+flag.name {
			return &flag
		}
	}
	return nil
}

func (call invocation) help() result {
	data := result{
		"help": []string{},
	}
	flags := []result{}
	for _, flag := range call.options() {
		flags = append(flags, result{"flag": flag.label(), "description": flag.description})
	}
	data["flags"] = flags
	if call.spec == nil {
		data["description"] = description
		groupRows := []result{}
		for _, cmd := range commands {
			if call.group == "" || call.group == cmd.group {
				groupRows = append(groupRows, result{"command": strings.TrimSpace(cmd.group + " " + cmd.action + " " + cmd.positional), "description": cmd.description})
			}
		}
		data["commands"] = groupRows
		examples := []string{}
		if call.group != "" {
			for _, cmd := range commands {
				if call.group == cmd.group && len(examples) < 3 {
					examples = append(examples, call.hint(cmd.examples[0]))
				}
			}
		} else {
			examples = []string{call.hint("topic", "list"), call.hint("source", "add", "--help")}
		}
		data["help"] = examples
		return data
	}
	data["command"] = call.hint(call.spec.group, call.spec.action, call.spec.positional)
	data["description"] = call.spec.description
	data["selectors"] = "TOPIC is an exact ID, name, or slash-separated topic path. SOURCE is an exact ID or title within that topic."
	examples := []string{}
	for _, example := range call.spec.examples {
		examples = append(examples, call.hint(example))
	}
	data["help"] = examples
	return data
}

func (call invocation) helpOutput() any {
	data := call.help()
	if !call.text() {
		return data
	}

	var out strings.Builder
	fmt.Fprintln(&out, data["description"])
	if call.group == "" {
		fmt.Fprintln(&out, "Use --manual after a group or command for its options and examples. Command-level --help shows the same reference.")
	}
	if usage, ok := data["command"].(string); ok {
		fmt.Fprintf(&out, "\nUsage\n  %s\n", usage)
	}
	if commands, ok := data["commands"].([]result); ok {
		fmt.Fprintln(&out, "\nCommands")
		for _, row := range commands {
			fmt.Fprintf(&out, "  %s — %s\n", row["command"], row["description"])
		}
	}
	examples := data["help"].([]string)
	if call.group == "source" && call.spec != nil && call.spec.action == "add" && len(call.args) == 1 {
		topic := call.args[0]
		examples = []string{
			call.command("source add", []string{"--kind", "text", "--title", "'Field note'", "--note", "'Your note text'"}, topic),
			call.command("source add", []string{"--kind", "text", "--title", "'Local evidence'", "--file", "./notes.txt"}, topic),
			call.command("source add", []string{"--kind", "local", "--title", "'Original field report'", "--file", "./report.pdf"}, topic),
			call.command("source add", []string{"--kind", "video", "--title", "'Demo moment'", "--url", "https://example.org/demo", "--timestamp", "01:40", "--frame", "./frame.png"}, topic),
		}
	}
	if call.group == "policy" && call.spec != nil && call.spec.action == "set" && len(call.args) == 1 {
		topic := call.args[0]
		examples = []string{
			call.command("policy set", []string{"--cadence", "Weekly"}, topic),
			call.command("policy set", []string{"--rate-limit='1 request/minute'"}, topic),
		}
	}
	fmt.Fprintln(&out, "\nExamples")
	for _, example := range examples {
		fmt.Fprintln(&out, "  "+example)
	}
	fmt.Fprintln(&out, "\nOptions")
	for _, flag := range call.options() {
		fmt.Fprintf(&out, "  %s — %s\n", flag.label(), flag.description)
	}
	return textView(out.String())
}

func (call invocation) usageError(problem string) (result, int) {
	names := []string{"--help"}
	if call.text() {
		names = append(names, "--manual")
	}
	for _, flag := range call.options() {
		names = append(names, "--"+flag.name)
	}
	data := result{"error": problem, "validFlags": names}
	if call.spec != nil {
		example := call.spec.examples[0]
		if call.spec.group == "source" && call.spec.action == "add" {
			for _, candidate := range call.spec.examples {
				if strings.Contains(candidate, "--kind "+call.values["kind"]+" ") {
					example = candidate
					break
				}
			}
		}
		data["help"] = []string{call.hint(example)}
	} else if call.group != "" {
		data["help"] = []string{call.hint(call.group, "--help")}
	} else {
		flag := "--help"
		if call.text() {
			flag = "--manual"
		}
		data["help"] = []string{call.hint(flag), call.hint("topic", "list")}
	}
	return data, 2
}

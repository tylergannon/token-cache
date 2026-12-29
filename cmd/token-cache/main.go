// Command token-cache manages the filesystem library shared with the native app.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"example.com/token-cache/internal/cache"
	"github.com/toon-format/toon-go"
	axi "github.com/tylergannon/axolotl"
)

const version = "0.4.1"
const description = "Manage local topical caches, evidence, and indexes shared with Token Cache."

func main() {
	os.Exit(axi.RunStatus(os.Args, func() int {
		executable, err := os.Executable()
		if err != nil {
			executable = os.Args[0]
		}
		return run(os.Stdout, filepath.Clean(executable), os.Args[1:])
	}))
}

type result = map[string]any

func run(out io.Writer, executable string, args []string) int {
	if len(args) == 1 && (args[0] == "--version" || args[0] == "-v" || args[0] == "-V") {
		fmt.Fprintln(out, version)
		return 0
	}

	call, problem := parse(executable, args)
	var data any
	var status int
	switch {
	case call.wantsManual || (call.wantsHelp && (!call.text() || call.group != "")):
		data = call.helpOutput()
	case problem != "":
		data, status = call.usageError(problem)
	case call.spec == nil && call.group != "":
		data = call.helpOutput()
	default:
		data, status = call.execute()
		if status == 0 && call.wantsHelp {
			if view, ok := data.(textView); ok {
				data = textView(strings.TrimRight(string(view), "\n") +
					"\nfor full documentation issue `" + call.hint("--manual") + "`")
			}
		}
	}
	var encoded []byte
	var err error
	if view, ok := data.(textView); ok {
		encoded = []byte(strings.TrimRight(string(view), "\n"))
	} else if call.values["format"] == "json" || (status == 2 && requestedJSON(args)) {
		encoded, err = json.Marshal(data)
	} else {
		encoded, err = toon.Marshal(data)
	}
	if err != nil {
		fmt.Fprintln(out, "error: Could not encode the response.")
		return 1
	}
	if _, err := fmt.Fprintln(out, string(encoded)); err != nil {
		return 1
	}
	return status
}

type invocation struct {
	executable  string
	group       string
	spec        *command
	values      map[string]string
	args        []string
	wantsHelp   bool
	wantsManual bool
	root        string
}

func (call invocation) hint(arguments ...string) string {
	_, explicitRoot := call.values["root"]
	root := ""
	if explicitRoot || os.Getenv("TOKEN_CACHE_ROOT") != "" {
		root = call.root
	}
	return call.hintWithRoot(root, arguments...)
}

func (call invocation) hintWithRoot(root string, arguments ...string) string {
	executable := shellArg(call.executable)
	if call.text() {
		executable = shellPath(call.executable)
	}
	pieces := []string{executable}
	if root != "" {
		path := shellArg(root)
		if call.text() {
			path = shellPath(root)
		}
		pieces = append(pieces, "--root", path)
	}
	if format := call.values["format"]; format != "" {
		pieces = append(pieces, "--format", format)
	}
	return strings.Join(append(pieces, arguments...), " ")
}

func shellArg(value string) string {
	if strings.ContainsFunc(value, unicode.IsControl) {
		// Use shell escapes so an untrusted label never writes terminal controls.
		quoted := strconv.Quote(value)
		return "$'" + strings.ReplaceAll(quoted[1:len(quoted)-1], "'", "\\'") + "'"
	}
	if value != "" && !strings.ContainsFunc(value, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("/_-.:", r))
	}) {
		return value
	}
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

func shellPath(path string) string {
	if short := shortPath(path); strings.HasPrefix(short, "~/") {
		return "~/" + shellArg(short[2:])
	}
	return shellArg(path)
}

func shortPath(path string) string {
	home, err := os.UserHomeDir()
	if err == nil && strings.HasPrefix(path, home+string(filepath.Separator)) {
		return "~" + path[len(home):]
	}
	return path
}

func resolveRoot(explicit string) (string, error) {
	if explicit == "" {
		explicit = cache.DefaultRoot()
	}
	if strings.HasPrefix(explicit, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		explicit = filepath.Join(home, explicit[2:])
	}
	return filepath.Abs(explicit)
}

func requestedJSON(args []string) bool {
	for index, arg := range args {
		if arg == "--" {
			return false
		}
		if arg == "--format=json" || (arg == "--format" && index+1 < len(args) && args[index+1] == "json") {
			return true
		}
	}
	return false
}

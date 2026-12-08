package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// aiToolCall is one tool the model asked for, as an OpenAI-compatible
// endpoint sends it: the id it answers to, the name of the tool and the
// arguments as a JSON string.
type aiToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// aiToolDef is a tool the model may ask for, as the request tells it.
type aiToolDef struct {
	Type     string `json:"type"`
	Function struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Parameters  any    `json:"parameters"`
	} `json:"function"`
}

// aiTools are what the model may do to the workspace: read a file, write
// one, run a command.
func aiTools() []aiToolDef {
	field := func(name, kind, desc string) map[string]any {
		return map[string]any{"type": kind, "description": desc}
	}
	obj := func(props map[string]any, required ...string) map[string]any {
		return map[string]any{"type": "object", "properties": props, "required": required}
	}
	def := func(name, desc string, params any) aiToolDef {
		var d aiToolDef
		d.Type, d.Function.Name, d.Function.Description, d.Function.Parameters = "function", name, desc, params
		return d
	}
	return []aiToolDef{
		def("read_file", "Read a file of the workspace, whole.",
			obj(map[string]any{"path": field("path", "string", "The file's path, relative to the workspace's root.")}, "path")),
		def("write_file", "Write a file of the workspace, whole, replacing what it held.",
			obj(map[string]any{
				"path":    field("path", "string", "The file's path, relative to the workspace's root."),
				"content": field("content", "string", "The file's new text."),
			}, "path", "content")),
		def("edit_file", "Change part of a file of the workspace: the old text it holds goes, and the new text comes in its place.",
			obj(map[string]any{
				"path":    field("path", "string", "The file's path, relative to the workspace's root."),
				"old":     field("old", "string", "The text to replace, exactly as the file holds it."),
				"new":     field("new", "string", "The text to put in its place."),
			}, "path", "old", "new")),
		def("list_files", "List the files of a folder of the workspace.",
			obj(map[string]any{"path": field("path", "string", "The folder's path, relative to the workspace's root, \".\" for its own.")})),
		def("run_command", "Run a command in the workspace's root, and read what it printed.",
			obj(map[string]any{"command": field("command", "string", "The command line to run.")}, "command")),
	}
}

// aiToolResult is what a tool did: what it read, changed or printed, and
// whether it worked.
type aiToolResult struct {
	text string
	ok   bool
}

// runAITool does what the model asked, in the workspace root. A write or a
// command asks first unless the settings say the model has full access,
// and even then it never leaves the root.
func (a *app) runAITool(call aiToolCall) aiToolResult {
	name := call.Function.Name
	var args struct {
		Path    string `json:"path"`
		Content string `json:"content"`
		Old     string `json:"old"`
		New     string `json:"new"`
		Command string `json:"command"`
	}
	if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil {
		return aiToolResult{text: "the arguments did not read: " + err.Error()}
	}
	root := a.root
	if root == "" {
		return aiToolResult{text: "no workspace is open"}
	}
	// A path the model names stays in the root, whatever it says.
	within := func(p string) (string, error) {
		if p == "" {
			p = "."
		}
		full := filepath.Join(root, filepath.FromSlash(p))
		clean := filepath.Clean(full)
		if rel, err := filepath.Rel(root, clean); err != nil || strings.HasPrefix(rel, "..") {
			return "", errors.New("the path leaves the workspace")
		}
		return clean, nil
	}
	switch name {
	case "read_file":
		full, err := within(args.Path)
		if err != nil {
			return aiToolResult{text: err.Error()}
		}
		raw, err := os.ReadFile(full)
		if err != nil {
			return aiToolResult{text: err.Error()}
		}
		return aiToolResult{text: string(raw), ok: true}
	case "list_files":
		full, err := within(args.Path)
		if err != nil {
			return aiToolResult{text: err.Error()}
		}
		ents, err := os.ReadDir(full)
		if err != nil {
			return aiToolResult{text: err.Error()}
		}
		var b strings.Builder
		for _, e := range ents {
			if e.IsDir() {
				b.WriteString(e.Name() + "/\n")
			} else {
				b.WriteString(e.Name() + "\n")
			}
		}
		return aiToolResult{text: b.String(), ok: true}
	case "write_file":
		full, err := within(args.Path)
		if err != nil {
			return aiToolResult{text: err.Error()}
		}
		if !a.confirmAITool("write "+args.Path, args.Content) {
			return aiToolResult{text: "the person refused the write"}
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return aiToolResult{text: err.Error()}
		}
		if err := os.WriteFile(full, []byte(args.Content), 0o644); err != nil {
			return aiToolResult{text: err.Error()}
		}
		a.tryOpenEdited(full)
		return aiToolResult{text: fmt.Sprintf("wrote %d bytes to %s", len(args.Content), args.Path), ok: true}
	case "edit_file":
		full, err := within(args.Path)
		if err != nil {
			return aiToolResult{text: err.Error()}
		}
		raw, err := os.ReadFile(full)
		if err != nil {
			return aiToolResult{text: err.Error()}
		}
		text := string(raw)
		if !strings.Contains(text, args.Old) {
			return aiToolResult{text: "the text to replace is not in the file"}
		}
		if !a.confirmAITool("edit "+args.Path, args.Old+"\n→\n"+args.New) {
			return aiToolResult{text: "the person refused the edit"}
		}
		updated := strings.Replace(text, args.Old, args.New, 1)
		if err := os.WriteFile(full, []byte(updated), 0o644); err != nil {
			return aiToolResult{text: err.Error()}
		}
		a.tryOpenEdited(full)
		return aiToolResult{text: "edited " + args.Path, ok: true}
	case "run_command":
		if !a.confirmAITool("run "+args.Command, "") {
			return aiToolResult{text: "the person refused the command"}
		}
		return a.runAICommand(root, args.Command)
	}
	return aiToolResult{text: "no tool is named " + name}
}

// runAICommand runs a command line in root, and reads what it printed.
func (a *app) runAICommand(root, line string) aiToolResult {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/c", line)
	} else {
		cmd = exec.Command("sh", "-c", line)
	}
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		if text != "" {
			text += "\n"
		}
		text += err.Error()
	}
	// A command can say more than a sidebar shows, and a model needs the rest.
	const limit = 16 << 10
	if len(text) > limit {
		text = text[:limit] + "\n…(cut)"
	}
	return aiToolResult{text: text, ok: err == nil}
}

// confirmAITool asks the person to allow what the model is about to do,
// unless the settings say it has full access, which is what asks nothing.
// It reports whether it may go on.
func (a *app) confirmAITool(what, detail string) bool {
	if a.prefs().AIFullAccess {
		return true
	}
	// The answer waits for the person, so the call is held until they say.
	done := make(chan bool, 1)
	a.post(func() {
		message := "The AI asks to " + what + "."
		if d := strings.TrimSpace(detail); d != "" && len(d) < 400 {
			message += "\n\n" + d
		}
		a.ask(&confirm{
			title:   "Allow the AI?",
			message: message,
			ok:      "Allow",
			okShort: "Allow",
			run:     func() { done <- true },
			cancel:  func() { done <- false },
			choices: []confirmChoice{
				{label: "Allow", message: "The AI goes on with this change.", danger: false},
				{label: "Refuse", message: "The AI is told the person refused.", danger: true},
			},
		})
	})
	return <-done
}

// tryOpenEdited shows a file the AI changed, when a tab of it is open.
func (a *app) tryOpenEdited(full string) {
	a.post(func() {
		a.invalidate()
	})
}
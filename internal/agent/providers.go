package agent

import (
	"encoding/json"
	"slices"
	"strings"
)

// Any other tool: one described by its command line, as a harness in the config says, run once per
// message like Codex and OpenCode. Gemini CLI and its forks (Qwen Code) print stream-json, read by
// parseGemini; any other tool's printed text is its answer.

// Spec is how to run a tool once for a message. Args has {prompt}, and {options} where the model,
// effort, resume and permission arguments go; without {options} they go first.
type Spec struct {
	Command                                 string
	Format                                  string // "gemini" or "text".
	Args, ModelArgs, EffortArgs, ResumeArgs []string
	PermArgs                                []string // Already chosen for the thread's permission.
}

// StartExec drives a tool described by spec. session is the tool's own ID, once a run gave one.
func StartExec(spec Spec, dir, session string, env []string, model, effort string, on func(Event)) *Exec {
	x := &Exec{dir: dir, env: env, on: on, Model: model, Effort: effort, session: session}
	x.args = func(text string) []string { return spec.line(text, x.Model, x.Effort, x.session) }
	if spec.Format == "gemini" {
		x.parse, x.end = parseGemini, flushText
	} else {
		x.parse, x.end = parseText, flushText
	}
	return x
}

// line is the command line for one message.
func (s Spec) line(prompt, model, effort, session string) []string {
	var opts []string
	add := func(args []string, key, value string) {
		if value == "" {
			return
		}
		for _, a := range args {
			opts = append(opts, strings.ReplaceAll(a, key, value))
		}
	}
	add(s.ResumeArgs, "{session}", session)
	add(s.ModelArgs, "{model}", model)
	add(s.EffortArgs, "{effort}", effort)
	opts = append(opts, s.PermArgs...)
	out := []string{s.Command}
	if !slices.Contains(s.Args, "{options}") {
		out = append(out, opts...)
	}
	for _, a := range s.Args {
		if a == "{options}" {
			out = append(out, opts...)
			continue
		}
		out = append(out, strings.ReplaceAll(a, "{prompt}", prompt))
	}
	return out
}

// parseText keeps what the tool prints, for the answer at the end of the run.
func parseText(data []byte, x *Exec) []Event {
	x.mu.Lock()
	x.text.Write(data)
	x.mu.Unlock()
	return nil
}

// flushText is the text kept, as the run's answer.
func flushText(x *Exec) []Event {
	x.mu.Lock()
	text := strings.TrimSpace(x.text.String())
	x.text.Reset()
	x.mu.Unlock()
	if text == "" {
		return nil
	}
	return []Event{{Kind: Text, Text: text}}
}

// geminiTools are Gemini CLI's tools by the names Claude Code's have, so the chat shows them alike.
var geminiTools = map[string]string{
	"run_shell_command": "Bash", "read_file": "Read", "read_many_files": "Read", "write_file": "Write", "replace": "Edit",
	"edit": "Edit", "glob": "Glob", "search_file_content": "Grep", "grep": "Grep", "list_directory": "LS",
	"web_fetch": "WebFetch", "google_web_search": "WebSearch", "save_memory": "Memory", "write_todos": "TodoWrite",
}

// parseGemini reads a line of `gemini -p … --output-format stream-json`. The assistant's text comes
// in pieces, kept until a tool runs or the run ends.
func parseGemini(data []byte, x *Exec) []Event {
	var l struct {
		Type      string          `json:"type"`
		SessionID string          `json:"session_id"`
		Role      string          `json:"role"`
		Content   string          `json:"content"`
		Delta     bool            `json:"delta"`
		ToolName  string          `json:"tool_name"`
		ToolID    string          `json:"tool_id"`
		Params    json.RawMessage `json:"parameters"`
		Status    string          `json:"status"`
		Output    string          `json:"output"`
		Message   string          `json:"message"`
		Severity  string          `json:"severity"`
		Stats     struct {
			Input  int `json:"input_tokens"`
			Output int `json:"output_tokens"`
			Cached int `json:"cached"`
		} `json:"stats"`
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(data, &l) != nil {
		return nil
	}
	switch l.Type {
	case "init":
		if l.SessionID != "" {
			x.mu.Lock()
			x.session = l.SessionID
			x.mu.Unlock()
			return []Event{{Kind: Session, ID: l.SessionID}}
		}
	case "message":
		if l.Role == "assistant" {
			x.mu.Lock()
			if !l.Delta {
				x.text.Reset()
			}
			x.text.WriteString(l.Content)
			x.mu.Unlock()
		}
	case "tool_use":
		tool := geminiTools[l.ToolName]
		if tool == "" {
			tool = toolName(l.ToolName)
		}
		return append(flushText(x), Event{Kind: ToolCall, Tool: tool, Input: summary(l.Params), ID: l.ToolID, Raw: l.Params})
	case "tool_result":
		failed := l.Status == "error"
		return []Event{{Kind: ToolResult, ID: l.ToolID, Text: either(failed, l.Error.Message, l.Output), IsError: failed}}
	case "error":
		if l.Severity == "error" {
			return []Event{{Kind: Done, IsError: true, Text: either(l.Message != "", l.Message, l.Error.Message)}}
		}
	case "result":
		if s := l.Stats; s.Input+s.Output > 0 {
			x.mu.Lock()
			x.tokens.Add(Tokens{In: max(0, s.Input-s.Cached), Out: s.Output, CacheRead: s.Cached})
			x.mu.Unlock()
		}
		if l.Status == "error" {
			return []Event{{Kind: Done, IsError: true, Text: l.Error.Message}}
		}
	}
	return nil
}

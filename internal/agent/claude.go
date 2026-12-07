// Package agent talks to AI tools through their own structured protocols (doc 17, O3), so that
// Orchestrator can show a thread as a chat instead of the tool's screen. LazyCode still runs no model:
// the tool does, with its own login.
//
// Claude Code is the first (Q-86): `claude -p` with stream JSON both ways. Permission prompts come back
// over the same pipe as control requests, because it's started with --permission-prompt-tool stdio.
package agent

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
)

// Kind is what an Event carries.
type Kind int

// The events a driver sends.
const (
	Init       Kind = iota // Model, Mode, Commands, Models.
	Delta                  // Text as it's typed.
	Text                   // A finished block of the assistant's text.
	Thinking               // The assistant thought. Its text is usually withheld.
	ToolCall               // Tool, Input, ID, Raw. An edit also has Path and Before.
	ToolResult             // ID, Text, IsError.
	Approval               // Tool, Input, ID: the tool asks before running it.
	UserEcho               // Text the tool says the user sent, such as "[Request interrupted by user]".
	Usage                  // Context, the tokens the last request used.
	Mode                   // The permission mode changed.
	Done                   // A turn ended: Cost, Tokens, Millis, PerTurn, Window, IsError, Text for an error.
	Limit                  // The tool's plan limit: how much of it is used, and when it resets.
	Exited                 // The tool stopped: Text is the end of what it printed to stderr.
)

// Event is one thing the tool did.
type Event struct {
	Kind     Kind
	Text     string
	Tool     string
	Input    string // A tool's input, shortened to what says what it does.
	ID       string
	IsError  bool
	Model    string
	Mode     string
	Commands []string
	Models   []string
	Labels   []string // Each of Models as the user reads it, with its version: "Opus 5.5 (opus)".
	Context  int
	Window   int
	Cost     float64
	Tokens   Tokens          // The tokens used: for this turn if PerTurn, else for the whole run so far, as Cost.
	Millis   int             // How long the turn took, as the tool counts it, if it does.
	PerTurn  bool            // Cost and Tokens are the turn's own, not a running total.
	Limit    *RateLimit      // For Limit.
	Raw      json.RawMessage // A tool call's whole input.
	Path     string          // The file an edit is about to change.
	Before   *[]byte         // What it held before, or nil if it didn't exist (O4, for undo).
}

// Tokens are tokens used, by kind.
type Tokens struct {
	In, Out, CacheRead, CacheWrite int
}

// Add adds o to t.
func (t *Tokens) Add(o Tokens) {
	t.In, t.Out, t.CacheRead, t.CacheWrite = t.In+o.In, t.Out+o.Out, t.CacheRead+o.CacheRead, t.CacheWrite+o.CacheWrite
}

// Total is every token, read from the cache or not.
func (t Tokens) Total() int { return t.In + t.Out + t.CacheRead + t.CacheWrite }

// RateLimit is how much of a plan's limit is used, as a tool reports it.
type RateLimit struct {
	Kind   string  // Such as five_hour or seven_day.
	Status string  // Such as allowed, allowed_warning or rejected.
	Used   float64 // Percent used, or -1 if the tool didn't say.
	Resets int64   // Unix seconds, or 0.
}

// Edits are the tools that change files, with what names the file in their input.
var Edits = map[string]string{"Edit": "file_path", "Write": "file_path", "MultiEdit": "file_path", "NotebookEdit": "notebook_path"}

// maxBefore is the largest file kept for undo.
const maxBefore = 8 << 20

// Claude is one running `claude -p`.
type Claude struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	mu     sync.Mutex // Over in.
	nextID atomic.Int64
	inputs sync.Map // An approval's ID to its raw input and suggestions, for the answer.
}

type pending struct{ input, suggestions json.RawMessage }

// ClaudeArgs is the command line for a native Claude Code thread. resume continues a saved chat;
// otherwise the chat is given id. model and effort may be empty.
func ClaudeArgs(command, id string, resume bool, mode, model, effort string) []string {
	args := []string{command, "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--include-partial-messages", "--permission-prompt-tool", "stdio", "--permission-mode", mode}
	if resume {
		args = append(args, "--resume", id)
	} else {
		args = append(args, "--session-id", id)
	}
	if model != "" {
		args = append(args, "--model", model)
	}
	if effort != "" {
		args = append(args, "--effort", effort)
	}
	return args
}

// StartClaude runs args in dir. on gets every event, from another goroutine, ending with Exited.
func StartClaude(dir string, args []string, env []string, on func(Event)) (*Claude, error) {
	cmd := command(args)
	cmd.Dir, cmd.Env = dir, env
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr tail
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c := &Claude{cmd: cmd, in: in}
	c.control(map[string]any{"subtype": "initialize"})
	go func() {
		lines := bufio.NewReaderSize(out, 1<<20)
		for {
			line, err := lines.ReadBytes('\n')
			if len(line) > 0 {
				for _, e := range c.parse(line) {
					on(e)
				}
			}
			if err != nil {
				break
			}
		}
		cmd.Wait() //nolint:errcheck // Exited says what's known.
		on(Event{Kind: Exited, Text: stderr.String()})
	}()
	return c, nil
}

func (c *Claude) write(v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.in.Write(append(data, '\n')) //nolint:errcheck // A dead tool sends Exited.
}

func (c *Claude) control(request map[string]any) {
	c.write(map[string]any{"type": "control_request", "request_id": fmt.Sprintf("lc-%d", c.nextID.Add(1)), "request": request})
}

// Send sends a message. One sent while it works waits for the turn to end, in the tool.
func (c *Claude) Send(text string) {
	c.write(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": text}})
}

// Interrupt stops the turn it's working on.
func (c *Claude) Interrupt() { c.control(map[string]any{"subtype": "interrupt"}) }

// SetMode changes the permission mode: default, acceptEdits, plan, auto or bypassPermissions.
func (c *Claude) SetMode(mode string) {
	c.control(map[string]any{"subtype": "set_permission_mode", "mode": mode})
}

// SetModel changes the model, by one of Init's Models.
func (c *Claude) SetModel(model string) {
	c.control(map[string]any{"subtype": "set_model", "model": model})
}

// Answer answers an Approval: allow once, allow always (as the tool suggested, such as a rule for that
// command), or deny.
func (c *Claude) Answer(id string, allow, always bool) {
	v, _ := c.inputs.LoadAndDelete(id)
	p, _ := v.(pending)
	answer := map[string]any{"behavior": "deny", "message": "The user denied this."}
	if allow {
		answer = map[string]any{"behavior": "allow", "updatedInput": p.input}
		if always && len(p.suggestions) > 0 {
			answer["updatedPermissions"] = p.suggestions
		}
	}
	c.write(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": id, "response": answer}})
}

// AnswerWith allows an Approval with the input changed, such as AskUserQuestion's with the answers in it.
func (c *Claude) AnswerWith(id string, input json.RawMessage) {
	c.inputs.Delete(id)
	c.write(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": id,
		"response": map[string]any{"behavior": "allow", "updatedInput": input}}})
}

// Close stops the tool.
func (c *Claude) Close() {
	c.in.Close() //nolint:errcheck // Stopping either way.
	if c.cmd.Process != nil {
		c.cmd.Process.Kill() //nolint:errcheck // It may have ended.
	}
}

// The protocol's lines, as far as they're used.
type line struct {
	Type      string          `json:"type"`
	Subtype   string          `json:"subtype"`
	Model     string          `json:"model"`
	Mode      string          `json:"permissionMode"`
	Slash     []string        `json:"slash_commands"`
	Message   json.RawMessage `json:"message"`
	Event     json.RawMessage `json:"event"`
	RequestID string          `json:"request_id"`
	Request   struct {
		Subtype     string          `json:"subtype"`
		Tool        string          `json:"tool_name"`
		Input       json.RawMessage `json:"input"`
		Suggestions json.RawMessage `json:"permission_suggestions"`
	} `json:"request"`
	Response struct {
		Response struct {
			Models []struct {
				Value       string `json:"value"`
				DisplayName string `json:"displayName"`
				Description string `json:"description"`
			} `json:"models"`
		} `json:"response"`
	} `json:"response"`
	Cost  float64 `json:"total_cost_usd"`
	Usage struct {
		usage
		Output int `json:"output_tokens"`
	} `json:"usage"`
	DurationAPI int `json:"duration_api_ms"`
	Duration    int `json:"duration_ms"`
	RateLimit   *struct {
		Status      string   `json:"status"`
		Resets      int64    `json:"resetsAt"`
		Kind        string   `json:"rateLimitType"`
		Utilization *float64 `json:"utilization"`
		Windows     map[string]struct {
			Utilization *float64 `json:"utilization"`
			Resets      int64    `json:"resetsAt"`
			Status      string   `json:"status"`
		} `json:"unifiedWindows"`
	} `json:"rate_limit_info"`
	IsError    bool   `json:"is_error"`
	Result     string `json:"result"`
	ModelUsage map[string]struct {
		ContextWindow int `json:"contextWindow"`
	} `json:"modelUsage"`
}

type content struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Name      string          `json:"name"`
	ID        string          `json:"id"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

type usage struct {
	Input       int `json:"input_tokens"`
	CacheCreate int `json:"cache_creation_input_tokens"`
	CacheRead   int `json:"cache_read_input_tokens"`
}

// parse turns one line into events. Lines it doesn't know are skipped, so a newer tool still works.
func (c *Claude) parse(data []byte) []Event {
	var l line
	if json.Unmarshal(data, &l) != nil {
		return nil
	}
	switch l.Type {
	case "system":
		switch {
		case l.Subtype == "init":
			return []Event{{Kind: Init, Model: l.Model, Mode: l.Mode, Commands: l.Slash}}
		case l.Subtype == "status" && l.Mode != "":
			return []Event{{Kind: Mode, Mode: l.Mode}}
		}
	case "control_response":
		var models, labels []string
		for _, m := range l.Response.Response.Models {
			models = append(models, m.Value)
			labels = append(labels, ModelLabel(m.Value, m.DisplayName, m.Description))
		}
		if len(models) > 0 {
			return []Event{{Kind: Init, Models: models, Labels: labels}}
		}
	case "control_request":
		if l.Request.Subtype != "can_use_tool" { // Nothing else is asked for, as no hooks or MCP servers are given.
			c.write(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "error", "request_id": l.RequestID, "error": "not supported by LazyCode"}})
			return nil
		}
		c.inputs.Store(l.RequestID, pending{l.Request.Input, l.Request.Suggestions})
		return []Event{{Kind: Approval, ID: l.RequestID, Tool: l.Request.Tool, Input: summary(l.Request.Input), Raw: l.Request.Input}}
	case "stream_event":
		var e struct {
			Delta struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"delta"`
		}
		if json.Unmarshal(l.Event, &e) == nil && e.Delta.Type == "text_delta" {
			return []Event{{Kind: Delta, Text: e.Delta.Text}}
		}
	case "assistant", "user":
		var m struct {
			Content json.RawMessage `json:"content"`
			Usage   *usage          `json:"usage"`
		}
		if json.Unmarshal(l.Message, &m) != nil {
			return nil
		}
		var out []Event
		var parts []content
		if s := ""; json.Unmarshal(m.Content, &s) == nil {
			parts = []content{{Type: "text", Text: s}}
		} else {
			json.Unmarshal(m.Content, &parts) //nolint:errcheck // Anything else has nothing to show.
		}
		for _, p := range parts {
			switch {
			case p.Type == "text" && l.Type == "assistant":
				out = append(out, Event{Kind: Text, Text: p.Text})
			case p.Type == "text":
				out = append(out, Event{Kind: UserEcho, Text: p.Text})
			case p.Type == "thinking":
				out = append(out, Event{Kind: Thinking, Text: p.Text})
			case p.Type == "tool_use":
				out = append(out, c.toolCall(p))
			case p.Type == "tool_result":
				out = append(out, Event{Kind: ToolResult, ID: p.ToolUseID, Text: resultText(p.Content), IsError: p.IsError})
			}
		}
		if u := m.Usage; u != nil && l.Type == "assistant" {
			out = append(out, Event{Kind: Usage, Context: u.Input + u.CacheCreate + u.CacheRead})
		}
		return out
	case "rate_limit_event": // The plan's limit, where Claude Code says it.
		if r := l.RateLimit; r != nil {
			lim := &RateLimit{Kind: r.Kind, Status: r.Status, Used: percent(r.Utilization), Resets: r.Resets}
			// Newer versions say each window's use apart (five_hour, seven_day): the fullest is the limit.
			for kind, w := range r.Windows {
				if used := percent(w.Utilization); used > lim.Used {
					lim.Kind, lim.Used, lim.Resets = kind, used, w.Resets
					if w.Status != "" {
						lim.Status = w.Status
					}
				}
			}
			return []Event{{Kind: Limit, Limit: lim}}
		}
	case "result":
		e := Event{Kind: Done, Cost: l.Cost, IsError: l.IsError && l.Subtype != "error_during_execution", // That one is an interrupt.
			Tokens: Tokens{In: l.Usage.Input, Out: l.Usage.Output, CacheRead: l.Usage.CacheRead, CacheWrite: l.Usage.CacheCreate},
			Millis: max(l.Duration, l.DurationAPI)}
		for _, u := range l.ModelUsage {
			e.Window = max(e.Window, u.ContextWindow)
		}
		if e.IsError {
			e.Text = l.Result
		}
		return []Event{e}
	}
	return nil
}

// percent is a utilization as a percent, read as a fraction up to 1, or -1 when it's not given.
func percent(u *float64) float64 {
	switch {
	case u == nil:
		return -1
	case *u <= 1:
		return *u * 100
	}
	return *u
}

// toolCall is a tool_use as an event. An edit's file is read now, as the message comes before the
// tool runs, so the turn can be undone.
// ponytail: in modes that don't ask, the tool may write first if this read is slow. Claude's own
// checkpoints are the upgrade, once print mode gives a way to them.
func (c *Claude) toolCall(p content) Event {
	e := Event{Kind: ToolCall, ID: p.ID, Tool: p.Name, Input: summary(p.Input), Raw: p.Input}
	key, ok := Edits[p.Name]
	if !ok {
		return e
	}
	var fields map[string]any
	json.Unmarshal(p.Input, &fields) //nolint:errcheck // No path, no snapshot.
	path, _ := fields[key].(string)
	if path == "" {
		return e
	}
	if !filepath.IsAbs(path) && c.cmd != nil {
		path = filepath.Join(c.cmd.Dir, path)
	}
	e.Path = filepath.Clean(path)
	info, err := os.Stat(e.Path)
	switch {
	case errors.Is(err, fs.ErrNotExist): // A new file: undo removes it.
	case err != nil || !info.Mode().IsRegular() || info.Size() > maxBefore:
		e.Path = "" // Not kept, so it isn't undone.
	default:
		data, err := os.ReadFile(e.Path)
		if err != nil {
			e.Path = ""
		}
		e.Before = &data
	}
	return e
}

// summary is a tool input's most telling field, such as the command or the file.
// ModelLabel is how a model Claude Code offers reads: the name with its version, from its display name
// or the start of its description ("Opus 5.5 · For complex work"), then the alias it's chosen by.
func ModelLabel(value, display, description string) string {
	name := ""
	for _, s := range []string{display, description} {
		first, _, _ := strings.Cut(s, "·")
		if first = strings.TrimSpace(first); strings.ContainsAny(first, "0123456789") {
			name = first
			break
		}
	}
	switch {
	case name == "":
		return either(display != "", display, value)
	case strings.EqualFold(name, value):
		return name
	}
	return name + " (" + value + ")"
}

func summary(input json.RawMessage) string {
	var fields map[string]any
	if json.Unmarshal(input, &fields) != nil {
		return ""
	}
	for _, key := range []string{"command", "file_path", "notebook_path", "path", "pattern", "url", "query", "description", "prompt"} {
		if s, ok := fields[key].(string); ok && s != "" {
			return s
		}
	}
	return strings.TrimSpace(string(input))
}

func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []content
	json.Unmarshal(raw, &parts) //nolint:errcheck // Anything else has no text.
	var texts []string
	for _, p := range parts {
		if p.Text != "" {
			texts = append(texts, p.Text)
		}
	}
	return strings.Join(texts, "\n")
}

// tail keeps the last few KB a process printed.
type tail struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > 4096 {
		t.buf = t.buf[len(t.buf)-4096:]
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.buf))
}

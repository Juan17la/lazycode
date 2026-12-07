package agent

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Driver is what a native thread needs from its tool. Claude Code keeps one process for the whole chat
// and asks before running tools; OpenCode and Codex run one process per message, and their own
// permission settings decide what runs, so their Answer, AnswerWith and SetMode do nothing.
type Driver interface {
	Send(text string)
	Interrupt()
	Answer(id string, allow, always bool)
	AnswerWith(id string, input json.RawMessage)
	SetMode(mode string)
	SetModel(model string)
	Close()
}

var _ Driver = (*Claude)(nil)

// Session is sent when a tool names the session it started, for one that can't be given an ID
// (Codex): ID is the tool's, which resumes it.
const Session Kind = Exited + 1

// Exec drives a tool that answers one message per run, printing JSON lines: `opencode run` and
// `codex exec`. A message sent while one runs waits in the chat's queue, as for Claude Code.
type Exec struct {
	dir     string
	env     []string
	args    func(text string) []string // The command line for a message, from the settings now.
	parse   func(line []byte, e *Exec) []Event
	end     func(e *Exec) []Event // What's kept for the end of a run, if anything.
	text    strings.Builder       // Text kept for the end of a run.
	on      func(Event)
	mu      sync.Mutex
	cmd     *exec.Cmd
	stopped bool // Interrupted: the run's end is an interruption, not a failure.
	closed  bool
	cost    float64
	tokens  Tokens // This run's, where the tool says them.
	// What the tool's command line is built from. session is the tool's own ID once it's known.
	Model, Effort, Mode, session string
	Extra                        []string // More arguments, such as a sandbox's, before the message.
}

// Send runs the tool with a message, reporting what it does, then Done.
func (x *Exec) Send(text string) {
	x.mu.Lock()
	if x.closed || x.cmd != nil {
		x.mu.Unlock()
		return
	}
	args := x.args(text)
	cmd := command(args)
	cmd.Dir, cmd.Env = x.dir, x.env
	out, err := cmd.StdoutPipe()
	var stderr tail
	cmd.Stderr = &stderr
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		x.mu.Unlock()
		x.on(Event{Kind: Done, IsError: true, Text: err.Error()})
		return
	}
	x.cmd, x.stopped, x.cost, x.tokens = cmd, false, 0, Tokens{}
	started := time.Now()
	x.text.Reset()
	x.mu.Unlock()
	go func() {
		lines := bufio.NewReaderSize(out, 1<<20)
		failed := ""
		for {
			line, err := lines.ReadBytes('\n')
			if len(line) > 0 {
				for _, e := range x.parse(line, x) {
					if e.Kind == Done { // The tool's own error: kept for the end of the run.
						failed = e.Text
						continue
					}
					x.on(e)
				}
			}
			if err != nil {
				break
			}
		}
		if x.end != nil {
			for _, e := range x.end(x) {
				if e.Kind == Done {
					failed = e.Text
					continue
				}
				x.on(e)
			}
		}
		werr := cmd.Wait()
		x.mu.Lock()
		x.cmd = nil
		stopped, cost, tokens := x.stopped, x.cost, x.tokens
		x.mu.Unlock()
		// Each run is one turn, so its cost and tokens are the turn's own.
		done := Event{Kind: Done, Cost: cost, Tokens: tokens, PerTurn: true, Millis: int(time.Since(started).Milliseconds())}
		switch {
		case stopped:
			x.on(Event{Kind: UserEcho, Text: "[Request interrupted by user]"})
			done.IsError, done.Text = true, "Interrupted."
		case failed != "" || werr != nil:
			done.IsError, done.Text = true, strings.TrimSpace(either(failed != "", failed, stderr.String()))
		}
		x.on(done)
	}()
}

// Interrupt stops the run working.
func (x *Exec) Interrupt() {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.cmd != nil && x.cmd.Process != nil {
		x.stopped = true
		x.cmd.Process.Kill() //nolint:errcheck // It may have ended.
	}
}

// Close stops it for good.
func (x *Exec) Close() {
	x.Interrupt()
	x.mu.Lock()
	x.closed = true
	x.mu.Unlock()
}

func (x *Exec) Answer(string, bool, bool)          {}
func (x *Exec) AnswerWith(string, json.RawMessage) {}

// SetMode and SetModel take effect from the next message.
func (x *Exec) SetMode(mode string) { x.mu.Lock(); x.Mode = mode; x.mu.Unlock() }
func (x *Exec) SetModel(model string) {
	x.mu.Lock()
	x.Model = model
	x.mu.Unlock()
}

func either(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}

// StartOpenCode drives `opencode run`. A session is OpenCode's own: the first message names none, the
// ID in its output is kept (and sent as a Session event), and the next messages resume it. A session
// given, after a restart, is resumed from the first. An ID made up here is refused by the free tier.
// Its effort is the model's variant, as OpenCode names one: provider/model#high.
// The pipeline's modes: plan uses OpenCode's plan agent, default leaves its permission settings to
// decide, and the others allow what they don't deny (--auto).
func StartOpenCode(command, dir, session string, env []string, model, effort, mode string, on func(Event)) *Exec {
	x := &Exec{dir: dir, env: env, on: on, Model: model, Effort: effort, Mode: mode, session: session}
	x.args = func(text string) []string {
		args := []string{command, "run", "--format", "json"}
		if x.session != "" {
			args = append(args, "--session", x.session)
		}
		if x.Model != "" {
			args = append(args, "--model", OpenCodeModel(x.Model, x.Effort))
		}
		switch x.Mode {
		case "plan":
			args = append(args, "--agent", "plan")
		case "acceptEdits", "auto", "bypassPermissions":
			args = append(args, "--auto")
		}
		return append(append(args, x.Extra...), text)
	}
	x.parse = parseOpenCode
	return x
}

// parseOpenCode reads a line of `opencode run --format json`.
func parseOpenCode(data []byte, x *Exec) []Event {
	var l struct {
		Type      string          `json:"type"`
		SessionID string          `json:"sessionID"`
		Error     json.RawMessage `json:"error"`
		Part      struct {
			ID     string  `json:"id"`
			Text   string  `json:"text"`
			Tool   string  `json:"tool"`
			Cost   float64 `json:"cost"`
			Tokens struct {
				Input     int `json:"input"`
				Output    int `json:"output"`
				Reasoning int `json:"reasoning"`
				Cache     struct {
					Read  int `json:"read"`
					Write int `json:"write"`
				} `json:"cache"`
			} `json:"tokens"`
			State struct {
				Status string          `json:"status"`
				Input  json.RawMessage `json:"input"`
				Output string          `json:"output"`
				Error  string          `json:"error"`
			} `json:"state"`
		} `json:"part"`
	}
	if json.Unmarshal(data, &l) != nil {
		return nil
	}
	p := l.Part
	var learned []Event
	if l.SessionID != "" { // Only this run's own output names the session: others may share the folder.
		x.mu.Lock()
		if x.session == "" {
			x.session = l.SessionID
			learned = []Event{{Kind: Session, ID: l.SessionID}}
		}
		x.mu.Unlock()
	}
	switch l.Type {
	case "text":
		if strings.TrimSpace(p.Text) != "" {
			return append(learned, Event{Kind: Text, Text: p.Text})
		}
	case "reasoning":
		return append(learned, Event{Kind: Thinking})
	case "tool_use":
		tool := toolName(p.Tool)
		failed := p.State.Status == "error"
		return append(learned,
			Event{Kind: ToolCall, Tool: tool, Input: summary(p.State.Input), ID: p.ID, Raw: p.State.Input},
			Event{Kind: ToolResult, ID: p.ID, Text: either(failed, p.State.Error, p.State.Output), IsError: failed})
	case "step_finish":
		x.mu.Lock()
		x.cost += p.Cost
		t := p.Tokens
		x.tokens.Add(Tokens{In: t.Input, Out: t.Output + t.Reasoning, CacheRead: t.Cache.Read, CacheWrite: t.Cache.Write})
		x.mu.Unlock()
	case "error":
		return append(learned, Event{Kind: Done, IsError: true, Text: errorText(l.Error)})
	}
	return learned
}

// StartCodex drives `codex exec --json`, resuming its thread from the second message (or from a
// session given, after a restart). Codex can't ask in a run like this, so the modes choose its
// sandbox: plan and default read only, acceptEdits and auto write in the folder (--full-auto), and
// bypassPermissions has none.
func StartCodex(command, dir, session string, env []string, model, effort, mode string, on func(Event)) *Exec {
	x := &Exec{dir: dir, env: env, on: on, Model: model, Effort: effort, Mode: mode, session: session}
	x.args = func(text string) []string {
		args := []string{command, "exec"}
		if x.session != "" {
			args = append(args, "resume", x.session)
		}
		args = append(args, "--json", "--skip-git-repo-check")
		if x.Model != "" {
			args = append(args, "--model", x.Model)
		}
		if x.Effort != "" {
			args = append(args, "-c", fmt.Sprintf("model_reasoning_effort=%q", x.Effort))
		}
		switch x.Mode {
		case "acceptEdits", "auto":
			args = append(args, "--full-auto")
		case "bypassPermissions":
			args = append(args, "--dangerously-bypass-approvals-and-sandbox")
		default:
			args = append(args, "--sandbox", "read-only")
		}
		return append(append(args, x.Extra...), text)
	}
	x.parse = parseCodex
	return x
}

// parseCodex reads a line of `codex exec --json`.
func parseCodex(data []byte, x *Exec) []Event {
	var l struct {
		Type     string `json:"type"`
		ThreadID string `json:"thread_id"`
		Message  string `json:"message"`
		Usage    struct {
			Input  int `json:"input_tokens"`
			Cached int `json:"cached_input_tokens"`
			Output int `json:"output_tokens"`
		} `json:"usage"`
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Item struct {
			ID      string `json:"id"`
			Type    string `json:"type"`
			Text    string `json:"text"`
			Command string `json:"command"`
			Output  string `json:"aggregated_output"`
			Exit    *int   `json:"exit_code"`
			Status  string `json:"status"`
			Server  string `json:"server"`
			Tool    string `json:"tool"`
			Changes []struct {
				Path string `json:"path"`
				Kind string `json:"kind"`
			} `json:"changes"`
		} `json:"item"`
	}
	if json.Unmarshal(data, &l) != nil {
		return nil
	}
	it := l.Item
	switch l.Type {
	case "thread.started", "thread.resumed":
		if l.ThreadID != "" {
			x.mu.Lock()
			x.session = l.ThreadID
			x.mu.Unlock()
			return []Event{{Kind: Session, ID: l.ThreadID}}
		}
	case "item.completed":
		switch it.Type {
		case "agent_message":
			return []Event{{Kind: Text, Text: it.Text}}
		case "reasoning":
			return []Event{{Kind: Thinking}}
		case "command_execution":
			failed := it.Status == "failed" || it.Exit != nil && *it.Exit != 0
			return []Event{{Kind: ToolCall, Tool: "Bash", Input: it.Command, ID: it.ID}, {Kind: ToolResult, ID: it.ID, Text: it.Output, IsError: failed}}
		case "file_change":
			var paths []string
			for _, c := range it.Changes {
				paths = append(paths, c.Path)
			}
			return []Event{{Kind: ToolCall, Tool: "Edit", Input: strings.Join(paths, ", "), ID: it.ID}, {Kind: ToolResult, ID: it.ID, IsError: it.Status == "failed"}}
		case "mcp_tool_call":
			return []Event{{Kind: ToolCall, Tool: it.Server + "." + it.Tool, ID: it.ID}, {Kind: ToolResult, ID: it.ID, IsError: it.Status == "failed"}}
		case "error":
			return []Event{{Kind: Done, IsError: true, Text: it.Text}}
		}
	case "turn.completed": // Codex counts the cached input in the input.
		u := l.Usage
		x.mu.Lock()
		x.tokens.Add(Tokens{In: max(0, u.Input-u.Cached), Out: u.Output, CacheRead: u.Cached})
		x.mu.Unlock()
	case "turn.failed":
		return []Event{{Kind: Done, IsError: true, Text: l.Error.Message}}
	case "error":
		return []Event{{Kind: Done, IsError: true, Text: l.Message}}
	}
	return nil
}

// toolName is a tool's name as Claude Code's read: "bash" or "shell" is Bash.
func toolName(name string) string {
	switch name {
	case "bash", "shell":
		return "Bash"
	case "":
		return "Tool"
	}
	return strings.ToUpper(name[:1]) + name[1:]
}

// errorText is the message in an error, whatever shape it has.
func errorText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var e struct {
		Message string `json:"message"`
		Name    string `json:"name"`
		Data    struct {
			Message string `json:"message"`
		} `json:"data"`
	}
	json.Unmarshal(raw, &e) //nolint:errcheck // Anything else says what it can.
	return either(e.Data.Message != "", e.Data.Message, either(e.Message != "", e.Message, e.Name))
}

// OpenCodeModel is a model with its variant, as `opencode run --model` takes it. A variant given in
// the model already wins, and a variant needs a model.
func OpenCodeModel(model, effort string) string {
	if model == "" || effort == "" || strings.Contains(model, "#") {
		return model
	}
	return model + "#" + effort
}

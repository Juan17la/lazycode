// Package session holds what's known about AI tools and their sessions (doc 10): how to start and
// resume one, what's saved, and when one can sleep. The tabs themselves belong to the app.
package session

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Harness is how to run one AI tool (Q-35, Q-59). Defaults are data, so a user can fix a changed
// flag without a new release.
type Harness struct {
	Name       string   `toml:"name"`
	Command    string   `toml:"command"`
	StartArgs  []string `toml:"start_args"`
	ResumeArgs []string `toml:"resume_args"`
	ForkArgs   []string `toml:"fork_args"` // A new session from a past one, {from}, as {id} (O2).
	// Driving the tool without its screen, as a pipeline's agent: one run per message. Format is how
	// its output reads: "claude", "codex" and "opencode" have their own drivers, "gemini" is the
	// stream-json of Gemini CLI and its forks, and "text" takes what it prints as the answer.
	// HeadlessArgs has {prompt}, and {options} where the model, effort, resume and permission
	// arguments go (else they go first). An empty Format can't be a pipeline's agent.
	Format             string              `toml:"format"`
	HeadlessArgs       []string            `toml:"headless_args"`
	ModelArgs          []string            `toml:"model_args"`           // With {model}, when one is chosen.
	EffortArgs         []string            `toml:"effort_args"`          // With {effort}, when one is chosen.
	ResumeHeadlessArgs []string            `toml:"resume_headless_args"` // With {session}, the tool's own ID, from the second message.
	PermArgs           map[string][]string `toml:"perm_args"`            // For "ask", "critical" and "all".
	Models             []string            `toml:"models"`               // To offer, besides its default and Other.
	Efforts            []string            `toml:"efforts"`
	// Catalog marks a known tool that's only offered once it's installed.
	Catalog bool `toml:"-"`
}

// Headless reports whether the tool can be driven without its screen.
func (h Harness) Headless() bool { return h.Format != "" }

// CanResume reports whether stopping a session started here can be undone. A resume that needs an ID
// needs a start that gave the tool one (Codex's doesn't). Without it, a click starts a new session
// (Q-59), and it never sleeps automatically (Q-77).
func (h Harness) CanResume() bool {
	takesID := func(args []string) bool {
		return slices.ContainsFunc(args, func(arg string) bool { return strings.Contains(arg, "{id") })
	}
	return len(h.ResumeArgs) > 0 && (!takesID(h.ResumeArgs) || takesID(h.StartArgs))
}

// LearnsID reports whether the tool makes its own session ID, which is learned after it starts and
// resumes as {tool_id} (OpenCode: the free tier refuses an ID made up here). Until it's known, a click
// starts a new session.
func (h Harness) LearnsID() bool { return slices.Contains(h.ResumeArgs, "{tool_id}") }

// Defaults returns the tools that open instantly. Claude Code and OpenCode's flags were tested
// (M0-08). Codex's weren't, because it wasn't installed: it can't be given an ID, so only its past
// sessions resume, from History. OpenCode has no fork. The catalog after them is offered once it's
// installed; their headless flags come from each tool's own documentation, and weren't run here.
func Defaults() []Harness {
	return []Harness{
		{Name: "Claude Code", Command: "claude", StartArgs: []string{"--session-id", "{id}"}, ResumeArgs: []string{"--resume", "{id}"},
			ForkArgs: []string{"--resume", "{from}", "--fork-session", "--session-id", "{id}"}, Format: "claude"},
		{Name: "OpenCode", Command: "opencode", StartArgs: []string{"--standalone"}, ResumeArgs: []string{"--standalone", "--session", "{tool_id}"},
			Format: "opencode"},
		{Name: "Codex", Command: "codex", ResumeArgs: []string{"resume", "{id}"}, ForkArgs: []string{"fork", "{from}"}, Format: "codex",
			Efforts: []string{"minimal", "low", "medium", "high"}},
		{Name: "Gemini CLI", Command: "gemini", Catalog: true, Format: "gemini",
			HeadlessArgs: []string{"{options}", "--output-format", "stream-json", "-p", "{prompt}"},
			ModelArgs:    []string{"-m", "{model}"}, ResumeHeadlessArgs: []string{"--resume", "{session}"},
			PermArgs: map[string][]string{"ask": {"--approval-mode", "default"}, "critical": {"--approval-mode", "auto_edit"}, "all": {"--approval-mode", "yolo"}}},
		{Name: "Qwen Code", Command: "qwen", Catalog: true, Format: "gemini",
			HeadlessArgs: []string{"{options}", "--output-format", "stream-json", "-p", "{prompt}"},
			ModelArgs:    []string{"-m", "{model}"}, ResumeHeadlessArgs: []string{"--resume", "{session}"},
			PermArgs: map[string][]string{"ask": {"--approval-mode", "default"}, "critical": {"--approval-mode", "auto-edit"}, "all": {"--approval-mode", "yolo"}}},
		{Name: "Cursor Agent", Command: "cursor-agent", Catalog: true, Format: "text",
			HeadlessArgs: []string{"{options}", "--output-format", "text", "-p", "{prompt}"},
			ModelArgs:    []string{"--model", "{model}"}, ResumeHeadlessArgs: []string{"--resume", "{session}"},
			PermArgs: map[string][]string{"all": {"--force"}}},
		{Name: "Copilot CLI", Command: "copilot", Catalog: true, Format: "text",
			HeadlessArgs: []string{"{options}", "-p", "{prompt}"}, ModelArgs: []string{"--model", "{model}"},
			PermArgs: map[string][]string{"critical": {"--allow-all-tools", "--deny-tool", "shell(rm)", "--deny-tool", "shell(git push)"}, "all": {"--allow-all-tools"}}},
		{Name: "Aider", Command: "aider", Catalog: true, Format: "text",
			HeadlessArgs: []string{"{options}", "--no-pretty", "--no-stream", "--message", "{prompt}"}, ModelArgs: []string{"--model", "{model}"},
			PermArgs: map[string][]string{"ask": {"--yes-always", "--no-auto-commits"}, "critical": {"--yes-always", "--no-auto-commits"}, "all": {"--yes-always"}}},
		{Name: "Amp", Command: "amp", Catalog: true, Format: "text",
			HeadlessArgs: []string{"{options}", "-x", "{prompt}"},
			PermArgs:     map[string][]string{"all": {"--dangerously-allow-all"}}},
		{Name: "Goose", Command: "goose", Catalog: true, Format: "text", HeadlessArgs: []string{"run", "{options}", "--no-session", "-t", "{prompt}"}},
		{Name: "Crush", Command: "crush", Catalog: true, Format: "text", HeadlessArgs: []string{"run", "{options}", "{prompt}"},
			PermArgs: map[string][]string{"all": {"--yolo"}}},
	}
}

// Merge adds the user's tools to the defaults. One with the same name replaces the default, keeping
// the default's headless settings where it gives none.
func Merge(user []Harness) []Harness {
	all := Defaults()
	for _, h := range user {
		if i := slices.IndexFunc(all, func(d Harness) bool { return d.Name == h.Name }); i >= 0 {
			d := all[i]
			if h.Format == "" {
				h.Format, h.HeadlessArgs, h.ResumeHeadlessArgs = d.Format, d.HeadlessArgs, d.ResumeHeadlessArgs
			}
			h.ModelArgs = orArgs(h.ModelArgs, d.ModelArgs)
			h.EffortArgs = orArgs(h.EffortArgs, d.EffortArgs)
			h.Models = orArgs(h.Models, d.Models)
			h.Efforts = orArgs(h.Efforts, d.Efforts)
			if h.PermArgs == nil {
				h.PermArgs = d.PermArgs
			}
			all[i] = h
		} else {
			all = append(all, h)
		}
	}
	return all
}

func orArgs(a, b []string) []string {
	if len(a) > 0 {
		return a
	}
	return b
}

// Args returns the command line for this tool. A tool that takes no ID starts fresh each time.
func (h Harness) Args(id string, resume bool) []string { return h.ArgsTool(id, "", resume) }

// ArgsTool is Args for a tool whose own session ID, {tool_id}, is known.
func (h Harness) ArgsTool(id, toolID string, resume bool) []string {
	args := h.StartArgs
	if resume && len(h.ResumeArgs) > 0 {
		args = h.ResumeArgs
	}
	return h.expand(args, id, "", toolID)
}

// Fork returns the command line for a new session id from the past session from.
func (h Harness) Fork(from, id string) []string { return h.expand(h.ForkArgs, id, from, "") }

func (h Harness) expand(args []string, id, from, toolID string) []string {
	r := strings.NewReplacer("{id_hex}", strings.ReplaceAll(id, "-", ""), "{id}", id, "{from}", from, "{tool_id}", toolID)
	out := []string{h.Command}
	for _, arg := range args {
		out = append(out, r.Replace(arg))
	}
	return out
}

// NewID returns a random UUID, which the tool is then told to use. So LazyCode knows which session
// is which without reading the tool's files (M0-08).
func NewID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:], nil
}

// Session is what's saved about one. Removing a session only hides it (Q-60).
type Session struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Harness string `json:"harness"`
	Dir     string `json:"directory"`
	Hidden  bool   `json:"hidden,omitempty"`
	Pinned  bool   `json:"pinned,omitempty"` // Listed first.
	Past    bool   `json:"past,omitempty"`   // Found in History, so the ID is the tool's own and resumes.
	// A native chat's (O3), kept for when it starts again.
	Mode     string `json:"mode,omitempty"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
	Approve  string `json:"approve,omitempty"`  // "risky", "all" or "custom" (Perms), for a pipeline's agents. Empty follows the settings.
	Perms    string `json:"perms,omitempty"`    // With "custom": kind=allow|ask|deny for each kind of call, by commas.
	Headless bool   `json:"headless,omitempty"` // A tool other than Claude Code driven as a chat, as a pipeline's agents are.
	ToolID   string `json:"tool_id,omitempty"`  // The tool's own session ID, for one that can't be given ours (Codex, OpenCode).
	// A pipeline's agent: Pipeline is its run's ID, the same for all of the run's agents, PipeTitle what the
	// run was asked, and Shown that the user asked to see it with the other threads.
	Pipeline  string `json:"pipeline,omitempty"`
	PipeTitle string `json:"pipe_title,omitempty"`
	Shown     bool   `json:"shown,omitempty"`
	// O5: a thread in its own worktree has its branch, and the folder it was made from, which it's listed under.
	Worktree string    `json:"worktree,omitempty"`
	Base     string    `json:"base,omitempty"`
	Created  time.Time `json:"created,omitzero"` // Orders the AI tree, newest first.
	Used     time.Time `json:"used,omitzero"`    // AI mode comes back to the last one used.
}

// Status is what a session is doing (doc 10).
type Status int

// The states of a session.
const (
	Sleeping  Status = iota // No process, and a click resumes it.
	Running                 // The tool is alive.
	Attention               // It looks finished, or it's asking for something.
	Exited                  // It ended by itself, and its tab is showing that.
)

// StatePath returns where sessions are saved. It's in the cache folder, as losing it only loses the
// list (doc 08).
func StatePath() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "lazycode", "state", "sessions.json"), nil
}

// Load reads the saved sessions. A missing file means none. A broken one returns an error, and none.
func Load(path string) ([]Session, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var sessions []Session
	if err := json.Unmarshal(data, &sessions); err != nil {
		return nil, fmt.Errorf("saved sessions can't be read: %w", err)
	}
	return sessions, nil
}

// Save writes the sessions in one step, so a crash keeps the last good list.
func Save(path string, sessions []Session) error {
	data, err := json.MarshalIndent(sessions, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".sessions-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name()) //nolint:errcheck // Already renamed, unless something failed.
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}

// SleepCheck is what's known when deciding whether a session can sleep.
type SleepCheck struct {
	After      time.Duration // How long without output. Zero turns sleeping off.
	SinceOut   time.Duration
	Focused    bool
	CanResume  bool
	CPUSamples [2]time.Duration // Total CPU of the tool and everything it started, a while apart.
	SampleOK   bool
}

// busyCPU is how much CPU between two samples means it's still working on something.
const busyCPU = time.Second

// ShouldSleep applies Q-77's rules, which all have to hold. Stopping a tool that's working costs far
// more than keeping an idle one, so anything unknown means no.
//
// The rule says nothing the tool started is busy. That means using CPU, not merely alive: AI tools keep
// idle helpers such as language and MCP servers for as long as they run.
func ShouldSleep(c SleepCheck) bool {
	return c.After > 0 && c.SinceOut >= c.After && !c.Focused && c.CanResume &&
		c.SampleOK && c.CPUSamples[1]-c.CPUSamples[0] < busyCPU
}

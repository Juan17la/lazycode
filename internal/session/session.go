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
	// Catalog marks a known tool that's only offered once it's installed.
	Catalog bool `toml:"-"`
}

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
// installed, and opens in its own screen.
func Defaults() []Harness {
	return []Harness{
		{Name: "Claude Code", Command: "claude", StartArgs: []string{"--session-id", "{id}"}, ResumeArgs: []string{"--resume", "{id}"},
			ForkArgs: []string{"--resume", "{from}", "--fork-session", "--session-id", "{id}"}},
		{Name: "OpenCode", Command: "opencode", StartArgs: []string{"--standalone"}, ResumeArgs: []string{"--standalone", "--session", "{tool_id}"}},
		{Name: "Codex", Command: "codex", ResumeArgs: []string{"resume", "{id}"}, ForkArgs: []string{"fork", "{from}"}},
		{Name: "Gemini CLI", Command: "gemini", Catalog: true},
		{Name: "Qwen Code", Command: "qwen", Catalog: true},
		{Name: "Cursor Agent", Command: "cursor-agent", Catalog: true},
		{Name: "Copilot CLI", Command: "copilot", Catalog: true},
		{Name: "Aider", Command: "aider", Catalog: true},
		{Name: "Amp", Command: "amp", Catalog: true},
		{Name: "Goose", Command: "goose", Catalog: true},
		{Name: "Crush", Command: "crush", Catalog: true},
	}
}

// Merge adds the user's tools to the defaults. One with the same name replaces the default.
func Merge(user []Harness) []Harness {
	all := Defaults()
	for _, h := range user {
		if i := slices.IndexFunc(all, func(d Harness) bool { return d.Name == h.Name }); i >= 0 {
			all[i] = h
		} else {
			all = append(all, h)
		}
	}
	return all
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
	Pinned  bool   `json:"pinned,omitempty"`  // Listed first.
	Past    bool   `json:"past,omitempty"`    // Found in History, so the ID is the tool's own and resumes.
	ToolID  string `json:"tool_id,omitempty"` // The tool's own session ID, for one that can't be given ours (Codex, OpenCode).
	// Only read: a thread saved with either was a pipeline's agent or a chat, both removed, and is dropped.
	Pipeline string `json:"pipeline,omitempty"`
	Headless bool   `json:"headless,omitempty"`
	// O5: a thread in its own worktree has its branch, and the folder it was made from, which it's listed under.
	Worktree string    `json:"worktree,omitempty"`
	Base     string    `json:"base,omitempty"`
	Bot      string    `json:"bot,omitempty"`    // A Lazy Bot's thread has the bot's file name (doc 18).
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

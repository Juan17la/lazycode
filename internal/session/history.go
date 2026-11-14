package session

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// History (doc 17, O2) is every tool's past sessions, read from the tools' own files, which are never
// written. Claude Code and Codex keep JSON lines; OpenCode is asked through its own command.

// Past is one past session, as the list needs it. Turns are only read when it's opened.
type Past struct {
	Harness string
	ID      string // What the tool's resume flag takes, as {id} (OpenCode's without its "ses_").
	Title   string
	Dir     string
	Updated time.Time
	Path    string // The file, for Claude Code and Codex.
}

// Turn is one message of a past session. Role is "user", "assistant" or "tool".
type Turn struct{ Role, Text string }

// headBytes and tailBytes are how much of a file the list reads: Claude's folder can hold a GB, and
// the title and folder are near the ends.
const headBytes, tailBytes = 256 << 10, 64 << 10

// AllHistory reads every tool's past sessions, newest first. dirs are the folders OpenCode is asked
// about, as it only lists one project at a time.
func AllHistory(dirs []string) []Past {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	all := ClaudeHistory(filepath.Join(home, ".claude", "projects"))
	all = append(all, CodexHistory(filepath.Join(home, ".codex", "sessions"))...)
	all = append(all, OpenCodeHistory(dirs)...)
	slices.SortStableFunc(all, func(l, r Past) int { return r.Updated.Compare(l.Updated) })
	return all
}

// record is the parts of a Claude Code or Codex line that are used.
type record struct {
	Type        string          `json:"type"`
	Cwd         string          `json:"cwd"`
	IsMeta      bool            `json:"isMeta"`
	IsSidechain bool            `json:"isSidechain"`
	CustomTitle string          `json:"customTitle"`
	Message     json.RawMessage `json:"message"`
	Payload     json.RawMessage `json:"payload"`
}

type message struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type part struct {
	Type string `json:"type"`
	Text string `json:"text"`
	Name string `json:"name"`
}

// texts returns a message content's text parts and the names of its tool calls. Content is a string,
// or a list of parts.
func texts(content json.RawMessage) (text []string, tools []string) {
	var s string
	if json.Unmarshal(content, &s) == nil {
		return []string{s}, nil
	}
	var parts []part
	json.Unmarshal(content, &parts) //nolint:errcheck // Anything else has no text.
	for _, p := range parts {
		switch p.Type {
		case "text", "input_text", "output_text":
			text = append(text, p.Text)
		case "tool_use", "function_call":
			tools = append(tools, p.Name)
		}
	}
	return text, tools
}

// asked reports whether a user message is something typed, not what the tool adds, such as a command's
// output or the environment, which start with a tag.
func asked(text string) bool {
	text = strings.TrimSpace(text)
	return text != "" && !strings.HasPrefix(text, "<")
}

// lines returns the complete JSON lines of part of a file.
func lines(f *os.File, offset, n int64) [][]byte {
	buf := make([]byte, n)
	got, _ := f.ReadAt(buf, offset)
	out := bytes.Split(buf[:got], []byte("\n"))
	if offset > 0 && len(out) > 0 {
		out = out[1:] // Starts mid-line.
	}
	return out
}

// ClaudeHistory lists Claude Code's sessions: one file per session, named by its ID.
func ClaudeHistory(root string) []Past {
	files, _ := filepath.Glob(filepath.Join(root, "*", "*.jsonl"))
	var out []Past
	for _, path := range files {
		if p, ok := claudePast(path); ok {
			out = append(out, p)
		}
	}
	return out
}

func claudePast(path string) (Past, bool) {
	f, err := os.Open(path)
	if err != nil {
		return Past{}, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Past{}, false
	}
	p := Past{Harness: "Claude Code", ID: strings.TrimSuffix(filepath.Base(path), ".jsonl"), Updated: info.ModTime(), Path: path}
	var first string
	for _, line := range lines(f, 0, headBytes) {
		var r record
		if json.Unmarshal(line, &r) != nil {
			continue
		}
		if p.Dir == "" {
			p.Dir = r.Cwd
		}
		if first == "" && r.Type == "user" && !r.IsMeta && !r.IsSidechain {
			var m message
			json.Unmarshal(r.Message, &m) //nolint:errcheck // Checked by its text.
			if text, _ := texts(m.Content); len(text) > 0 && asked(text[0]) {
				first = text[0]
			}
		}
		if p.Dir != "" && first != "" {
			break
		}
	}
	if first == "" {
		return Past{}, false // Nothing was ever asked in it.
	}
	p.Title = oneLine(first)
	for _, line := range lines(f, max(0, info.Size()-tailBytes), tailBytes) {
		var r record
		if json.Unmarshal(line, &r) == nil && r.Type == "custom-title" && r.CustomTitle != "" {
			p.Title = r.CustomTitle // The last one wins: it's renamed in place.
		}
	}
	return p, true
}

// CodexHistory lists Codex's sessions: files under dated folders, whose first line names the session.
func CodexHistory(root string) []Past {
	var out []Past
	filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error { //nolint:errcheck // A missing folder is no history.
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".jsonl") {
			return nil
		}
		if p, ok := codexPast(path); ok {
			out = append(out, p)
		}
		return nil
	})
	return out
}

type codexPayload struct {
	ID      string          `json:"id"`
	Cwd     string          `json:"cwd"`
	Type    string          `json:"type"`
	Role    string          `json:"role"`
	Name    string          `json:"name"`
	Content json.RawMessage `json:"content"`
}

func codexPast(path string) (Past, bool) {
	f, err := os.Open(path)
	if err != nil {
		return Past{}, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Past{}, false
	}
	p := Past{Harness: "Codex", Updated: info.ModTime(), Path: path}
	for _, line := range lines(f, 0, headBytes) {
		var r record
		var pl codexPayload
		if json.Unmarshal(line, &r) != nil || json.Unmarshal(r.Payload, &pl) != nil {
			continue
		}
		switch {
		case r.Type == "session_meta":
			p.ID, p.Dir = pl.ID, pl.Cwd
		case r.Type == "response_item" && pl.Type == "message" && pl.Role == "user" && p.Title == "":
			if text, _ := texts(pl.Content); len(text) > 0 && asked(text[0]) {
				p.Title = oneLine(text[0])
			}
		}
		if p.ID != "" && p.Title != "" {
			return p, true
		}
	}
	return Past{}, false
}

// OpenCodeHistory asks OpenCode for each folder's sessions, and the first message of each for its
// title. Without OpenCode it's none.
func OpenCodeHistory(dirs []string) []Past {
	if _, err := exec.LookPath("opencode"); err != nil {
		return nil
	}
	var out []Past
	seen := map[string]bool{}
	for _, dir := range dirs {
		cmd := exec.Command("opencode", "session", "list", "--format", "json", "-n", "20")
		cmd.Dir = dir
		data, err := cmd.Output()
		if err != nil {
			continue
		}
		var list []struct {
			ID        string `json:"id"`
			Updated   int64  `json:"updated"`
			Directory string `json:"directory"`
		}
		if json.Unmarshal(data, &list) != nil {
			continue
		}
		for _, s := range list {
			if seen[s.ID] {
				continue
			}
			seen[s.ID] = true
			p := Past{Harness: "OpenCode", ID: strings.TrimPrefix(s.ID, "ses_"), Dir: s.Directory, Updated: time.UnixMilli(s.Updated), Title: "OpenCode session"}
			if turns, err := readOpenCode(p); err == nil {
				if i := slices.IndexFunc(turns, func(t Turn) bool { return t.Role == "user" }); i >= 0 {
					p.Title = oneLine(turns[i].Text)
				}
			}
			out = append(out, p)
		}
	}
	return out
}

// Read returns a past session's messages.
func Read(p Past) ([]Turn, error) {
	if p.Harness == "OpenCode" {
		return readOpenCode(p)
	}
	data, err := os.ReadFile(p.Path)
	if err != nil {
		return nil, err
	}
	var turns []Turn
	add := func(role string, content json.RawMessage) {
		text, tools := texts(content)
		for _, t := range text {
			if role != "user" || asked(t) {
				turns = append(turns, Turn{role, strings.TrimSpace(t)})
			}
		}
		for _, name := range tools {
			turns = append(turns, Turn{"tool", name})
		}
	}
	for _, line := range bytes.Split(data, []byte("\n")) {
		var r record
		if json.Unmarshal(line, &r) != nil || r.IsMeta || r.IsSidechain {
			continue
		}
		switch r.Type {
		case "user", "assistant": // Claude Code.
			var m message
			if json.Unmarshal(r.Message, &m) == nil {
				add(r.Type, m.Content)
			}
		case "response_item": // Codex.
			var pl codexPayload
			if json.Unmarshal(r.Payload, &pl) != nil {
				continue
			}
			switch pl.Type {
			case "message":
				add(pl.Role, pl.Content)
			case "function_call":
				turns = append(turns, Turn{"tool", pl.Name})
			}
		}
	}
	return turns, nil
}

func readOpenCode(p Past) ([]Turn, error) {
	cmd := exec.Command("opencode", "session", "export", "ses_"+p.ID)
	cmd.Dir = p.Dir
	data, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return parseOpenCode(bytes.NewReader(data))
}

// parseOpenCode reads `opencode session export`: user messages carry text, and assistant ones parts.
func parseOpenCode(r io.Reader) ([]Turn, error) {
	var export struct {
		Messages []struct {
			Type    string `json:"type"`
			Text    string `json:"text"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
				Tool string `json:"tool"`
			} `json:"content"`
		} `json:"messages"`
	}
	if err := json.NewDecoder(r).Decode(&export); err != nil {
		return nil, err
	}
	var turns []Turn
	for _, m := range export.Messages {
		switch m.Type {
		case "user":
			turns = append(turns, Turn{"user", m.Text})
		case "assistant":
			for _, c := range m.Content {
				switch {
				case c.Type == "text" && c.Text != "":
					turns = append(turns, Turn{"assistant", c.Text})
				case c.Tool != "":
					turns = append(turns, Turn{"tool", c.Tool})
				}
			}
		}
	}
	return turns, nil
}

// oneLine is a message's first line, short enough for a list.
func oneLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if r := []rune(s); len(r) > 80 {
		s = string(r[:80]) + "…"
	}
	return s
}

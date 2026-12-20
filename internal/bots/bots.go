// Package bots reads the Lazy Bots (doc 18): AI teammates with one role each, written as Markdown
// files with a TOML header. Built-in ones ship in the binary; the user's and the project's replace or
// extend them by file name. A bot runs as a thread of a tool the user already has.
package bots

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

//go:embed builtin/*.md
var builtin embed.FS

// TeamFile is the shared rules every bot gets before its role.
const TeamFile = "team"

// order is how the built-in bots are listed: plan, build, check, then the rest.
var order = []string{"architect", "builder", "debugger", "qa", "ui", "reviewer", "security", "refactorer", "docs", "devops"}

// Modes a bot can run in.
var Modes = []string{"plan", "edit", "ask"}

// Bot is one role.
type Bot struct {
	ID       string // The file name without .md, which a user's file of the same name replaces.
	Name     string
	Badge    string // Two letters, shown in its colour.
	Summary  string
	Tool     string // A [[harness]] name; empty is the default tool.
	Model    string
	Mode     string // plan, edit or ask.
	Worktree bool
	Starters []string
	Args     []string
	Prompt   string // The role, after the team rules.
	Path     string // The file it was last changed by; empty for a built-in one.
}

type header struct {
	Extends  string   `toml:"extends,omitempty"`
	Name     string   `toml:"name"`
	Badge    string   `toml:"badge"`
	Summary  string   `toml:"summary"`
	Tool     string   `toml:"tool,omitempty"`
	Model    string   `toml:"model,omitempty"`
	Mode     string   `toml:"mode"`
	Worktree *bool    `toml:"worktree"`
	Starters []string `toml:"starters"`
	Args     []string `toml:"args,omitempty"`
}

// Set is every bot found, and the team rules.
type Set struct {
	Bots []Bot
	Team string
	Errs []error // Files that couldn't be read; they're left out.
}

// Find returns the bot with this ID, or nil.
func (s *Set) Find(id string) *Bot {
	if i := slices.IndexFunc(s.Bots, func(b Bot) bool { return b.ID == id }); i >= 0 {
		return &s.Bots[i]
	}
	return nil
}

// Load reads the built-in bots, then each folder's *.md in turn, so a later folder wins. A missing
// folder is fine.
func Load(dirs ...string) Set {
	var s Set
	entries, _ := builtin.ReadDir("builtin") //nolint:errcheck // Embedded: it's there.
	for _, e := range entries {
		data, _ := builtin.ReadFile(path.Join("builtin", e.Name())) //nolint:errcheck // Embedded.
		s.add(strings.TrimSuffix(e.Name(), ".md"), "", data)
	}
	for _, dir := range dirs {
		files, _ := filepath.Glob(filepath.Join(dir, "*.md")) //nolint:errcheck // A bad pattern can't happen.
		// A file may extend one later in the same folder, so those wait until nothing more resolves.
		for waiting := files; len(waiting) > 0; {
			var later []string
			for _, f := range waiting {
				if s.waits(f) {
					later = append(later, f)
				} else {
					s.load(f)
				}
			}
			if len(later) == len(waiting) { // Nothing resolved: report them all.
				for _, f := range later {
					s.load(f)
				}
				break
			}
			waiting = later
		}
	}
	slices.SortStableFunc(s.Bots, func(a, b Bot) int {
		ia, ib := rank(a.ID), rank(b.ID)
		if ia != ib {
			return ia - ib
		}
		return strings.Compare(a.Name, b.Name)
	})
	return s
}

func rank(id string) int {
	if i := slices.Index(order, id); i >= 0 {
		return i
	}
	return len(order)
}

// waits says whether f extends a bot that isn't loaded yet.
func (s *Set) waits(f string) bool {
	data, err := os.ReadFile(f)
	if err != nil {
		return false
	}
	h, _, err := Parse(data)
	return err == nil && h.Extends != "" && s.Find(h.Extends) == nil
}

func (s *Set) load(f string) {
	data, err := os.ReadFile(f)
	if err != nil {
		s.Errs = append(s.Errs, err)
		return
	}
	s.add(strings.TrimSuffix(filepath.Base(f), ".md"), f, data)
}

// add reads one file over what's there.
func (s *Set) add(id, file string, data []byte) {
	h, body, err := Parse(data)
	if err == nil && id == "" {
		err = errors.New("the file has no name before .md")
	}
	if err != nil {
		s.Errs = append(s.Errs, fmt.Errorf("%s: %w", either(file == "", id+".md", file), err))
		return
	}
	if id == TeamFile {
		s.Team = body
		return
	}
	var b Bot
	if h.Extends != "" {
		base := s.Find(h.Extends)
		if base == nil {
			s.Errs = append(s.Errs, fmt.Errorf("%s: extends %q, which isn't a bot", file, h.Extends))
			return
		}
		b = *base
		if body != "" {
			b.Prompt += "\n\n# Also\n\n" + body
		}
	} else {
		b = Bot{Prompt: body, Mode: "edit"}
	}
	b.ID, b.Path = id, file
	set := func(dst *string, v string) {
		if v != "" {
			*dst = v
		}
	}
	set(&b.Name, h.Name)
	set(&b.Badge, h.Badge)
	set(&b.Summary, h.Summary)
	set(&b.Tool, h.Tool)
	set(&b.Model, h.Model)
	set(&b.Mode, h.Mode)
	if h.Worktree != nil {
		b.Worktree = *h.Worktree
	}
	if h.Starters != nil {
		b.Starters = h.Starters
	}
	if h.Args != nil {
		b.Args = h.Args
	}
	if !slices.Contains(Modes, b.Mode) {
		s.Errs = append(s.Errs, fmt.Errorf("%s: mode %q isn't plan, edit or ask", file, b.Mode))
		return
	}
	if b.Name == "" {
		b.Name = id
	}
	if b.Badge == "" {
		r := []rune(id)
		b.Badge = strings.ToUpper(string(r[:min(2, len(r))]))
	}
	if i := slices.IndexFunc(s.Bots, func(o Bot) bool { return o.ID == id }); i >= 0 {
		s.Bots[i] = b
	} else {
		s.Bots = append(s.Bots, b)
	}
}

// Parse splits a file into its TOML header, between +++ lines, and its body. A file without a header
// is all body.
func Parse(data []byte) (h header, body string, err error) {
	data = bytes.ReplaceAll(bytes.TrimPrefix(data, []byte("\ufeff")), []byte("\r\n"), []byte("\n"))
	if !bytes.HasPrefix(data, []byte("+++\n")) {
		return h, strings.TrimSpace(string(data)), nil
	}
	head, rest, ok := bytes.Cut(data[3:], []byte("\n+++")) // From the first line's \n, so an empty header works.
	if !ok {
		return h, "", errors.New("the header has no closing +++ line")
	}
	md, err := toml.Decode(string(head), &h)
	if err != nil {
		return h, "", err
	}
	if keys := md.Undecoded(); len(keys) > 0 {
		return h, "", fmt.Errorf("unknown setting %q", keys[0].String())
	}
	return h, strings.TrimSpace(string(rest)), nil
}

// Vars fill in {project}, {branch}, {base} and {task}.
type Vars struct{ Project, Branch, Base, Task string }

// Expand fills the variables into text.
func (v Vars) Expand(text string) string {
	none := func(s string) string { return either(s == "", "(none)", s) }
	return strings.NewReplacer("{project}", v.Project, "{branch}", none(v.Branch), "{base}", none(v.Base), "{task}", v.Task).Replace(text)
}

// Prompt joins the team rules, the role and the task: everything the bot is told.
func (s *Set) Prompt(b *Bot, v Vars) string {
	parts := []string{v.Expand(s.Team), v.Expand(b.Prompt), "# The task\n\n" + v.Task}
	return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return strings.TrimSpace(p) == "" }), "\n\n")
}

// known are the tools whose flags CommandArgs knows, by their [[harness]] name, so a tool run through
// a wrapper script still gets them.
var known = map[string]string{"Claude Code": "claude", "Codex": "codex", "OpenCode": "opencode", "Gemini CLI": "gemini", "Qwen Code": "qwen"}

// CommandArgs are the flags that start a tool (its name and command) as this bot, with the whole prompt
// as its first message, so a resume or fork keeps it. ok is false for a tool that can't be given a first
// message: the prompt is then the user's to paste.
func (b *Bot) CommandArgs(name, command, prompt string) (args []string, ok bool) {
	tool, found := known[name]
	if !found {
		tool = strings.TrimSuffix(filepath.Base(command), ".exe")
	}
	switch tool {
	case "claude":
		args = append(args, flagIf("--model", b.Model)...)
		args = append(args, flagIf("--permission-mode", map[string]string{"plan": "plan", "edit": "acceptEdits"}[b.Mode])...)
		return append(append(args, b.Args...), "--", prompt), true // -- so a prompt can start with -.
	case "codex": // shortcut: Codex's flags are from its docs, untested here (Q-B5).
		args = append(args, flagIf("--model", b.Model)...)
		args = append(args, flagIf("--sandbox", map[string]string{"plan": "read-only", "edit": "workspace-write"}[b.Mode])...)
		return append(append(args, b.Args...), "--", prompt), true
	case "opencode": // No model or mode flag on its TUI: the prompt's own rules apply.
		return append(slices.Clone(b.Args), "--prompt", prompt), true
	case "gemini", "qwen":
		args = append(args, flagIf("--model", b.Model)...)
		return append(append(args, b.Args...), "--prompt-interactive", prompt), true
	}
	return slices.Clone(b.Args), false
}

func flagIf(flag, value string) []string {
	if value == "" {
		return nil
	}
	return []string{flag, value}
}

// File is b written out whole, as one file with nothing to extend: for copying a bot to rewrite it.
func File(b *Bot) string {
	h := header{Name: b.Name, Badge: b.Badge, Summary: b.Summary, Tool: b.Tool, Model: b.Model, Mode: b.Mode,
		Worktree: &b.Worktree, Starters: b.Starters, Args: b.Args}
	var buf bytes.Buffer
	_ = toml.NewEncoder(&buf).Encode(h) //nolint:errcheck // Strings, a bool and lists: it can't fail.
	return "+++\n" + buf.String() + "+++\n" + b.Prompt + "\n"
}

func either(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}

// Section is a part of a role's prompt: the role itself first, with no title, then one per heading.
type Section struct{ Title, Text string }

// Sections splits a prompt at its headings, after the first line's. Each heading's text is its Title,
// without the #s, and the text under it is Text.
func Sections(prompt string) []Section {
	lines := strings.Split(strings.TrimSpace(prompt), "\n")
	out := []Section{{}}
	var text []string
	flush := func() { out[len(out)-1].Text = strings.TrimSpace(strings.Join(text, "\n")); text = nil }
	for i, line := range lines {
		if i > 0 && (strings.HasPrefix(line, "## ") || strings.HasPrefix(line, "# ")) {
			flush()
			out = append(out, Section{Title: strings.TrimSpace(strings.TrimLeft(line, "#"))})
			continue
		}
		if i == 0 && strings.HasPrefix(line, "# ") {
			continue // The role's own heading, such as "# Your role: QA engineer".
		}
		text = append(text, line)
	}
	flush()
	if out[0].Text == "" && len(out) > 1 {
		out = out[1:]
	}
	return out
}

// Steps are a prompt's numbered lines, each cut to its bold lead-in where it has one, such as
// "Learn the behavior." from "1. **Learn the behavior.** Read the code…".
func Steps(prompt string) []string {
	return listed(prompt, func(line string) (string, bool) {
		dot := strings.Index(line, ". ")
		if dot < 1 || dot > 3 || strings.TrimLeft(line[:dot], "0123456789") != "" {
			return "", false
		}
		return line[dot+2:], true
	})
}

// Rules are the bullet points under a prompt's Rules heading.
func Rules(prompt string) []string {
	for _, s := range Sections(prompt) {
		if strings.EqualFold(s.Title, "Rules") {
			return listed(s.Text, func(line string) (string, bool) { return strings.CutPrefix(line, "- ") })
		}
	}
	return nil
}

// listed takes each line item matches, keeping a bold lead-in alone when there is one.
func listed(text string, item func(string) (string, bool)) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		rest, ok := item(strings.TrimSpace(line))
		if !ok {
			continue
		}
		if lead, ok := strings.CutPrefix(rest, "**"); ok {
			if bold, _, found := strings.Cut(lead, "**"); found {
				rest = bold
			}
		}
		out = append(out, strings.TrimSpace(rest))
	}
	return out
}

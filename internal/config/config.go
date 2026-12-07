// Package config loads config.toml (Q-26).
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/Juan17la/lazycode/internal/session"
)

// Config holds the settings the editor uses so far.
type Config struct {
	Version int `toml:"version"`
	Editor  struct {
		AutoSave bool `toml:"auto_save"`
		TabSize  int  `toml:"tab_size"`
		WordWrap bool `toml:"word_wrap"`
	} `toml:"editor"`
	UI struct {
		Theme   string            `toml:"theme"`
		Icons   string            `toml:"icons"`
		Colors  map[string]string `toml:"colors"`
		Sidebar string            `toml:"sidebar"`
		// TextStyle is the one part of the font a terminal app controls.
		TextStyle string `toml:"text_style"`
	} `toml:"ui"`
	Terminal struct {
		Scrollback int `toml:"scrollback"`
	} `toml:"terminal"`
	Sessions struct {
		SleepAfterMinutes int    `toml:"sleep_after_minutes"`
		AskBefore         string `toml:"ask_before"` // "risky" or "all": which of an AI thread's commands ask first.
		// AgentMemoryMB caps each pipeline agent with what it runs: 0 is half of the machine's memory, -1 no cap.
		AgentMemoryMB int `toml:"agent_memory_mb"`
	} `toml:"sessions"`
	Updates struct {
		Check bool `toml:"check"` // Q-79.
	} `toml:"updates"`
	Harness []session.Harness `toml:"harness"`
}

// Limits. A scrollback of 0 means the emulator's large default, not none (doc 04), so
// it's refused. 10,000 lines cost 185 MB a tab, which is already over the budget's share.
const (
	maxTabSize    = 16
	maxScrollback = 10_000
)

// Default returns the settings used with no config file.
func Default() Config {
	var c Config
	c.Version = 1
	c.Editor.TabSize = 4
	c.UI.Theme = DefaultTheme
	c.UI.Icons = "basic"
	c.UI.Sidebar = "left"
	c.UI.TextStyle = "rich"
	c.Terminal.Scrollback = 1000
	c.Sessions.SleepAfterMinutes = 30 // Q-77.
	c.Sessions.AskBefore = "risky"
	c.Updates.Check = true
	return c
}

// Template is what a new config.toml starts with.
const Template = `# LazyCode settings. Save this file to apply them.
version = 1

[editor]
auto_save = false   # Save a second after typing stops.
tab_size = 4
word_wrap = false   # Long lines continue on the next row. Alt+Z or :wrap.

[ui]
theme = "catppuccin-mocha"  # Or use :theme. catppuccin-mocha, dark, light, gruvbox-dark,
                            # gruvbox-light, dracula, one-dark, nord, tokyo-night,
                            # solarized-dark, solarized-light, monokai
icons = "basic"     # basic works in any font. nerd needs a Nerd Font: nerdfonts.com
sidebar = "left"    # left or right
text_style = "rich" # rich uses bold and italics. plain doesn't, for fonts that draw them badly.

# Change any colour of the theme: bg, panel, bar, selection, fg, muted, comment, accent,
# red, green, yellow, blue, purple, cyan, orange.
# [ui.colors]
# accent = "#ff8800"

[terminal]
scrollback = 1000   # Lines kept per terminal tab. Each 1,000 lines cost about 36 MB.

[sessions]
sleep_after_minutes = 30   # An idle AI session stops to free its memory. 0 turns this off.
agent_memory_mb = 0        # Most a pipeline agent and what it runs can use, in MB. 0 is half of
                           # the memory, -1 no cap. Past it, what it runs is stopped, not LazyCode.
ask_before = "risky"       # risky: reading, editing in the folder, building and testing run without
                           # asking. all: every command an AI thread runs asks first.

[updates]
check = true   # Look on GitHub for a new version, at most once a day.

# Add an AI tool, or change a default one by using its name. The resume fields are
# optional. Without them, selecting a stopped session starts a new one. {id} is a session
# ID, and {id_hex} is the same without dashes. A tool that makes its own IDs (OpenCode) has
# resume_args = [..., "{tool_id}"]: LazyCode learns the ID after it starts.
#
# [[harness]]
# name = "Claude Code"
# command = "claude"
# start_args = ["--session-id", "{id}"]
# resume_args = ["--resume", "{id}"]
#
# Any other tool can be a pipeline's agent by saying how to run it without its screen.
# format is "text" (what it prints is the answer) or "gemini" (Gemini CLI's stream-json).
# {options} is where the model, resume and permission arguments go.
#
# [[harness]]
# name = "My agent"
# command = "my-agent"
# format = "text"
# headless_args = ["{options}", "--print", "{prompt}"]
# model_args = ["--model", "{model}"]
# models = ["fast-1", "smart-2"]
# perm_args = { ask = ["--safe"], critical = ["--auto-edit"], all = ["--yolo"] }
`

// DefaultTheme is used until the user chooses.
const DefaultTheme = "catppuccin-mocha"

// Themes lists the built-in themes, in the order :theme shows them.
var Themes = []string{"catppuccin-mocha", "dark", "light", "gruvbox-dark", "gruvbox-light", "dracula", "one-dark", "nord", "tokyo-night", "solarized-dark", "solarized-light", "monokai"}

// ColorKeys are what [ui.colors] can change.
var ColorKeys = []string{"bg", "panel", "bar", "selection", "fg", "muted", "comment", "accent", "red", "green", "yellow", "blue", "purple", "cyan", "orange"}

var (
	hexColor  = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	nextTable = regexp.MustCompile(`(?m)^\[`)
)

// SetTheme changes the theme in a config file and leaves the rest of it alone.
func SetTheme(path, name string) error { return SetValue(path, "ui", "theme", fmt.Sprintf("%q", name)) }

// SetValue changes one setting in a config file and leaves the rest of it alone, comments included.
// value is written as it is, so a string needs its quotes. The file is replaced in one step, so a
// crash can't leave half of it.
func SetValue(path, table, key, value string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		data, err = []byte(Template), nil
	}
	if err != nil {
		return err
	}
	text := string(data)
	line := key + " = " + value
	header := regexp.MustCompile(`(?m)^\[` + regexp.QuoteMeta(table) + `\][ \t]*\r?$`)
	setting := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(key) + `[ \t]*=[^\r\n#]*?([ \t]*(#[^\r\n]*)?)$`)
	loc := header.FindStringIndex(text)
	if loc == nil {
		text = strings.TrimRight(text, "\r\n") + "\n\n[" + table + "]\n" + line + "\n"
	} else {
		end := len(text) // The table ends where the next one starts.
		if next := nextTable.FindStringIndex(text[loc[1]:]); next != nil {
			end = loc[1] + next[0]
		}
		if at := setting.FindStringSubmatchIndex(text[loc[1]:end]); at != nil {
			text = text[:loc[1]+at[0]] + line + text[loc[1]+at[2]:]
		} else {
			text = text[:loc[1]] + "\n" + line + text[loc[1]:]
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".config-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name()) //nolint:errcheck // Already renamed, unless something failed.
	if _, err := temp.WriteString(text); err != nil {
		temp.Close() //nolint:errcheck // The write error is the one to report.
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}

// FirstConfig is the Template with the choices made in onboarding.
func FirstConfig(theme string, autoSave bool) string {
	return strings.NewReplacer(
		`theme = "`+DefaultTheme+`"`, fmt.Sprintf("theme = %q", theme),
		"auto_save = false", fmt.Sprintf("auto_save = %t", autoSave),
	).Replace(Template)
}

// Dir returns the folder holding LazyCode's config files.
func Dir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "lazycode"), nil
}

// Load reads a config file. A missing file means the defaults. A broken one returns an
// error naming the file and line, and the defaults, so the caller can keep what it has.
func Load(path string) (Config, error) {
	c := Default()
	name := filepath.Base(path) // Short, so that a one-line message reaches the problem.
	meta, err := toml.DecodeFile(path, &c)
	if errors.Is(err, fs.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		var parse toml.ParseError
		if errors.As(err, &parse) {
			return Default(), fmt.Errorf("%s, line %d: %s", name, parse.Position.Line, parse.Message)
		}
		return Default(), fmt.Errorf("%s: %w", name, err)
	}
	var problems []string
	for _, key := range meta.Undecoded() {
		problems = append(problems, "unknown setting "+key.String())
	}
	if c.Version != 1 {
		problems = append(problems, fmt.Sprintf("version %d isn't supported", c.Version))
	}
	if c.Editor.TabSize < 1 || c.Editor.TabSize > maxTabSize {
		problems = append(problems, fmt.Sprintf("tab_size must be from 1 to %d", maxTabSize))
	}
	if !slices.Contains(Themes, c.UI.Theme) {
		problems = append(problems, "theme must be one of "+strings.Join(Themes, ", "))
	}
	if c.UI.Icons != "basic" && c.UI.Icons != "nerd" {
		problems = append(problems, `icons must be "basic" or "nerd"`)
	}
	for _, key := range slices.Sorted(maps.Keys(c.UI.Colors)) {
		if !slices.Contains(ColorKeys, key) {
			problems = append(problems, "unknown colour "+key)
		} else if !hexColor.MatchString(c.UI.Colors[key]) {
			problems = append(problems, "colour "+key+` must look like "#ff8800"`)
		}
	}
	if c.UI.Sidebar != "left" && c.UI.Sidebar != "right" {
		problems = append(problems, `sidebar must be "left" or "right"`)
	}
	if c.UI.TextStyle != "rich" && c.UI.TextStyle != "plain" {
		problems = append(problems, `text_style must be "rich" or "plain"`)
	}
	if c.Terminal.Scrollback < 1 || c.Terminal.Scrollback > maxScrollback {
		problems = append(problems, fmt.Sprintf("scrollback must be from 1 to %d", maxScrollback))
	}
	if c.Sessions.SleepAfterMinutes < 0 {
		problems = append(problems, "sleep_after_minutes can't be negative")
	}
	if c.Sessions.AgentMemoryMB < -1 {
		problems = append(problems, "agent_memory_mb must be -1 (no cap), 0 (half of the memory) or a number of MB")
	}
	if c.Sessions.AskBefore != "risky" && c.Sessions.AskBefore != "all" {
		problems = append(problems, `ask_before must be "risky" or "all"`)
	}
	for i, h := range c.Harness {
		if h.Name == "" || h.Command == "" {
			problems = append(problems, fmt.Sprintf("harness %d needs a name and a command", i+1))
		}
		switch h.Format {
		case "", "claude", "codex", "opencode":
		case "gemini", "text":
			if !slices.ContainsFunc(h.HeadlessArgs, func(a string) bool { return strings.Contains(a, "{prompt}") }) {
				problems = append(problems, fmt.Sprintf("harness %q: headless_args needs {prompt}", h.Name))
			}
		default:
			problems = append(problems, fmt.Sprintf(`harness %q: format must be "claude", "codex", "opencode", "gemini" or "text"`, h.Name))
		}
		for level := range h.PermArgs {
			if level != "ask" && level != "critical" && level != "all" {
				problems = append(problems, fmt.Sprintf(`harness %q: perm_args takes "ask", "critical" and "all"`, h.Name))
			}
		}
	}
	if len(problems) > 0 {
		return Default(), fmt.Errorf("%s: %s", name, strings.Join(problems, "; "))
	}
	return c, nil
}

// EnsureFile creates a file with this content if it doesn't exist, and never replaces one.
func EnsureFile(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := f.WriteString(content); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

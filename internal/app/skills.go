package app

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// What each tool a pipeline's agents can be offers them: its models, its efforts, and the skills and
// plugins installed for it. Only names are read, from where each tool keeps them: what they do is the
// tool's business.

// claudeModels are Claude Code's models by their full IDs, newest first, with how they read. The
// aliases a running Claude Code reports (opus, sonnet…) come after them, with their versions.
var claudeModels = []struct{ id, label string }{
	{"claude-opus-5-5", "Opus 5.5"},
	{"claude-opus-5", "Opus 5"},
	{"claude-sonnet-5-5", "Sonnet 5.5"},
	{"claude-sonnet-5", "Sonnet 5"},
	{"claude-haiku-5-5", "Haiku 5.5"},
	{"claude-fable-5-2", "Fable 5.2"},
}

// pipeProviders are the tools an agent can be: the ones installed on this machine that can run
// without their screen. Nothing that isn't installed is offered.
func (a *app) pipeProviders() []string {
	var out []string
	for _, h := range a.tools() {
		if h.Headless() {
			out = append(out, h.Name)
		}
	}
	return out
}

// openCodeEfforts are the variants OpenCode's reasoning models commonly have. OpenCode can't list a
// model's own, so one it doesn't have is refused by OpenCode when the agent runs, and says so.
var openCodeEfforts = []string{"", "minimal", "low", "medium", "high", "max"}

// providerEfforts are the efforts a tool takes. Empty is its default. OpenCode's come with the model,
// and a tool from the config has the ones it lists.
func (a *app) providerEfforts(provider string) []string {
	switch provider {
	case "Claude Code":
		return efforts
	case "OpenCode":
		return openCodeEfforts
	}
	h, _ := a.harness(provider)
	if len(h.EffortArgs) == 0 && provider != "Codex" {
		return []string{""}
	}
	return append([]string{""}, h.Efforts...)
}

// providerModels are the models to offer for a tool, with "" for its default first. OpenCode's are
// asked of it once, in the background: until they come, only the default and the one chosen show.
// A tool's harness can list its own, which replace what LazyCode knows.
func (a *app) providerModels(provider string) []string {
	p := a.pipe
	out := []string{""}
	h, _ := a.harness(provider)
	if len(h.Models) > 0 {
		return append(out, h.Models...)
	}
	switch provider {
	case "Claude Code":
		for _, m := range claudeModels {
			out = append(out, m.id)
		}
		for _, m := range a.knownModels() {
			if m != "default" && !slices.Contains(out, m) {
				out = append(out, m)
			}
		}
	case "OpenCode":
		models, asked := p.models[provider]
		if !asked {
			p.models[provider] = nil
			a.askOpenCodeModels()
		}
		out = append(out, models...)
	case "Codex":
		out = append(out, codexModels()...)
	}
	return out
}

// modelLabel is how a model reads: Claude's with its version ("Opus 5.5"), others as they're named.
func (a *app) modelLabel(provider, id string) string {
	if id == "" {
		return "default"
	}
	if provider == "Claude Code" {
		for _, m := range claudeModels {
			if m.id == id {
				return m.label
			}
		}
		for _, e := range a.sessions.entries {
			if c := e.chat; c != nil {
				if i := slices.Index(c.models, id); i >= 0 && i < len(c.labels) {
					return c.labels[i]
				}
			}
		}
	}
	return id
}

// askOpenCodeModels runs `opencode models` off the UI goroutine, and keeps what it lists.
func (a *app) askOpenCodeModels() {
	h, ok := a.harness("OpenCode")
	if !ok {
		return
	}
	p := a.pipe
	go func() {
		cmd := exec.Command(h.Command, "models")
		cmd.Dir = p.dir
		done := make(chan []byte, 1)
		go func() {
			out, _ := cmd.Output() //nolint:errcheck // None listed is all an error means here.
			done <- out
		}()
		var out []byte
		select {
		case out = <-done:
		case <-time.After(30 * time.Second):
			if cmd.Process != nil {
				cmd.Process.Kill() //nolint:errcheck // Gave up on it.
			}
		}
		var models []string
		for _, line := range strings.Split(string(out), "\n") {
			if line = strings.TrimSpace(line); strings.Contains(line, "/") && !strings.ContainsAny(line, " \t") {
				models = append(models, line)
			}
		}
		a.post(func() { p.models["OpenCode"] = models })
	}()
}

var tomlModel = regexp.MustCompile(`(?m)^\s*model\s*=\s*"([^"]+)"`)

// codexModels are the models named in Codex's config.toml, its own and its profiles'.
func codexModels() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(home, ".codex", "config.toml"))
	if err != nil {
		return nil
	}
	var out []string
	for _, m := range tomlModel.FindAllStringSubmatch(string(data), -1) {
		if !slices.Contains(out, m[1]) {
			out = append(out, m[1])
		}
	}
	return out
}

// configDir is where tools that follow XDG keep their settings, such as OpenCode.
func configDir() string {
	if dir, err := os.UserConfigDir(); err == nil {
		return dir
	}
	home, _ := os.UserHomeDir() //nolint:errcheck // No home, no settings.
	return filepath.Join(home, ".config")
}

// providerSkills lists the skills installed for a tool, the user's and dir's, by name: folders with a
// SKILL.md.
func providerSkills(provider, dir string) []string {
	home, _ := os.UserHomeDir() //nolint:errcheck // No home, no user skills.
	var roots []string
	switch provider {
	case "Claude Code":
		roots = []string{filepath.Join(home, ".claude", "skills"), filepath.Join(dir, ".claude", "skills")}
	case "OpenCode":
		oc := filepath.Join(configDir(), "opencode")
		roots = []string{filepath.Join(oc, "skills"), filepath.Join(oc, "skill"), filepath.Join(dir, ".opencode", "skills"), filepath.Join(dir, ".opencode", "skill")}
	case "Codex":
		roots = []string{filepath.Join(home, ".codex", "skills"), filepath.Join(dir, ".codex", "skills")}
	case "Gemini CLI":
		roots = []string{filepath.Join(home, ".gemini", "skills"), filepath.Join(dir, ".gemini", "skills")}
	}
	var out []string
	for _, root := range roots {
		entries, _ := os.ReadDir(root) //nolint:errcheck // No folder means none.
		for _, entry := range entries {
			skill := filepath.Join(root, entry.Name(), "SKILL.md")
			if _, err := os.Stat(skill); err != nil {
				continue
			}
			name := skillName(skill)
			if name == "" {
				name = entry.Name()
			}
			if !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	slices.Sort(out)
	return out
}

// skillName is the name in a SKILL.md's front matter.
func skillName(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	text := string(data)
	if !strings.HasPrefix(text, "---") {
		return ""
	}
	for _, line := range strings.Split(text, "\n")[1:] {
		if strings.TrimSpace(line) == "---" {
			break
		}
		if v, ok := strings.CutPrefix(line, "name:"); ok {
			return strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return ""
}

// providerPlugins lists the plugins installed for a tool, by name. Codex has none.
func providerPlugins(provider, dir string) []string {
	var out []string
	add := func(name string) {
		if name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	switch provider {
	case "Claude Code":
		home, _ := os.UserHomeDir() //nolint:errcheck // No home, no plugins.
		data, err := os.ReadFile(filepath.Join(home, ".claude", "plugins", "installed_plugins.json"))
		var file struct {
			Plugins map[string]json.RawMessage `json:"plugins"`
		}
		if err == nil && json.Unmarshal(data, &file) == nil {
			for id := range file.Plugins {
				name, _, _ := strings.Cut(id, "@")
				add(name)
			}
		}
	case "Gemini CLI", "Qwen Code": // Its extensions, the user's and the project's, by folder.
		home, _ := os.UserHomeDir() //nolint:errcheck // No home, no extensions.
		folder := either(provider == "Gemini CLI", ".gemini", ".qwen")
		for _, root := range []string{filepath.Join(home, folder, "extensions"), filepath.Join(dir, folder, "extensions")} {
			entries, _ := os.ReadDir(root) //nolint:errcheck // No folder means none.
			for _, entry := range entries {
				if entry.IsDir() {
					add(entry.Name())
				}
			}
		}
	case "OpenCode": // Files in its plugin folders, and the packages its config names.
		oc := filepath.Join(configDir(), "opencode")
		for _, root := range []string{filepath.Join(oc, "plugins"), filepath.Join(oc, "plugin"), filepath.Join(dir, ".opencode", "plugins"), filepath.Join(dir, ".opencode", "plugin")} {
			entries, _ := os.ReadDir(root) //nolint:errcheck // No folder means none.
			for _, entry := range entries {
				add(strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name())))
			}
		}
		for _, file := range []string{filepath.Join(oc, "opencode.json"), filepath.Join(dir, "opencode.json")} {
			data, err := os.ReadFile(file)
			var cfg struct {
				Plugin []string `json:"plugin"`
			}
			if err == nil && json.Unmarshal(data, &cfg) == nil {
				for _, name := range cfg.Plugin {
					if at := strings.LastIndex(name, "@"); at > 0 {
						name = name[:at]
					}
					add(name)
				}
			}
		}
	}
	slices.Sort(out)
	return out
}

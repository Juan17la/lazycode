package lsp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// Unit tests over every built-in language: which server each file gets, how it's installed, where
// it starts and what it's told. Nothing here needs a real server.

// extensions is every extension with a built-in server, with the server and the language ID it gets.
var extensions = map[string][2]string{
	".go": {"gopls", "go"}, ".py": {"pyright", "python"},
	".ts": {"typescript-language-server", "typescript"}, ".tsx": {"typescript-language-server", "typescriptreact"},
	".js": {"typescript-language-server", "javascript"}, ".mjs": {"typescript-language-server", "javascript"},
	".cjs": {"typescript-language-server", "javascript"}, ".jsx": {"typescript-language-server", "javascriptreact"},
	".rs": {"rust-analyzer", "rust"},
	".c":  {"clangd", "c"}, ".h": {"clangd", "c"}, ".cc": {"clangd", "cpp"}, ".cpp": {"clangd", "cpp"}, ".cxx": {"clangd", "cpp"},
	".hh": {"clangd", "cpp"}, ".hpp": {"clangd", "cpp"}, ".hxx": {"clangd", "cpp"},
	".java": {"jdtls", "java"}, ".cs": {"csharp-ls", "csharp"}, ".php": {"intelephense", "php"},
	".rb": {"ruby-lsp", "ruby"}, ".rake": {"ruby-lsp", "ruby"}, ".gemspec": {"ruby-lsp", "ruby"},
	".lua":  {"lua-language-server", "lua"},
	".json": {"vscode-json-language-server", "json"}, ".jsonc": {"vscode-json-language-server", "jsonc"},
	".html": {"vscode-html-language-server", "html"}, ".htm": {"vscode-html-language-server", "html"},
	".css": {"vscode-css-language-server", "css"}, ".scss": {"vscode-css-language-server", "scss"}, ".less": {"vscode-css-language-server", "less"},
	".sh": {"bash-language-server", "shellscript"}, ".bash": {"bash-language-server", "shellscript"},
	".yaml": {"yaml-language-server", "yaml"}, ".yml": {"yaml-language-server", "yaml"},
	".toml": {"taplo", "toml"},
}

// installTools are the programs an install may start with. Anything else needs adding here, on purpose.
var installTools = []string{"go", "npm", "pipx", "pip", "brew", "rustup", "cargo", "dotnet", "gem"}

func TestEveryExtensionGetsItsServer(t *testing.T) {
	for ext, want := range extensions {
		for _, path := range []string{"a" + ext, filepath.Join("dir", "A"+strings.ToUpper(ext))} {
			srv, id, ok := ForPath(path)
			if !ok || srv.Name != want[0] || id != want[1] {
				t.Errorf("%s: %s %q %v, want %s %q", path, srv.Name, id, ok, want[0], want[1])
			}
		}
	}
	for _, path := range []string{"a.txt", "Makefile", "a", "a.go.bak"} {
		if _, _, ok := ForPath(path); ok {
			t.Errorf("%s has a server", path)
		}
	}
}

func TestEveryLanguageIsOfferedAndReachable(t *testing.T) {
	offered := map[string]bool{}
	for _, l := range Languages {
		offered[l.Server.Name] = true
	}
	reached := map[string]bool{}
	for _, want := range extensions {
		reached[want[0]] = true
		if !offered[want[0]] && want[0] != htmlServer.Name && want[0] != cssServer.Name { // One install brings JSON, HTML and CSS.
			t.Errorf("%s isn't offered for install", want[0])
		}
	}
	for name := range offered {
		if !reached[name] {
			t.Errorf("%s is offered, but no file uses it", name)
		}
	}
}

func TestEveryServerIsWellFormed(t *testing.T) {
	for _, l := range Languages {
		s := l.Server
		t.Run(l.Name, func(t *testing.T) {
			if s.Name == "" || s.Command == "" || len(s.Installs) == 0 {
				t.Fatalf("incomplete: %+v", s)
			}
			// Run directly, never through a shell, so nothing in them may need one.
			for _, part := range append([]string{s.Command}, s.Args...) {
				if part == "" || strings.ContainsAny(part, " \t|&;<>$`'\"\\/*?") {
					t.Errorf("%q isn't a plain word", part)
				}
			}
			for _, c := range s.Installs {
				tool := strings.Fields(c)[0]
				if !slices.Contains(installTools, tool) {
					t.Errorf("%q starts with an unknown tool", c)
				}
				if strings.Contains(c, "sudo") || strings.ContainsAny(c, "|;&`") {
					t.Errorf("%q could do more than install", c)
				}
				if tool == "npm" && runtime.GOOS != "windows" && !strings.Contains(c, `--prefix "$HOME/.local"`) {
					t.Errorf("%q would need root", c)
				}
			}
			if s.Name == tsserver.Name && !strings.Contains(s.Installs[0], "typescript@6") {
				t.Errorf("%q brings TypeScript 7, which has no tsserver", s.Installs[0])
			}
			if _, err := json.Marshal(s.Settings); err != nil {
				t.Errorf("settings: %v", err)
			}
			if _, err := json.Marshal(s.InitOptions); err != nil {
				t.Errorf("init options: %v", err)
			}
		})
	}
}

// fakeTools makes a folder of programs that do nothing, named as given, and puts only it on the PATH.
func fakeTools(t *testing.T, names ...string) {
	t.Helper()
	bin := t.TempDir()
	for _, name := range names {
		if runtime.GOOS == "windows" {
			name += ".exe" // LookPath goes by the extension there.
		}
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
}

func TestEveryInstallIsPickedByTheToolsHere(t *testing.T) {
	for _, l := range Languages {
		s := l.Server
		t.Run(l.Name, func(t *testing.T) {
			var tools []string
			for _, c := range s.Installs {
				if tool := strings.Fields(c)[0]; !slices.Contains(tools, tool) {
					tools = append(tools, tool)
				}
			}
			fakeTools(t)
			if c, needs := s.InstallCommand(); c != "" || needs != strings.Join(tools, " or ") {
				t.Errorf("with nothing: %q, needs %q", c, needs)
			}
			// With one tool, its first install. With all, the first of all.
			for _, tool := range tools {
				fakeTools(t, tool)
				want := ""
				for _, c := range s.Installs {
					if strings.Fields(c)[0] == tool {
						want = c
						break
					}
				}
				if c, needs := s.InstallCommand(); c != want || needs != "" {
					t.Errorf("with %s: %q, needs %q; want %q", tool, c, needs, want)
				}
			}
			fakeTools(t, tools...)
			if c, _ := s.InstallCommand(); c != s.Installs[0] {
				t.Errorf("with every tool: %q", c)
			}
		})
	}
}

func TestEveryServerIsFoundOnceInstalled(t *testing.T) {
	for _, l := range Languages {
		fakeTools(t)
		if l.Server.Installed() {
			t.Errorf("%s found on an empty PATH", l.Name)
		}
		fakeTools(t, l.Server.Command)
		if !l.Server.Installed() {
			t.Errorf("%s not found on the PATH", l.Name)
		}
	}
}

func TestEveryServerStartsAtItsProjectRoot(t *testing.T) {
	for _, l := range Languages {
		for _, marker := range l.Server.Markers {
			boundary := t.TempDir()
			project := filepath.Join(boundary, "project")
			file := filepath.Join(project, "src", "deep", "file")
			os.MkdirAll(filepath.Dir(file), 0o755) //nolint:errcheck // Checked by the write.
			if err := os.WriteFile(filepath.Join(project, marker), nil, 0o644); err != nil {
				t.Fatal(err)
			}
			if got := Root(l.Server, file, boundary); got != project {
				t.Errorf("%s with %s: %s", l.Name, marker, got)
			}
		}
		// Without a marker, the folder that was opened.
		boundary := t.TempDir()
		if got := Root(l.Server, filepath.Join(boundary, "a", "file"), boundary); got != boundary {
			t.Errorf("%s with no marker: %s", l.Name, got)
		}
	}
}

// Each server, played by the fake, is told what it should be: its init options, its settings, the
// file with its language ID, and then asked for suggestions.
func TestEveryServerIsConfiguredOnStart(t *testing.T) {
	fast(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for ext, want := range extensions {
		srv, id, _ := ForPath("a" + ext)
		t.Run(ext, func(t *testing.T) {
			log := filepath.Join(t.TempDir(), "log")
			t.Setenv("GORACE", "atexit_sleep_ms=0")
			t.Setenv("LSP_FAKE", "plain")
			t.Setenv("LSP_FAKE_LOG", log)
			t.Setenv("LSP_FAKE_RESULT", `{"isIncomplete":false,"items":[{"label":"fromServer"}]}`)
			played := srv
			played.Command, played.Args = exe, []string{"-test.run=^$"}
			root := t.TempDir()
			c, err := Start(played, root, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Shutdown()
			file := filepath.Join(root, "a"+ext)
			if err := c.Sync(file, id, []byte("x")); err != nil {
				t.Fatal(err)
			}
			items, _, err := c.Completion(file, Position{}, Invoked, "")
			if err != nil || len(items) != 1 || items[0].Label != "fromServer" {
				t.Fatalf("completion: %+v %v", items, err)
			}
			got := logOf(t, log)
			if !strings.Contains(got, `"languageId":"`+want[1]+`"`) {
				t.Errorf("no languageId %s:\n%s", want[1], got)
			}
			if srv.InitOptions != nil {
				opts, _ := json.Marshal(srv.InitOptions)
				if !strings.Contains(got, `"initializationOptions":`+string(opts)) {
					t.Errorf("init options not sent:\n%s", got)
				}
			}
			if settings := settingsFor(srv, root); settings != nil {
				sent, _ := json.Marshal(map[string]any{"settings": settings})
				if !strings.Contains(got, "workspace/didChangeConfiguration v0 \"\" "+string(sent)) {
					t.Errorf("settings not sent:\n%s", got)
				}
			}
			if !strings.Contains(got, `"uri":"`+FileURI(root)+`"`) {
				t.Errorf("root not sent:\n%s", got)
			}
		})
	}
}

func TestRustupsStandInIsntAnInstall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake rustup is a shell script")
	}
	bin := t.TempDir()
	write := func(name, script string) {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("rust-analyzer", "exit 1\n")
	write("rustup", "exit 1\n") // "rustup which rust-analyzer" fails without the component.
	t.Setenv("PATH", bin)
	if rustAnalyzer.Installed() {
		t.Error("the stand-in counted as installed")
	}
	write("rustup", "echo /x/rust-analyzer\n")
	if !rustAnalyzer.Installed() {
		t.Error("the component isn't seen")
	}
}

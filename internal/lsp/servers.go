package lsp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

// Server says how to run a language server. LazyCode doesn't bundle any, and never runs through a
// shell: the command and its arguments are fixed here.
type Server struct {
	Name     string
	Command  string
	Args     []string
	Installs []string // Ways to get it, best first. Only the user's pick runs one, after they confirm (Q-68).
	Markers  []string // Files that mark the root of a project for this server.
	// Settings answer the server's workspace/configuration questions, by section ("gopls",
	// "python.analysis"). InitOptions go with initialize.
	Settings    map[string]any
	InitOptions map[string]any
}

var (
	// The language's own tool comes first, as it works the same on Windows, Linux and macOS. Homebrew
	// is for macOS and Linux machines without it.
	gopls = Server{Name: "gopls", Command: "gopls",
		Installs: []string{"go install golang.org/x/tools/gopls@latest", "brew install gopls"}, Markers: []string{"go.work", "go.mod"},
		// Imports for packages not imported yet, and a call's parameters as placeholders Tab goes through.
		Settings: map[string]any{"gopls": map[string]any{"completeUnimported": true, "usePlaceholders": true}}}
	pyright = Server{Name: "pyright", Command: "pyright-langserver", Args: []string{"--stdio"},
		Installs: []string{npmGlobal("pyright"), "pipx install pyright", "pip install --user pyright", "brew install pyright"},
		Markers:  []string{"pyrightconfig.json", "pyproject.toml", "setup.py", "setup.cfg", "requirements.txt"},
		Settings: map[string]any{"python": map[string]any{"analysis": map[string]any{"autoImportCompletions": true, "autoSearchPaths": true}}}}
	tsserver = Server{Name: "typescript-language-server", Command: "typescript-language-server", Args: []string{"--stdio"},
		// shortcut: TypeScript 7 dropped the tsserver this server drives, so 6 is pinned; move on
		// when typescript-language-server supports 7, or to TypeScript's own server.
		Installs: []string{npmGlobal("typescript-language-server typescript@6"), "brew install typescript-language-server"},
		Markers:  []string{"tsconfig.json", "jsconfig.json", "package.json"},
		// Suggestions from modules not imported yet, which add the import, as VS Code makes them.
		InitOptions: map[string]any{"preferences": map[string]any{
			"includeCompletionsForModuleExports": true, "includeCompletionsForImportStatements": true,
			"includeCompletionsWithSnippetText": true, "importModuleSpecifierPreference": "shortest"}}}
	rustAnalyzer = Server{Name: "rust-analyzer", Command: "rust-analyzer",
		Installs: []string{"rustup component add rust-analyzer", "brew install rust-analyzer"}, Markers: []string{"Cargo.toml"}}
	clangd = Server{Name: "clangd", Command: "clangd", Args: []string{"--header-insertion=iwyu"},
		Installs: []string{"pipx install clangd", "pip install --user clangd", "brew install llvm"},
		Markers:  []string{"compile_commands.json", "compile_flags.txt", ".clangd", "CMakeLists.txt", "Makefile"}}
	// One package has the JSON, HTML and CSS servers that VS Code uses.
	webInstalls = []string{npmGlobal("vscode-langservers-extracted"), "brew install vscode-langservers-extracted"}
	formats     = map[string]any{"provideFormatter": true}
	jsonServer  = Server{Name: "vscode-json-language-server", Command: "vscode-json-language-server", Args: []string{"--stdio"},
		Installs: webInstalls, Markers: []string{"package.json"}, InitOptions: formats}
	htmlServer = Server{Name: "vscode-html-language-server", Command: "vscode-html-language-server", Args: []string{"--stdio"},
		Installs: webInstalls, Markers: []string{"package.json"}, InitOptions: formats}
	cssServer = Server{Name: "vscode-css-language-server", Command: "vscode-css-language-server", Args: []string{"--stdio"},
		Installs: webInstalls, Markers: []string{"package.json"}, InitOptions: formats}
	bashServer = Server{Name: "bash-language-server", Command: "bash-language-server", Args: []string{"start"},
		Installs: []string{npmGlobal("bash-language-server"), "brew install bash-language-server"}}
	yamlServer = Server{Name: "yaml-language-server", Command: "yaml-language-server", Args: []string{"--stdio"},
		Installs: []string{npmGlobal("yaml-language-server"), "brew install yaml-language-server"}}
	jdtls = Server{Name: "jdtls", Command: "jdtls", Installs: []string{"brew install jdtls"},
		Markers: []string{"pom.xml", "build.gradle", "build.gradle.kts", "settings.gradle", "settings.gradle.kts"}}
	csharpLS = Server{Name: "csharp-ls", Command: "csharp-ls",
		Installs: []string{"dotnet tool install --global csharp-ls"}, Markers: []string{"global.json", "Directory.Build.props"}}
	intelephense = Server{Name: "intelephense", Command: "intelephense", Args: []string{"--stdio"},
		Installs: []string{npmGlobal("intelephense")}, Markers: []string{"composer.json"}}
	rubyLSP = Server{Name: "ruby-lsp", Command: "ruby-lsp",
		Installs: []string{"gem install ruby-lsp", "brew install ruby-lsp"}, Markers: []string{"Gemfile", ".ruby-version"}}
	luaLS = Server{Name: "lua-language-server", Command: "lua-language-server",
		Installs: []string{"brew install lua-language-server"}, Markers: []string{".luarc.json", ".luarc.jsonc"}}
	taplo = Server{Name: "taplo", Command: "taplo", Args: []string{"lsp", "stdio"},
		Installs: []string{"cargo install taplo-cli --locked --features lsp", "brew install taplo"}, Markers: []string{".taplo.toml", "taplo.toml"}}
)

// npmGlobal installs npm packages for this user. Outside Windows npm's global folder is often the
// system's, such as /usr/local on Linux, which only root can write, so they go to ~/.local, whose bin
// is on PATH. On Windows it's already the user's own.
func npmGlobal(packages string) string {
	if runtime.GOOS == "windows" {
		return "npm install -g " + packages
	}
	return `npm install -g --prefix "$HOME/.local" ` + packages
}

// InstallCommand is the first way to install the server that this machine has the tool for. With
// none, needs names the tools that would do.
func (s Server) InstallCommand() (command, needs string) {
	var tools []string
	for _, c := range s.Installs {
		tool := strings.Fields(c)[0]
		if _, err := exec.LookPath(tool); err == nil {
			return c, ""
		}
		if !slices.Contains(tools, tool) {
			tools = append(tools, tool)
		}
	}
	return "", strings.Join(tools, " or ")
}

// Installed reports whether the server's command is on PATH. rustup puts a rust-analyzer there
// that only says it isn't installed until its component is added, so rustup is asked about that one.
func (s Server) Installed() bool {
	path, err := exec.LookPath(s.Command)
	if err != nil {
		return false
	}
	rustup, err := exec.LookPath("rustup")
	if s.Name != rustAnalyzer.Name || err != nil || filepath.Dir(rustup) != filepath.Dir(path) {
		return true
	}
	// Asked while a screen is drawn, so it mustn't stall: rustup would otherwise install a missing toolchain first.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, rustup, "which", s.Command)
	cmd.Env = append(os.Environ(), "RUSTUP_AUTO_INSTALL=0")
	return cmd.Run() == nil
}

// Language is a language with a server configured by default (FR-4.1).
type Language struct {
	Name   string
	Server Server
}

// Languages is what onboarding offers to install.
var Languages = []Language{{"Go", gopls}, {"Python", pyright}, {"TypeScript, JS", tsserver}, {"Rust", rustAnalyzer},
	{"C, C++", clangd}, {"Java", jdtls}, {"C#", csharpLS}, {"PHP", intelephense}, {"Ruby", rubyLSP}, {"Lua", luaLS},
	{"HTML, CSS, JSON", jsonServer}, {"Shell", bashServer}, {"YAML", yamlServer}, {"TOML", taplo}}

type added struct {
	srv Server
	id  string
}

// packs holds servers from language packs, by extension. Only the UI goroutine uses it.
var packs = map[string]added{}

// SetPacks replaces the language pack servers. Built-in languages can't be replaced.
func SetPacks(languages []Pack) {
	packs = map[string]added{}
	for _, l := range languages {
		for _, ext := range l.Extensions {
			packs["."+strings.ToLower(strings.TrimPrefix(ext, "."))] = added{l.Server, strings.ToLower(l.Server.Name)}
		}
	}
}

// settingsFor are the server's settings for a project at root. Pyright is told the project's own
// Python, from a virtual environment, so that the packages installed there are found.
func settingsFor(srv Server, root string) map[string]any {
	if srv.Name != pyright.Name {
		return srv.Settings
	}
	python := pythonIn(root)
	if python == "" {
		return srv.Settings
	}
	return map[string]any{"python": map[string]any{"pythonPath": python,
		"analysis": map[string]any{"autoImportCompletions": true, "autoSearchPaths": true}}}
}

// pythonIn finds the Python of the project's virtual environment: .venv, venv or env in the
// project, else the one activated where LazyCode started.
func pythonIn(root string) string {
	exe := filepath.Join("bin", "python")
	if runtime.GOOS == "windows" {
		exe = filepath.Join("Scripts", "python.exe")
	}
	dirs := []string{filepath.Join(root, ".venv"), filepath.Join(root, "venv"), filepath.Join(root, "env")}
	if v := os.Getenv("VIRTUAL_ENV"); v != "" {
		dirs = append(dirs, v)
	}
	for _, d := range dirs {
		if _, err := os.Stat(filepath.Join(d, exe)); err == nil {
			return filepath.Join(d, exe)
		}
	}
	return ""
}

// Pack is a language added by a language pack.
type Pack struct {
	Extensions []string
	Server     Server // Its Name is also the language ID.
}

// ForPath returns the server for a file and the language ID it expects, by extension.
func ForPath(path string) (srv Server, languageID string, ok bool) {
	ext := strings.ToLower(filepath.Ext(path))
	if srv, id, ok := builtIn(ext); ok {
		return srv, id, true
	}
	if p, ok := packs[ext]; ok {
		return p.srv, p.id, true
	}
	return Server{}, "", false
}

func builtIn(ext string) (srv Server, languageID string, ok bool) {
	switch ext {
	case ".go":
		return gopls, "go", true
	case ".py":
		return pyright, "python", true
	case ".ts":
		return tsserver, "typescript", true
	case ".tsx":
		return tsserver, "typescriptreact", true
	case ".js", ".mjs", ".cjs":
		return tsserver, "javascript", true
	case ".jsx":
		return tsserver, "javascriptreact", true
	case ".rs":
		return rustAnalyzer, "rust", true
	case ".c", ".h":
		return clangd, "c", true
	case ".cc", ".cpp", ".cxx", ".hh", ".hpp", ".hxx":
		return clangd, "cpp", true
	case ".json":
		return jsonServer, "json", true
	case ".jsonc":
		return jsonServer, "jsonc", true
	case ".html", ".htm":
		return htmlServer, "html", true
	case ".css", ".scss", ".less":
		return cssServer, ext[1:], true
	case ".sh", ".bash":
		return bashServer, "shellscript", true
	case ".yaml", ".yml":
		return yamlServer, "yaml", true
	case ".java":
		return jdtls, "java", true
	case ".cs":
		return csharpLS, "csharp", true
	case ".php":
		return intelephense, "php", true
	case ".rb", ".rake", ".gemspec":
		return rubyLSP, "ruby", true
	case ".lua":
		return luaLS, "lua", true
	case ".toml":
		return taplo, "toml", true
	}
	return Server{}, "", false
}

// Root returns the folder to start the server in: the nearest one above file, no higher than
// boundary, holding one of the server's marker files. Without one, it's boundary, or the file's own
// folder if the file lies outside it. One server runs for each server and root.
func Root(srv Server, file, boundary string) string {
	dir := filepath.Dir(file)
	rel, err := filepath.Rel(boundary, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return boundary
	}
	for {
		for _, marker := range srv.Markers {
			if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
				return dir
			}
		}
		if dir == boundary || filepath.Dir(dir) == dir {
			return boundary
		}
		dir = filepath.Dir(dir)
	}
}

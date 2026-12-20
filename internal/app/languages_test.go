package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Juan17la/lazycode/internal/lsp"
	"github.com/Juan17la/lazycode/internal/store"
	"github.com/Juan17la/lazycode/internal/syntax"
	"github.com/gdamore/tcell/v2"
	"net/http"
)

// One file of each language ID a built-in server is given.
var languageFiles = map[string]string{
	"a.go": "go", "a.py": "python", "a.ts": "typescript", "a.tsx": "typescriptreact", "a.js": "javascript",
	"a.jsx": "javascriptreact", "a.rs": "rust", "a.c": "c", "a.cpp": "cpp", "A.java": "java", "a.cs": "csharp",
	"a.php": "php", "a.rb": "ruby", "a.lua": "lua", "a.json": "json", "a.jsonc": "jsonc", "a.html": "html",
	"a.css": "css", "a.scss": "scss", "a.less": "less", "a.sh": "shellscript", "a.yaml": "yaml", "a.toml": "toml",
}

func TestEveryLanguageIsColouredAndHasItsServer(t *testing.T) {
	for name, id := range languageFiles {
		if syntax.ForPath(name) == nil {
			t.Errorf("%s isn't coloured", name)
		}
		if _, got, ok := lsp.ForPath(name); !ok || got != id {
			t.Errorf("%s: language %q", name, got)
		}
	}
}

// Typing in a file of each language starts its server, with its language ID, and its suggestions show.
func TestEveryLanguageSuggestsFromItsServer(t *testing.T) {
	var commands []string
	for _, l := range lsp.Languages {
		commands = append(commands, l.Server.Command)
	}
	commands = append(commands, "vscode-html-language-server", "vscode-css-language-server")
	log := withFakeServers(t, fakeLSPConfig{Completion: []byte(`[{"label":"fromServerOK"}]`)}, commands...)
	files := map[string]string{}
	for name := range languageFiles {
		files[name] = "\n"
	}
	u := start(t, files)
	for name, id := range languageFiles {
		t.Run(name, func(t *testing.T) {
			u.open(name)
			u.press("fr")
			waitLog(t, log, `"languageId":"`+id+`"`)
			u.wait("fromServerOK")
			u.key(tcell.KeyEsc)
			u.waitGone("fromServerOK")
		})
	}
}

// fakeInstallTools puts every tool an install can start with on an otherwise empty PATH. Each
// writes its name and arguments to the log it returns, and installs nothing.
func fakeInstallTools(t *testing.T) (log string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake tools are shell scripts")
	}
	bin := t.TempDir()
	log = filepath.Join(bin, "installs.log")
	for _, tool := range []string{"go", "npm", "pipx", "pip", "brew", "rustup", "cargo", "dotnet", "gem"} {
		script := "#!/bin/sh\necho \"" + tool + " $*\" >> " + log + "\n"
		if err := os.WriteFile(filepath.Join(bin, tool), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sh, filepath.Join(bin, "sh")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	return log
}

// Every language shows its install command in the store, and "All languages" runs each one, once
// confirmed. The commands as the shell runs them, with $HOME expanded.
func TestEveryLanguageInstallsFromTheStore(t *testing.T) {
	log := fakeInstallTools(t)
	u := startTweaked(t, nil, func(a *app) {
		a.storeApp.client = &store.Client{Index: "http://127.0.0.1:1/index.toml", HTTP: http.DefaultClient}
	})
	u.run("store")
	for _, l := range lsp.Languages {
		c := l.Server.Installs[0]
		u.wait(l.Name + " support  " + c[:min(len(c), 14)]) // The list cuts long ones; the question shows them whole.
	}
	u.press("all languages")
	u.key(tcell.KeyEnter)
	u.wait("Install language support for Go, Python")
	if _, err := os.Stat(log); err == nil {
		t.Fatal("ran before confirming")
	}
	u.press("r")
	home, _ := os.UserHomeDir()
	for start := time.Now(); ; time.Sleep(20 * time.Millisecond) {
		got, missing := readLog(log), ""
		for _, l := range lsp.Languages {
			want := strings.ReplaceAll(strings.ReplaceAll(l.Server.Installs[0], `"$HOME/.local"`, filepath.Join(home, ".local")), `"`, "")
			if !strings.Contains(got, want) {
				missing = want
			}
		}
		if missing == "" {
			break
		}
		if time.Since(start) > 15*time.Second {
			t.Fatalf("didn't run %q:\n%s", missing, got)
		}
	}
}

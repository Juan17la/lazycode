package lsp

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestRealServers starts each language's real server on a small project and checks that it works
// through LazyCode's client: suggestions where it gives them without setup, else formatting.
//
// Each language is skipped where its server isn't installed, and all are with -short.
// LAZYCODE_REAL_SERVERS changes that:
//
//	unset            every server that's installed
//	off              none
//	clangd,taplo     only these, and they must be installed (for CI)
//
// To run one: go test ./internal/lsp -run 'TestRealServers/Lua' -v
func TestRealServers(t *testing.T) {
	if testing.Short() {
		t.Skip("starts real servers")
	}
	only := os.Getenv("LAZYCODE_REAL_SERVERS")
	if only == "off" {
		t.Skip("LAZYCODE_REAL_SERVERS=off")
	}
	for _, tc := range realCases {
		srv, id, ok := ForPath(tc.file)
		if !ok {
			t.Fatalf("%s has no server", tc.file)
		}
		t.Run(tc.name, func(t *testing.T) {
			required := only != "" && slices.Contains(strings.Split(only, ","), srv.Name)
			switch {
			case only != "" && !required:
				t.Skip("not in LAZYCODE_REAL_SERVERS")
			case !srv.Installed() && required:
				t.Fatalf("%s isn't installed", srv.Command)
			case !srv.Installed():
				t.Skipf("%s isn't installed", srv.Command)
			}
			runRealCase(t, srv, id, tc)
		})
	}
}

// realCase is a project for one server. In text, ‸ marks where suggestions are asked for, and one of
// them must start with want. With no want, formatting the file must change it.
type realCase struct {
	name, file, text, want string
	files                  map[string]string // Others the project needs.
}

var realCases = []realCase{
	{name: "Go", file: "main.go", files: map[string]string{"go.mod": "module example.com/t\n\ngo 1.21\n"},
		text: "package main\n\nimport \"strings\"\n\nfunc main() { strings.Rep‸ }\n", want: "Repeat"},
	{name: "Python", file: "a.py", text: "import os\nos.pa‸\n", want: "path"},
	{name: "TypeScript", file: "a.ts", text: "const s: string = 'x';\ns.toUp‸\n", want: "toUpperCase"},
	{name: "JavaScript", file: "a.js", text: "[1, 2].ma‸\n", want: "map"},
	{name: "Rust", file: filepath.Join("src", "main.rs"),
		files: map[string]string{"Cargo.toml": "[package]\nname = \"t\"\nversion = \"0.1.0\"\nedition = \"2021\"\n"},
		text:  "fn main() {\n    let v: Vec<i32> = Vec::new();\n    v.le‸\n}\n", want: "len"},
	{name: "C", file: "a.c", text: "struct P { int width; };\nint main(void) { struct P p; p.wi‸; }\n", want: "width"},
	{name: "C++", file: "a.cpp", text: "struct P { int width; };\nint main() { P p; p.wi‸; }\n", want: "width"},
	{name: "Java", file: "A.java", text: "class A { void f() { String s = \"\"; s.toUp‸ } }\n", want: "toUpperCase"},
	{name: "C#", file: "Program.cs",
		files: map[string]string{"t.csproj": "<Project Sdk=\"Microsoft.NET.Sdk\">\n  <PropertyGroup><TargetFramework>net8.0</TargetFramework></PropertyGroup>\n</Project>\n"},
		text:  "class A { void F() { string s = \"\"; s.ToUp‸ } }\n", want: "ToUpper"},
	{name: "PHP", file: "a.php", text: "<?php\nfunction helloWorld() {}\nhelloW‸\n", want: "helloWorld"},
	{name: "Ruby", file: "a.rb", text: "class HelloWorld; end\nHelloW‸\n", want: "HelloWorld"},
	{name: "Lua", file: "a.lua", text: "local helloWorld = 1\nprint(helloW‸)\n", want: "helloWorld"},
	{name: "HTML", file: "a.html", text: "<di‸", want: "div"},
	{name: "CSS", file: "a.css", text: "a { colo‸ }\n", want: "color"},
	{name: "Shell", file: "a.sh", text: "ech‸\n", want: "echo"},
	{name: "JSON", file: "a.json", text: "{\"a\":1,   \"b\":[1,2]}\n"},
	{name: "YAML", file: "a.yaml", text: "a:    1\nb:   [1,   2]\n"},
	{name: "TOML", file: "a.toml", text: "a   =    1\n[b]\nc=\"d\"\n"},
}

func runRealCase(t *testing.T, srv Server, languageID string, tc realCase) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{tc.file: strings.Replace(tc.text, "‸", "", 1)}
	for name, content := range tc.files {
		files[name] = content
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(path), 0o755) //nolint:errcheck // Checked by the write.
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A git folder, as the project root most servers look for.
	exec.Command("git", "init", "-q", dir).Run() //nolint:errcheck // Only a hint.
	path := filepath.Join(dir, tc.file)
	c, err := Start(srv, Root(srv, path, dir), nil)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer c.Shutdown()
	text := []byte(files[tc.file])
	if err := c.Sync(path, languageID, text); err != nil {
		t.Fatal(err)
	}
	doc := NewDoc(text)

	if tc.want == "" {
		edits, err := c.Format(path, 2, true)
		if err != nil || len(edits) == 0 {
			t.Fatalf("format: %v %v", edits, err)
		}
		return
	}
	// Servers index the project first, and some answer with nothing until then.
	at := doc.Position(strings.Index(tc.text, "‸"))
	var labels []string
	for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); time.Sleep(time.Second) {
		items, _, err := c.Completion(path, at, Invoked, "")
		if err != nil {
			t.Fatalf("completion: %v", err)
		}
		labels = labels[:0]
		for _, it := range items {
			if strings.HasPrefix(strings.TrimSpace(it.Label), tc.want) {
				return
			}
			labels = append(labels, it.Label)
		}
	}
	if len(labels) > 30 {
		labels = labels[:30]
	}
	t.Fatalf("no suggestion %q; got %q", tc.want, labels)
}

package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

// Release checks, part three: moving around. Files, tabs, splits, the views and panels, every window
// a key opens, terminals, very large files and each language.

// Opening several files, going between their tabs, finding one by name, and closing them.
func TestSwitchingBetweenFiles(t *testing.T) {
	u := start(t, map[string]string{"a.txt": "first file\n", "b.txt": "second file\n", "c.txt": "third file\n"})
	u.open("a.txt")
	u.open("b.txt")
	u.open("c.txt")
	u.wait("third file")
	u.shortcut("alt+,")
	u.wait("second file")
	u.shortcut("alt+,")
	u.wait("first file")
	u.shortcut("alt+,") // Round to the last.
	u.wait("third file")
	u.shortcut("alt+.")
	u.wait("first file")

	// Ctrl+P finds a file by part of its name, and goes to it.
	u.shortcut("ctrl+p")
	u.wait("Open file")
	u.press("b.t")
	u.key(tcell.KeyEnter)
	u.wait("second file")
	u.waitGone("Open file")
	u.press("X") // The keys are in it.
	u.wait("Xsecond file")

	// Closing a changed file asks; Esc keeps it open.
	u.shortcut("ctrl+w")
	u.wait("Save")
	u.key(tcell.KeyEsc)
	u.wait("Xsecond file")
	u.shortcut("ctrl+w")
	u.press("d") // Don't save.
	u.waitGone("Xsecond file")
	if got := u.file("b.txt"); got != "second file\n" {
		t.Fatalf("saved anyway: %q", got)
	}
	u.shortcut("alt+q")
	u.shortcut("ctrl+w")
	u.wait("No tabs here.")
}

// A file in a subfolder opens from the tree, and from Ctrl+P.
func TestOpeningFilesInSubfolders(t *testing.T) {
	u := start(t, nil)
	if err := os.MkdirAll(filepath.Join(u.dir, "src", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	u.write(filepath.Join("src", "deep", "inner.go"), "package deep\n")
	u.shortcut("ctrl+p")
	u.press("inner")
	u.wait(filepath.Join("src", "deep", "inner.go"))
	u.key(tcell.KeyEnter)
	u.wait("package deep")
	u.wait("Go") // Its language, in the status bar.
}

// Ctrl+N makes a new file in the folder, and it opens.
func TestNewFileShortcut(t *testing.T) {
	u := start(t, nil)
	u.shortcut("ctrl+n")
	u.wait("New file in")
	u.press("made.txt")
	u.key(tcell.KeyEnter)
	u.wait("made.txt")
	u.press("hello")
	u.shortcut("ctrl+s")
	u.waitFile("made.txt", "hello")
}

// Splits: side by side and one above the other, each its own file, and Alt+W goes between them.
func TestSplitsAndFocus(t *testing.T) {
	u := start(t, map[string]string{"left.txt": "left side\n", "right.txt": "right side\n"})
	u.open("left.txt")
	u.shortcut("alt+shift+s")
	u.waitCount("left side", 2)
	u.open("right.txt") // Into the new split, which has the keys.
	u.wait("right side")
	u.wait("left side")
	u.press("R")
	u.wait("Rright side")
	u.shortcut("alt+w") // Back to the first split.
	u.shortcut("alt+w")
	u.until(func() bool {
		u.press("L")
		u.shortcut("ctrl+s")
		time.Sleep(30 * time.Millisecond)
		return strings.HasPrefix(u.file("left.txt"), "L")
	})
	if !strings.HasPrefix(u.file("left.txt"), "L") || strings.Contains(u.file("left.txt"), "R") {
		t.Fatalf("left.txt: %q", u.file("left.txt"))
	}

	// Split down too: three views, and closing them leaves one.
	u.shortcut("alt+shift+b")
	u.until(func() bool { return strings.Count(u.text(), "Ln ") >= 1 && strings.Count(u.text(), "side") >= 3 })
	u.shortcut("ctrl+w")
	u.shortcut("ctrl+w")
	u.until(func() bool { return strings.Count(u.text(), "side") <= 2 })
}

// The side views each show, and the second panel opens and closes.
func TestViewsAndPanels(t *testing.T) {
	u := startGit(t, map[string]string{"a.txt": "one\n"})
	u.shortcut("alt+g")
	u.wait("Not a Git repository")
	u.shortcut("alt+f")
	u.wait("Find:")
	u.shortcut("esc")
	u.shortcut("alt+e")
	u.wait("a.txt")
	before := u.text()
	u.shortcut("ctrl+b")
	u.until(func() bool { return u.text() != before })
	u.shortcut("ctrl+b")
	u.until(func() bool { return u.text() == before })
}

// Alt+Z turns word wrap on and off, and a long line wraps when it's on.
func TestWordWrapShortcut(t *testing.T) {
	long := strings.Repeat("word ", 60) + "END\n"
	u := start(t, map[string]string{"long.txt": long})
	u.open("long.txt")
	u.wait("NoWrap")
	u.waitGone("END")
	u.shortcut("alt+z")
	u.wait("Word wrap: on")
	u.wait("END") // Wrapped onto the screen.
	u.shortcut("alt+z")
	u.wait("Word wrap: off")
	u.waitGone("END")
}

// Every window a shortcut opens shows, and Esc closes it.
func TestEveryWindowShortcutOpensAndCloses(t *testing.T) {
	windows := []struct{ key, shows string }{
		{"alt+s", "⚙ Settings"},
		{"alt+k", "Shortcuts"},
		{"f1", "Commands"},
		{"alt+p", "Switch project"},
		{"alt+d", "Switch folder"},
		{"alt+shift+p", "New project"},
		{"alt+shift+f", "Add a folder"},
		{"ctrl+n", "New file in"},
		{"ctrl+p", "Open file"},
		{"alt+r", "Nothing to run here yet"},
	}
	for _, w := range windows {
		t.Run(w.key, func(t *testing.T) {
			u := start(t, map[string]string{"a.txt": "one\n"})
			u.shortcut(w.key)
			u.wait(w.shows)
			u.key(tcell.KeyEsc)
			u.waitGone(w.shows)
			u.alive(w.key)
		})
	}
}

// The menu bar opens from Alt+M and F10, its arrows go along it, and Esc closes it.
func TestMenuBarKeys(t *testing.T) {
	for _, key := range []string{"alt+m", "f10"} {
		t.Run(key, func(t *testing.T) {
			u := start(t, nil)
			u.shortcut(key)
			u.wait("Orchestrator")
			u.key(tcell.KeyRight)
			u.wait("Close Tab")
			u.key(tcell.KeyEsc)
			u.waitGone("Close Tab")
		})
	}
}

// Alt+X opens the command bar from inside a file, where : would be typed.
func TestCommandBarShortcut(t *testing.T) {
	u := start(t, map[string]string{"a.txt": "one\n"})
	u.open("a.txt")
	u.shortcut("alt+x")
	u.press("nope-x")
	u.key(tcell.KeyEnter)
	u.wait("Unknown command: nope-x")
	if got := u.file("a.txt"); got != "one\n" {
		t.Fatalf("typed into the file: %q", got)
	}
}

// Terminals: a new one runs commands, keys go to it, Ctrl+\ leaves, a second is its own, and the dock shows and hides.
func TestTerminals(t *testing.T) {
	if os.PathSeparator == '\\' {
		t.Skip("the commands here are for sh")
	}
	t.Setenv("SHELL", "/bin/sh")
	u := start(t, nil)
	u.shortcut("alt+shift+t")
	u.wait("❯")
	u.sendLine("echo sum-$((40+2))")
	u.wait("sum-42")
	u.sendLine("printf 'x:%s\\n' typed-here > out.txt")
	u.waitFile("out.txt", "x:typed-here\n")

	// Ctrl+\ leaves: : is the command bar again, not typed into the shell.
	u.key(tcell.KeyCtrlBackslash)
	u.run("nope-term")
	u.wait("Unknown command: nope-term")

	// A second terminal is its own shell.
	u.shortcut("alt+shift+t")
	u.sendLine("cd / && echo second-$PWD")
	u.wait("second-/")
	u.sendLine("exit")
	u.wait("exit")
	u.key(tcell.KeyCtrlBackslash)

	// The dock: Alt+T shows and hides it.
	u.shortcut("alt+t") // Open, as terminals were started: it hides.
	u.waitGone("❯+")
	u.shortcut("alt+t")
	u.wait("❯+")
}

// A terminal's output that never stops, and a lot of it, keeps the app answering.
func TestTerminalFloodKeepsTheAppResponsive(t *testing.T) {
	if os.PathSeparator == '\\' {
		t.Skip("the commands here are for sh")
	}
	t.Setenv("SHELL", "/bin/sh")
	u := start(t, nil)
	u.shortcut("alt+shift+t")
	u.wait("❯")
	u.sendLine("i=0; while [ $i -lt 200000 ]; do echo line-$i; i=$((i+1)); done; echo flood-done")
	u.key(tcell.KeyCtrlBackslash)
	began := time.Now()
	u.run("nope-flood")
	u.wait("Unknown command: nope-flood")
	if took := time.Since(began); took > 3*time.Second {
		t.Errorf("the command bar took %v while a terminal printed", took)
	}
}

// Very large files: a long file opens, goes to its end, takes an edit and saves exactly.
func TestLargeFileOpensEditsAndSaves(t *testing.T) {
	if testing.Short() {
		t.Skip("writes a 20 MB file")
	}
	var b strings.Builder
	for i := range 400_000 {
		fmt.Fprintf(&b, "line %07d with some text to make it longer than short\n", i)
	}
	text := b.String()
	u := start(t, map[string]string{"big.txt": text})
	began := time.Now()
	u.open("big.txt")
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("opening %d MB took %v", len(text)>>20, took)
	}
	u.shortcut("ctrl+end")
	u.wait("Ln 400001, Col 1")
	u.wait("line 0399999")
	u.press("end-of-file")
	u.shortcut("ctrl+home")
	u.wait("Ln 1, Col 1")
	u.press("start-")
	u.shortcut("ctrl+g")
	u.press("200000")
	u.key(tcell.KeyEnter)
	u.wait("Ln 200000, Col 1")
	u.wait("line 0199999")
	u.shortcut("ctrl+s")
	u.waitFile("big.txt", "start-"+text+"end-of-file")

	// Find reaches the far end.
	u.shortcut("ctrl+f")
	u.press("line 0399998")
	u.wait("1 match")
	u.key(tcell.KeyEnter)
	u.key(tcell.KeyEsc)
	u.wait("Ln 399999")
}

// One very long line (minified code) opens, wraps and edits without hanging.
func TestVeryLongLine(t *testing.T) {
	if testing.Short() {
		t.Skip("writes a 5 MB line")
	}
	line := strings.Repeat("var a=1;", 5<<20/8)
	u := start(t, map[string]string{"min.js": line + "\n"})
	u.open("min.js")
	u.shortcut("end")
	u.wait(fmt.Sprintf("Col %d", len(line)+1))
	u.press("//")
	u.shortcut("alt+z") // Wrap a 5 MB line.
	u.shortcut("home")
	u.press("/*x*/")
	u.shortcut("ctrl+s")
	u.waitFile("min.js", "/*x*/"+line+"//\n")
	u.alive("a 5 MB line")
}

// A binary file opens without breaking the screen, and isn't changed by opening or closing it.
func TestBinaryFileIsSafe(t *testing.T) {
	data := make([]byte, 64<<10)
	for i := range data {
		data[i] = byte(i * 7)
	}
	u := start(t, nil)
	if err := os.WriteFile(filepath.Join(u.dir, "blob.bin"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	u.shortcut("ctrl+p")
	u.press("blob")
	u.key(tcell.KeyEnter)
	u.wait("blob.bin")
	for _, line := range strings.Split(u.text(), "\n") {
		if strings.ContainsAny(line, "\x1b\x07") {
			t.Fatalf("a control character reached the screen: %q", line)
		}
	}
	u.shortcut("ctrl+end")
	u.shortcut("ctrl+w")
	u.alive("a binary file")
	if got, _ := os.ReadFile(filepath.Join(u.dir, "blob.bin")); string(got) != string(data) {
		t.Fatal("the binary file changed")
	}
}

// An empty file, and a folder of thousands of files.
func TestEmptyFileAndManyFiles(t *testing.T) {
	files := map[string]string{"empty.txt": ""}
	for i := range 3000 {
		files[fmt.Sprintf("f%04d.txt", i)] = fmt.Sprintf("file %d\n", i)
	}
	u := start(t, files)
	u.shortcut("ctrl+p")
	u.press("f2999")
	u.key(tcell.KeyEnter) // At once: the list may still be loading.
	u.wait("file 2999")
	u.shortcut("ctrl+p")
	u.press("empty")
	u.key(tcell.KeyEnter)
	u.wait("• empty.txt ×")
	u.shortcut("backspace")
	u.shortcut("delete")
	u.shortcut("ctrl+z")
	u.press("now")
	u.shortcut("ctrl+s")
	u.waitFile("empty.txt", "now")
}

// A file changed on disk while open: a clean one follows the disk; a changed one keeps its edits and asks.
func TestFileChangedOnDisk(t *testing.T) {
	u := start(t, map[string]string{"live.txt": "v1\n", "mine.txt": "base\n"})
	u.open("live.txt")
	u.write("live.txt", "v2 from outside\n")
	u.wait("v2 from outside")
	u.open("mine.txt")
	u.press("edit ")
	u.wait("mine.txt*") // Changed here first.
	u.write("mine.txt", "outside change\n")
	time.Sleep(300 * time.Millisecond)
	u.wait("edit base")
	u.shortcut("ctrl+s")
	u.wait("changed on disk")
	if got := u.file("mine.txt"); got != "outside change\n" {
		t.Fatalf("overwritten without asking: %q", got)
	}
}

// Each language opens with its name, takes typing, survives broken code, and saves.
func TestEveryLanguageOpensEditsAndSaves(t *testing.T) {
	samples := map[string]string{
		".go": "package main\n\nfunc main() {\n", ".py": "def f(:\n    return 'x\n", ".js": "const x = {a: [1, 2\n",
		".jsx": "const a = <div>{x</div>\n", ".ts": "let x: number = 'a'\ninterface I {\n", ".tsx": "const a = <T,>(x: T) => <b>{x}</b>\n",
		".rs": "fn main() { let x = 1\n", ".c": "#include <stdio.h>\nint main( {\n", ".h": "#ifndef X\n#define X 1\n",
		".cpp": "template<typename T> class A {\n", ".cs": "class A { void M( { }\n", ".java": "class A { void m() {\n",
		".php": "<?php echo 'x\n", ".rb": "def f\n  puts \"x\n", ".lua": "local function f(\n", ".yaml": "a: [1, 2\nb: c\n",
		".toml": "[table\nkey = \"v\"\n", ".json": "{\"a\": [1, 2,\n", ".sh": "if [ -z \"$x\" ; then\n", ".html": "<div><p>text</div>\n",
		".css": "a { color: red\n", ".scss": "$x: 1; a { b: $x\n", ".jsonc": "// c\n{\"a\": 1}\n", ".mjs": "export default {\n",
	}
	names := map[string]string{
		".go": "Go", ".py": "Python", ".js": "JavaScript", ".jsx": "JSX", ".ts": "TypeScript", ".tsx": "TSX", ".rs": "Rust",
		".c": "C", ".h": "C", ".cpp": "C++", ".cs": "C#", ".java": "Java", ".php": "PHP", ".rb": "Ruby", ".lua": "Lua",
		".yaml": "YAML", ".toml": "TOML", ".json": "JSON", ".sh": "Shell", ".html": "HTML", ".css": "CSS", ".scss": "CSS",
		".jsonc": "JSON", ".mjs": "JavaScript",
	}
	for ext, text := range samples {
		t.Run(ext, func(t *testing.T) {
			name := "sample" + ext
			u := start(t, map[string]string{name: text})
			u.open(name)
			u.wait(" " + names[ext] + " ")
			u.shortcut("ctrl+end")
			u.press("zz")
			u.shortcut("enter")
			u.shortcut("ctrl+home")
			u.shortcut("ctrl+/") // Commenting works or says why; it never breaks the file.
			u.shortcut("ctrl+/")
			u.shortcut("ctrl+s")
			// The file, not the message: a language server that can't start here says so over "Saved".
			u.until(func() bool { return strings.HasPrefix(u.file(name), text+"zz") })
		})
	}
}

// Enter in Ctrl+P before the list has loaded opens the file once it has, and Esc still cancels.
func TestFilePickerEnterWhileLoading(t *testing.T) {
	var a *app
	u := startTweaked(t, map[string]string{"one.txt": "one\n", "two.txt": "two\n"}, func(state *app) { a = state })
	u.onUI(a, func() {
		a.openFilePicker()
		s := a.switcher
		for _, r := range "two" {
			a.handleSwitcherKey(tcell.NewEventKey(tcell.KeyRune, r, 0))
		}
		if !s.loading {
			return // Loaded already: nothing to check this time.
		}
		a.handleSwitcherKey(tcell.NewEventKey(tcell.KeyEnter, 0, 0))
		a.handleSwitcherKey(tcell.NewEventKey(tcell.KeyRune, 'x', 0))
		if a.switcher != s || !s.queued || s.filter != "two" {
			t.Errorf("Enter while loading: switcher kept %v, queued %v, filter %q", a.switcher == s, s.queued, s.filter)
		}
	})
	u.wait("two")
	u.wait("• two.txt ×")
}

// File menu: Save All saves every changed file; Close Saved Tabs closes the clean ones, keeps the
// changed one, and leaves a terminal in the editor area alone.
func TestSaveAllAndCloseSavedTabs(t *testing.T) {
	if os.PathSeparator == '\\' {
		t.Skip("the terminal here is sh")
	}
	t.Setenv("SHELL", "/bin/sh")
	u := start(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n", "c.txt": "c\n"})
	u.screen.SetSize(120, 30)
	u.open("a.txt")
	u.press("1")
	u.open("b.txt")
	u.press("2")
	u.open("c.txt")
	u.wait("b.txt*")
	u.clickOn("File")
	u.clickOn("Save All")
	u.waitFile("a.txt", "1a\n")
	u.waitFile("b.txt", "2b\n")

	u.press("3") // c.txt changed, a and b saved.
	u.wait("c.txt*")
	u.shortcut("alt+shift+t")
	u.wait("❯")
	u.shortcut("alt+v") // The terminal into the editor area, beside the files.
	u.key(tcell.KeyCtrlBackslash)
	u.clickOn("File")
	u.clickOn("Close Saved Tabs")
	u.waitGone("a.txt ×")
	u.waitGone("b.txt ×")
	u.wait("c.txt*")
	u.alive("Close Saved Tabs with a terminal open")
}

// The tree's n makes a file where the tree is, and Git's a stages everything.
func TestNewFileFromTreeAndStageAll(t *testing.T) {
	u := startGit(t, map[string]string{"a.txt": "a\n"})
	u.git("init", "-q")
	u.key(tcell.KeyCtrlBackslash)
	u.shortcut("alt+e")
	u.press("n")
	u.wait("New")
	u.press("fresh.txt")
	u.key(tcell.KeyEnter)
	u.wait("fresh.txt")
	if _, err := os.Stat(filepath.Join(u.dir, "fresh.txt")); err != nil {
		t.Fatalf("not made: %v", err)
	}
	u.key(tcell.KeyCtrlBackslash)
	u.shortcut("alt+g")
	u.wait("Untracked (2)") // Read from the repository.
	u.press("a")
	u.until(func() bool { return strings.Contains(u.git("status", "--porcelain"), "A  a.txt") })
	u.until(func() bool { return strings.Contains(u.git("status", "--porcelain"), "A  fresh.txt") })
	u.wait("Staged (2)") // The app has read it too, or a stages again.
	u.press("a")
	u.wait("Everything is staged already.")
}

// The Run page's n adds a command, which then runs from the page.
func TestRunPageAddsACommand(t *testing.T) {
	u, _ := runUI(t, 120, 30, nil)
	u.run("play echo first-one; sleep 60")
	u.wait("● echo")
	u.press("n")
	u.wait("Command to run in")
	u.sendLine("echo page-added; sleep 60")
	u.wait("Added echo 2.")
	u.key(tcell.KeyEnter)
	u.wait("2 running")
	u.wait("page-added")
}

// Git's a before the repository has been read says so, and doesn't crash.
func TestStageAllBeforeTheStatusIsRead(t *testing.T) {
	var a *app
	u := startTweaked(t, map[string]string{"a.txt": "a\n"}, func(state *app) { a = state })
	u.onUI(a, func() {
		a.git.st = nil
		a.stageAll()
		if a.message == "" {
			t.Error("said nothing")
		}
	})
	u.alive("stage all with no status")
}

package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

// Release checks, part two: each editing shortcut does its job. Every case opens a file, presses the
// keys a person would, then saves with Ctrl+S, and the file on disk or the status bar must show it.

const sample = "alpha beta\ngamma delta\nepsilon\n"

type editCase struct {
	name   string
	file   string   // Which file to open, from editFiles. Default t.txt.
	keys   []string // Pressed in order. A key name, or "type:text" to type text.
	status string   // What the status bar must show after the keys, if set.
	want   string   // What the file must hold after saving, if set.
	check  func(t *testing.T, saved string)
}

var editFiles = map[string]string{
	"t.txt":    sample,
	"dup.txt":  "foo bar foo\nfoo\n",
	"main.go":  "package main\n\nfunc main() {\n\tx := 1\n}\n",
	"app.py":   "def f():\n    return 1\n",
	"init.lua": "local x = 1\n",
}

var editCases = []editCase{
	// Moving.
	{name: "right", keys: []string{"right"}, status: "Ln 1, Col 2"},
	{name: "left", keys: []string{"right", "right", "left"}, status: "Ln 1, Col 2"},
	{name: "down", keys: []string{"down"}, status: "Ln 2, Col 1"},
	{name: "up", keys: []string{"down", "down", "up"}, status: "Ln 2, Col 1"},
	{name: "end", keys: []string{"end"}, status: "Ln 1, Col 11"},
	{name: "home", keys: []string{"end", "home"}, status: "Ln 1, Col 1"},
	{name: "home goes to the indent first", file: "main.go", keys: []string{"down", "down", "down", "end", "home"}, status: "Ln 4, Col 5"},
	{name: "word right", keys: []string{"ctrl+right"}, status: "Ln 1, Col 6"},
	{name: "word left", keys: []string{"end", "ctrl+left"}, status: "Ln 1, Col 7"},
	{name: "file end", keys: []string{"ctrl+end"}, status: "Ln 4, Col 1"},
	{name: "file start", keys: []string{"ctrl+end", "ctrl+home"}, status: "Ln 1, Col 1"},
	{name: "page down", keys: []string{"pgdn"}, status: "Ln 4"},
	{name: "page up", keys: []string{"ctrl+end", "pgup"}, status: "Ln 1"},
	{name: "up keeps the column across a short line", keys: []string{"down", "end", "down", "down", "up", "up"}, status: "Ln 2, Col 12"},
	{name: "go to line", keys: []string{"ctrl+g", "type:3", "enter"}, status: "Ln 3, Col 1"},
	{name: "go to a line past the end goes to the last", keys: []string{"ctrl+g", "type:99", "enter"}, status: "Ln 4, Col 1"},

	// Selecting, then typing over the selection.
	{name: "select right", keys: []string{"shift+right", "type:X"}, want: "Xlpha beta\ngamma delta\nepsilon\n"},
	{name: "select left", keys: []string{"end", "shift+left", "type:X"}, want: "alpha betX\ngamma delta\nepsilon\n"},
	{name: "select to end", keys: []string{"shift+end", "type:X"}, want: "X\ngamma delta\nepsilon\n"},
	{name: "select to home", keys: []string{"end", "shift+home", "type:X"}, want: "X\ngamma delta\nepsilon\n"},
	{name: "select down", keys: []string{"shift+down", "type:X"}, want: "Xgamma delta\nepsilon\n"},
	{name: "select up", keys: []string{"down", "shift+up", "type:X"}, want: "Xgamma delta\nepsilon\n"},
	{name: "select page down", keys: []string{"shift+pgdn", "type:X"}, want: "X"},
	{name: "select page up", keys: []string{"ctrl+end", "shift+pgup", "type:X"}, want: "X"},
	{name: "select word right", keys: []string{"ctrl+shift+right", "type:X"}, want: "X beta\ngamma delta\nepsilon\n"},
	{name: "select word left", keys: []string{"end", "ctrl+shift+left", "type:X"}, want: "alpha X\ngamma delta\nepsilon\n"},
	{name: "select to file end", keys: []string{"ctrl+shift+end", "type:X"}, want: "X"},
	{name: "select to file start", keys: []string{"ctrl+end", "ctrl+shift+home", "type:X"}, want: "X"},
	{name: "select all", keys: []string{"ctrl+a", "type:X"}, want: "X"},
	{name: "select line", keys: []string{"ctrl+l", "type:X"}, want: "Xgamma delta\nepsilon\n"},
	{name: "select line twice takes the next", keys: []string{"ctrl+l", "ctrl+l", "type:X"}, want: "Xepsilon\n"},
	{name: "escape drops the selection", keys: []string{"shift+end", "esc", "type:X"}, want: "alpha betaX\ngamma delta\nepsilon\n"},
	{name: "next occurrence", file: "dup.txt", keys: []string{"ctrl+d", "ctrl+d", "type:X"}, want: "X bar X\nfoo\n"},
	{name: "all occurrences", file: "dup.txt", keys: []string{"ctrl+f2", "type:X"}, want: "X bar X\nX\n"},
	{name: "all occurrences, second key", file: "dup.txt", keys: []string{"ctrl+shift+l", "type:X"}, want: "X bar X\nX\n"},
	{name: "cursor below", keys: []string{"alt+down", "type:X"}, want: "Xalpha beta\nXgamma delta\nepsilon\n"},
	{name: "cursor above", keys: []string{"down", "alt+up", "type:X"}, want: "Xalpha beta\nXgamma delta\nepsilon\n"},
	{name: "cursor below, second key", keys: []string{"ctrl+alt+down", "type:X"}, want: "Xalpha beta\nXgamma delta\nepsilon\n"},
	{name: "cursor above, second key", keys: []string{"down", "ctrl+alt+up", "type:X"}, want: "Xalpha beta\nXgamma delta\nepsilon\n"},

	// Editing.
	{name: "typing", keys: []string{"type:hey "}, want: "hey alpha beta\ngamma delta\nepsilon\n"},
	{name: "enter", keys: []string{"enter"}, want: "\nalpha beta\ngamma delta\nepsilon\n"},
	{name: "enter keeps the indent", file: "main.go", keys: []string{"down", "down", "down", "end", "enter", "type:y := 2"},
		want: "package main\n\nfunc main() {\n\tx := 1\n\ty := 2\n}\n"},
	{name: "backspace", keys: []string{"right", "backspace"}, want: "lpha beta\ngamma delta\nepsilon\n"},
	{name: "backspace joins lines", keys: []string{"down", "backspace"}, want: "alpha betagamma delta\nepsilon\n"},
	{name: "delete", keys: []string{"delete"}, want: "lpha beta\ngamma delta\nepsilon\n"},
	{name: "delete word left", keys: []string{"end", "ctrl+backspace"}, want: "alpha \ngamma delta\nepsilon\n"},
	{name: "delete word left, second key", keys: []string{"end", "alt+backspace"}, want: "alpha \ngamma delta\nepsilon\n"},
	{name: "delete word right", keys: []string{"ctrl+delete"}, want: " beta\ngamma delta\nepsilon\n"},
	{name: "indent then outdent", keys: []string{"tab", "shift+tab"}, want: sample},
	{name: "indent", keys: []string{"tab"}, check: func(t *testing.T, saved string) {
		first := strings.SplitN(saved, "\n", 2)[0]
		if strings.TrimLeft(first, " \t") != "alpha beta" || first == "alpha beta" {
			t.Errorf("first line %q isn't indented", first)
		}
	}},
	{name: "indent a selection indents each line", keys: []string{"shift+down", "shift+end", "tab", "shift+tab"}, want: sample},
	{name: "move line down", keys: []string{"ctrl+shift+down"}, want: "gamma delta\nalpha beta\nepsilon\n"},
	{name: "move line up", keys: []string{"down", "ctrl+shift+up"}, want: "gamma delta\nalpha beta\nepsilon\n"},
	{name: "copy line down", keys: []string{"alt+shift+down", "type:X"}, want: "alpha beta\nXalpha beta\ngamma delta\nepsilon\n"},
	{name: "copy line up", keys: []string{"alt+shift+up", "type:X"}, want: "Xalpha beta\nalpha beta\ngamma delta\nepsilon\n"},
	{name: "delete line", keys: []string{"ctrl+shift+k"}, want: "gamma delta\nepsilon\n"},
	{name: "insert line below", keys: []string{"ctrl+enter", "type:X"}, want: "alpha beta\nX\ngamma delta\nepsilon\n"},
	{name: "insert line below, second key", keys: []string{"ctrl+j", "type:X"}, want: "alpha beta\nX\ngamma delta\nepsilon\n"},
	{name: "insert line above", keys: []string{"down", "ctrl+shift+enter", "type:X"}, want: "alpha beta\nX\ngamma delta\nepsilon\n"},
	{name: "comment Go", file: "main.go", keys: []string{"ctrl+/"}, want: "// package main\n\nfunc main() {\n\tx := 1\n}\n"},
	{name: "comment and uncomment Go", file: "main.go", keys: []string{"ctrl+/", "ctrl+/"}, want: editFiles["main.go"]},
	{name: "comment Python", file: "app.py", keys: []string{"shift+down", "shift+end", "ctrl+/"}, want: "# def f():\n#     return 1\n"},
	{name: "comment Lua", file: "init.lua", keys: []string{"ctrl+/"}, want: "-- local x = 1\n"},
	{name: "comment a text file says it can't", keys: []string{"ctrl+/"}, status: "no line comment"},

	// Clipboard and history.
	{name: "copy and paste", keys: []string{"shift+end", "ctrl+c", "ctrl+end", "ctrl+v", "see:Ln 4, Col 11"}, want: sample + "alpha beta"},
	{name: "cut", keys: []string{"shift+end", "ctrl+x"}, want: "\ngamma delta\nepsilon\n"},
	{name: "cut and paste elsewhere", keys: []string{"shift+end", "ctrl+x", "ctrl+end", "ctrl+v", "see:Ln 4, Col 11"}, want: "\ngamma delta\nepsilon\nalpha beta"},
	{name: "copy with nothing selected copies the line", keys: []string{"ctrl+c", "ctrl+end", "ctrl+v", "see:Ln 5"}, check: func(t *testing.T, saved string) {
		if !strings.HasSuffix(saved, "alpha beta\n") || strings.Count(saved, "alpha beta") != 2 {
			t.Errorf("got %q", saved)
		}
	}},
	{name: "undo", keys: []string{"type:Q", "ctrl+z"}, want: sample},
	{name: "redo", keys: []string{"type:Q", "ctrl+z", "ctrl+y"}, want: "Qalpha beta\ngamma delta\nepsilon\n"},
	{name: "redo, second key", keys: []string{"type:Q", "ctrl+z", "ctrl+shift+z"}, want: "Qalpha beta\ngamma delta\nepsilon\n"},
	{name: "undo after a line move", keys: []string{"ctrl+shift+down", "ctrl+z"}, want: sample},
	{name: "undo everything returns the file", keys: []string{"type:a", "enter", "ctrl+shift+k", "tab", "ctrl+z", "ctrl+z", "ctrl+z", "ctrl+z", "ctrl+z", "ctrl+z"}, want: sample},
}

func (u *ui) pressAll(keys []string) {
	for _, k := range keys {
		if text, ok := strings.CutPrefix(k, "type:"); ok {
			u.press(text)
			continue
		}
		if text, ok := strings.CutPrefix(k, "see:"); ok { // Paste reads the clipboard in the background, as a person would see.
			u.wait(text)
			continue
		}
		u.shortcut(k)
	}
}

func TestEveryEditingShortcutDoesItsJob(t *testing.T) {
	for _, c := range editCases {
		t.Run(c.name, func(t *testing.T) {
			name := c.file
			if name == "" {
				name = "t.txt"
			}
			u := start(t, editFiles)
			u.open(name)
			u.wait("Ln 1, Col 1")
			u.pressAll(c.keys)
			if c.status != "" {
				u.wait(c.status)
			}
			if c.want == "" && c.check == nil {
				return
			}
			u.shortcut("ctrl+s")
			if c.want != "" {
				u.waitFile(name, c.want)
				return
			}
			u.wait("Saved " + name)
			c.check(t, u.file(name))
		})
	}
}

// Saving writes exactly what's shown, keeps line endings, and Ctrl+S on a clean file changes nothing.
func TestSavingKeepsLineEndingsAndOnlyWhatChanged(t *testing.T) {
	u := start(t, map[string]string{"crlf.txt": "one\r\ntwo\r\n", "none.txt": "no newline"})
	u.open("crlf.txt")
	u.shortcut("ctrl+end")
	u.press("three")
	u.shortcut("enter")
	u.shortcut("ctrl+s")
	u.waitFile("crlf.txt", "one\r\ntwo\r\nthree\r\n")
	u.open("none.txt")
	u.shortcut("ctrl+s")
	u.shortcut("end")
	u.press("!")
	u.shortcut("ctrl+s")
	u.waitFile("none.txt", "no newline!")
}

// Unicode: wide and combined characters move and delete as one.
func TestEditingWideAndCombinedCharacters(t *testing.T) {
	u := start(t, map[string]string{"u.txt": "世界 é 👍🏽 x\n"})
	u.open("u.txt")
	u.shortcut("right")
	u.wait("Ln 1, Col 3") // A wide character is two columns.
	u.shortcut("delete")
	u.shortcut("ctrl+s")
	u.waitFile("u.txt", "世 é 👍🏽 x\n")
	u.shortcut("end")
	u.shortcut("left")
	u.shortcut("left")
	u.shortcut("backspace") // The thumb and its skin tone go together.
	u.shortcut("ctrl+s")
	u.waitFile("u.txt", "世 é  x\n")
	u.shortcut("home")
	u.shortcut("ctrl+right")
	u.shortcut("ctrl+right")
	u.shortcut("backspace") // e and its accent go together.
	u.shortcut("ctrl+s")
	u.waitFile("u.txt", "世   x\n")
}

// Several cursors type, delete and undo together.
func TestMultipleCursorsEditTogether(t *testing.T) {
	u := start(t, map[string]string{"m.txt": "a1\na2\na3\n"})
	u.open("m.txt")
	u.pressAll([]string{"alt+down", "alt+down", "end", "type:;", "backspace", "type:!", "home", "delete"})
	u.shortcut("ctrl+s")
	u.waitFile("m.txt", "1!\n2!\n3!\n")
	u.shortcut("ctrl+z")
	u.shortcut("ctrl+s")
	u.waitFile("m.txt", "a1!\na2!\na3!\n")
	u.shortcut("esc") // Back to one cursor.
	u.press("Z")
	u.shortcut("ctrl+s")
	u.until(func() bool { return strings.Count(u.file("m.txt"), "Z") == 1 })
}

// A file that's read-only on disk opens, can't be saved over, and says so; the text stays.
func TestReadOnlyFileIsNotLost(t *testing.T) {
	if os.PathSeparator == '\\' || os.Geteuid() == 0 {
		t.Skip("needs Unix permissions, and root can write anyway")
	}
	u := start(t, map[string]string{"ro.txt": "keep\n"})
	if err := os.Chmod(filepath.Join(u.dir, "ro.txt"), 0o444); err != nil {
		t.Fatal(err)
	}
	u.open("ro.txt")
	u.press("x")
	u.shortcut("ctrl+s")
	u.wait("Can't save ro.txt")
	if got := u.file("ro.txt"); got != "keep\n" {
		t.Fatalf("read-only file changed: %q", got)
	}
	u.wait("xkeep") // Still on screen, to save elsewhere.
	u.wait("ro.txt*")
}

// Typing into the editor must never reach the command bar, and Esc then : must.
func TestEscapeThenColonOpensTheCommandBar(t *testing.T) {
	u := start(t, map[string]string{"t.txt": sample})
	u.open("t.txt")
	u.press(":")
	u.shortcut("ctrl+s")
	u.waitFile("t.txt", ":"+sample)
	u.shortcut("esc")
	u.press(":nope-cmd")
	u.key(tcell.KeyEnter)
	u.wait("Unknown command: nope-cmd")
	if got := u.file("t.txt"); got != ":"+sample {
		t.Fatalf("the command was typed into the file: %q", got)
	}
}

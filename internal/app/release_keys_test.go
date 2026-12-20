package app

import (
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/Juan17la/lazycode/internal/keymap"
	"github.com/gdamore/tcell/v2"
)

// Release checks, part one: every shortcut. These press the keys a person presses, through the real
// UI loop, and look only at what the screen and the files show.

// keyNames is what a terminal sends for each named key.
var keyNames = map[string]tcell.Key{
	"enter": tcell.KeyEnter, "tab": tcell.KeyTab, "esc": tcell.KeyEsc, "backspace": tcell.KeyBackspace2,
	"delete": tcell.KeyDelete, "insert": tcell.KeyInsert, "up": tcell.KeyUp, "down": tcell.KeyDown,
	"left": tcell.KeyLeft, "right": tcell.KeyRight, "home": tcell.KeyHome, "end": tcell.KeyEnd,
	"pgup": tcell.KeyPgUp, "pgdn": tcell.KeyPgDn,
	"f1": tcell.KeyF1, "f2": tcell.KeyF2, "f3": tcell.KeyF3, "f4": tcell.KeyF4, "f5": tcell.KeyF5, "f6": tcell.KeyF6,
	"f7": tcell.KeyF7, "f8": tcell.KeyF8, "f9": tcell.KeyF9, "f10": tcell.KeyF10, "f11": tcell.KeyF11, "f12": tcell.KeyF12,
}

// keyEvent builds the event a terminal delivers for a key named as in keys.toml, such as "ctrl+shift+left".
func keyEvent(name string) *tcell.EventKey {
	var mods tcell.ModMask
	rest := name
	for {
		switch {
		case strings.HasPrefix(rest, "ctrl+") && len(rest) > len("ctrl+"):
			mods, rest = mods|tcell.ModCtrl, rest[len("ctrl+"):]
			continue
		case strings.HasPrefix(rest, "alt+") && len(rest) > len("alt+"):
			mods, rest = mods|tcell.ModAlt, rest[len("alt+"):]
			continue
		case strings.HasPrefix(rest, "shift+") && len(rest) > len("shift+"):
			mods, rest = mods|tcell.ModShift, rest[len("shift+"):]
			continue
		}
		break
	}
	if k, ok := keyNames[rest]; ok {
		return tcell.NewEventKey(k, 0, mods)
	}
	r := []rune(rest)[0]
	// Alt+Shift+S arrives as Alt and a capital S. With Ctrl, terminals that tell Shift apart (CSI u) send it as a modifier.
	if mods&tcell.ModShift != 0 && mods&tcell.ModCtrl == 0 && unicode.IsLetter(r) {
		r, mods = unicode.ToUpper(r), mods&^tcell.ModShift
	}
	if mods == tcell.ModCtrl && r >= 'a' && r <= 'z' { // Plain Ctrl+letter arrives as its control code.
		return tcell.NewEventKey(tcell.KeyCtrlA+tcell.Key(r-'a'), 0, tcell.ModCtrl)
	}
	return tcell.NewEventKey(tcell.KeyRune, r, mods)
}

func (u *ui) shortcut(name string) { u.post(keyEvent(name)) }

// defaultKeys lists every default binding as key and action, sorted by key.
func defaultKeys() [][2]string {
	m := keymap.Default()
	var out [][2]string
	for _, action := range keymap.Actions() {
		for _, key := range m.KeysFor(action) {
			out = append(out, [2]string{key, action})
		}
	}
	slices.SortFunc(out, func(a, b [2]string) int { return strings.Compare(a[0], b[0]) })
	return out
}

// Every default key, sent the way a terminal sends it, has the name it's bound under. A key that
// can't be typed would be a shortcut nobody can use.
func TestEveryDefaultKeyCanBeTyped(t *testing.T) {
	m := keymap.Default()
	seen := 0
	for _, action := range keymap.Actions() {
		keys := m.KeysFor(action)
		if len(keys) == 0 {
			t.Errorf("%s has no key", action)
		}
		for _, key := range keys {
			seen++
			if got := keymap.Name(keyEvent(key)); got != key {
				t.Errorf("%s (%s) arrives as %q", key, action, got)
			}
		}
	}
	if seen < 100 {
		t.Fatalf("only %d keys: the table didn't load", seen)
	}
}

// Every catalogued action has a key, and is listed in the shortcuts menu with a label.
func TestEveryCatalogEntryHasAKey(t *testing.T) {
	m := keymap.Default()
	for _, entry := range keymap.Catalog {
		if entry.Label == "" {
			t.Errorf("%s has no label", entry.Action)
		}
		if len(m.KeysFor(entry.Action)) == 0 && entry.Action != "app.onboarding" {
			t.Errorf("%s (%q) is listed without a key", entry.Action, entry.Label)
		}
	}
}

// alive checks that the app still answers: it leaves whatever the key opened, and the command bar runs.
func (u *ui) alive(after string) {
	u.t.Helper()
	select {
	case err := <-u.exited:
		u.t.Fatalf("%s: the app stopped: %v", after, err)
	default:
	}
	for range 3 {
		u.key(tcell.KeyEsc)
	}
	u.key(tcell.KeyCtrlBackslash) // Out of a terminal or AI tab, if the key opened one.
	u.key(tcell.KeyCtrlBackslash)
	u.run("still-here")
	u.wait("Unknown command: still-here")
}

// Each shortcut, pressed in a file with text and a selection, leaves the app working. One app per
// key, so that what one key opens can't hide what the next does.
func TestEveryShortcutKeepsTheAppWorking(t *testing.T) {
	if testing.Short() {
		t.Skip("starts the app once per key")
	}
	files := map[string]string{
		"main.go":  "package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n",
		"notes.md": "# Notes\n\nsome text\n",
	}
	keys := defaultKeys()
	done := map[string]bool{}
	for _, pair := range keys {
		key, action := pair[0], pair[1]
		if done[key] || action == "app.quit" { // Quitting has its own test.
			continue
		}
		done[key] = true
		t.Run(strings.ReplaceAll(key, "/", "slash")+"="+action, func(t *testing.T) {
			u := start(t, files)
			u.open("main.go") // Opening puts the keys in the file.
			u.wait("Ln 1, Col 1")
			u.mod(tcell.KeyDown, tcell.ModShift) // A selection, for keys that act on one.
			u.wait("Ln 2")
			u.shortcut(key)
			u.alive(key)
		})
	}
	if len(done) < 90 {
		t.Fatalf("only %d keys were pressed", len(done))
	}
}

// Ctrl+Q quits, and asks first about unsaved work.
func TestQuitShortcut(t *testing.T) {
	u := start(t, map[string]string{"a.txt": "one\n"})
	u.open("a.txt")
	u.press("x")
	u.wait("a.txt*")
	u.shortcut("ctrl+q")
	u.wait("Save")
	u.press("d") // Don't save.
	u.quit()
	if got := u.file("a.txt"); got != "one\n" {
		t.Fatalf("saved anyway: %q", got)
	}
	clean := start(t, map[string]string{"a.txt": "one\n"})
	clean.shortcut("ctrl+q")
	clean.quit()
}

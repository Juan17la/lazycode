package app

import (
	"strings"

	"github.com/Juan17la/lazycode/internal/keymap"
	"github.com/gdamore/tcell/v2"
)

// Pages: a screen that takes the whole window between the bars, over Code or Orchestrator, such as
// Run and Usage. What's under it stays as it was. Esc closes it, and so does anything that goes
// somewhere else. A page keeps its state on the app, so opening it again shows it as it was left.

type page interface {
	draw(a *app, r rect)
	// key handles a key, and reports whether it did: what it leaves is Esc, : and the global keys.
	// It's offered every key first, Ctrl+Space and the leave keys included.
	key(a *app, ev *tcell.EventKey) bool
	paste(a *app, text string)
	label() string // The mode at the left of the status line, such as RUN.
	hints() string // The status line's hints, three spaces apart.
}

func (a *app) openPage(p page) { a.page = p }

func (a *app) closePage() {
	if c, ok := a.page.(interface{ close() }); ok { // A page that reads in the background stops it.
		c.close()
	}
	a.page = nil
}

// pageHasKeys reports whether keys go to a page: one is open, and nothing is over it.
func (a *app) pageHasKeys() bool {
	return a.page != nil && a.switcher == nil && a.command == nil && a.find == nil && a.input == nil && a.review == nil
}

func (a *app) pageKey(ev *tcell.EventKey) {
	name := keymap.Name(ev)
	switch {
	case a.chord:
		a.chord = false
		if action := a.keys.LookupChord(keymap.Global, name); action != "" {
			a.do(action)
		}
	case a.page.key(a, ev):
	case ev.Key() == tcell.KeyEsc:
		a.closePage()
	case name == "ctrl+k":
		a.chord = true
		a.message = "Ctrl+K: press the key you'd press with Alt. F1 lists them."
	case name == ":":
		a.openCommand()
	default: // Not the panels' keys, which would act on what's hidden under the page.
		if action := a.keys.Lookup(keymap.Global, name); action != "" {
			a.do(action)
		}
	}
}

// leavePage closes the page for an action that goes somewhere else. It reports whether closing the
// page was all the action meant.
func (a *app) leavePage(action string) bool {
	if a.page == nil || strings.HasPrefix(action, "app.") || action == "command.open" || action == "run.play" {
		return false
	}
	a.closePage()
	return action == "tab.close"
}

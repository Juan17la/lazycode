package app

import (
	"fmt"
	"strings"

	"github.com/Juan17la/lazycode/internal/lsp"
	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

// paramHint is the call the cursor is in, shown over it as VS Code's parameter hints are: the
// function's parameters, with the one being typed picked out.
type paramHint struct {
	it            *tabItem
	sig           lsp.Signature
	shown         bool
	asking, again bool
}

// hintAfterKey opens the hint when a character the server names, such as "(", is typed, and asks
// again after each key while it shows, so it follows the cursor from parameter to parameter and
// closes when the server says the cursor left the call. It never starts a server.
func (a *app) hintAfterKey(it *tabItem, ev *tcell.EventKey) {
	if it == nil || it.ed == nil || ev.Key() == tcell.KeyEsc || it.ed.CursorCount() > 1 {
		a.hint = nil
		return
	}
	if a.hint != nil && a.hint.it != it {
		a.hint = nil
	}
	lc := a.runningServer(it.ed.File.Path)
	if lc == nil {
		a.hint = nil
		return
	}
	if a.hint == nil {
		typed := ev.Key() == tcell.KeyRune && ev.Modifiers()&(tcell.ModCtrl|tcell.ModAlt) == 0
		if !typed || !strings.ContainsRune(lc.SigTriggers, ev.Rune()) {
			return
		}
		a.hint = &paramHint{it: it}
	}
	a.askHint(lc, a.hint)
}

// askHint asks on a goroutine, one question at a time, and asks again after if keys came meanwhile.
func (a *app) askHint(lc *lspClient, h *paramHint) {
	if h.asking {
		h.again = true
		return
	}
	h.asking = true
	r := a.newRequest(h.it)
	_, languageID, _ := lsp.ForPath(r.file.Path)
	go func() {
		doc := lsp.NewDoc(r.text)
		err := lc.Sync(r.file.Path, languageID, r.text)
		var sig lsp.Signature
		ok := false
		if err == nil {
			sig, ok, err = lc.SignatureHelp(r.file.Path, doc.Position(r.off))
		}
		a.post(func() {
			h.asking = false
			switch {
			case a.hint != h:
			case h.again: // This answer is for text that's gone.
				h.again = false
				a.askHint(lc, h)
			case err != nil || !ok:
				a.hint = nil
			default:
				h.sig, h.shown = sig, true
			}
		})
	}()
}

// drawHint draws the hint over the cursor's line, or under it at the top of the screen: the
// signature with the current parameter picked out, and the first line of its documentation.
func (a *app) drawHint(w int) {
	h := a.hint
	if h == nil || !h.shown || !a.caretOn || h.it != a.tab() || !a.tabFocused || !a.overlayFree() {
		return
	}
	label, doc := h.sig.Label, ""
	for _, line := range strings.Split(h.sig.Doc, "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "```") {
			doc = line
			break
		}
	}
	more := ""
	if h.sig.Count > 1 {
		more = fmt.Sprintf("  (+%d)", h.sig.Count-1)
	}
	bw := min(max(runewidth.StringWidth(label+more), runewidth.StringWidth(doc))+4, w)
	bh := 3
	if doc != "" {
		bh++
	}
	x0 := max(0, min(a.caretX-1, w-bw))
	y0 := a.caretY - bh
	if y0 < 0 {
		y0 = a.caretY + 1
	}
	a.frame(rect{x0, y0, bw, bh}, a.th.border)
	maxX := x0 + bw - 1
	from, to := h.sig.Active[0], h.sig.Active[1]
	if from < 0 || to > len(label) || from > to {
		from, to = 0, 0
	}
	x := a.put(x0+2, y0+1, maxX, label[:from], a.th.primary)
	x = a.put(x, y0+1, maxX, label[from:to], a.th.accent.Bold(true).Underline(true))
	x = a.put(x, y0+1, maxX, label[to:], a.th.primary)
	a.put(x, y0+1, maxX, more, a.th.muted)
	if doc != "" {
		a.put(x0+2, y0+2, maxX, doc, a.th.muted)
	}
}

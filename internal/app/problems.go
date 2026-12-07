package app

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Juan17la/lazycode/internal/buffer"
	"github.com/Juan17la/lazycode/internal/lsp"
	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

// Problems are what language servers find wrong in files (diagnostics), shown as in VS Code: a
// wavy underline, the line number in the problem's colour, the message on the status line when the
// cursor is on it, F8 to go through them, and Alt+I for the message and the docs together.

// syncDelay is how long typing must pause before servers are sent the text, to check it again.
const syncDelay = 300 * time.Millisecond

// fileProblems are a file's problems as a server sent them, and where they are in the text, worked
// out again when the text changes.
type fileProblems struct {
	owner string // The server's key.
	ds    []lsp.Diagnostic
	snap  buffer.Snapshot
	spans []problem
}

// problem is a diagnostic as byte offsets in the file's current text.
type problem struct {
	from, to, line int
	severity       int
	message        string
}

// gotDiagnostics keeps a file's problems from a server: all of them, replacing what it sent before.
func (a *app) gotDiagnostics(owner, path string, ds []lsp.Diagnostic) {
	l := &a.lang
	if l.clients[owner] == nil {
		return // From a server that has stopped since.
	}
	if l.problems == nil {
		l.problems = map[string]*fileProblems{}
	}
	if len(ds) == 0 {
		delete(l.problems, path)
		return
	}
	l.problems[path] = &fileProblems{owner: owner, ds: ds}
}

// forgetProblems drops what a stopped server said.
func (a *app) forgetProblems(owner string) {
	for path, p := range a.lang.problems {
		if p.owner == owner {
			delete(a.lang.problems, path)
		}
	}
}

// problemsIn are a file's problems in order, placed in its current text by line and column, which
// keeps them on their lines while it's edited, until the server checks it again.
func (a *app) problemsIn(f *buffer.File) []problem {
	p := a.lang.problems[f.Path]
	if p == nil {
		return nil
	}
	s := f.Snapshot
	if p.spans != nil && p.snap.Same(s) {
		return p.spans
	}
	p.snap, p.spans = s, make([]problem, 0, len(p.ds))
	at := func(pos lsp.Position) int {
		if pos.Line >= s.LineCount() {
			return s.Len()
		}
		return s.LineStart(pos.Line) + lsp.ColumnOffset(s.Line(pos.Line), pos.Character)
	}
	for _, d := range p.ds {
		from, to := at(d.Range.Start), at(d.Range.End)
		if to <= from { // A place, not a stretch: the character there, or before it at a line's end.
			if from >= s.Len() || s.Slice(from, from+1)[0] == '\n' {
				from = max(0, from-1)
			}
			to = from + 1
		}
		p.spans = append(p.spans, problem{from, to, s.LineOf(from), d.Severity, problemText(d)})
	}
	slices.SortStableFunc(p.spans, func(x, y problem) int { return x.from - y.from })
	return p.spans
}

func problemText(d lsp.Diagnostic) string {
	msg := strings.TrimSpace(d.Message)
	if d.Source != "" {
		msg += " (" + d.Source + ")"
	}
	return msg
}

// severityStyle is a problem's colour: errors red, warnings yellow, the rest blue.
func (a *app) severityStyle(severity int) tcell.Style {
	switch severity {
	case 1:
		return a.th.icon["red"]
	case 2:
		return a.th.icon["yellow"]
	}
	return a.th.icon["blue"]
}

func severityIcon(severity int) string {
	switch severity {
	case 1:
		return "✖"
	case 2:
		return "⚠"
	}
	return "ℹ"
}

// problemCells marks the problems under cells drawn in a range of the text: what to underline and
// how, and the worst problem on each line. Hints are left out, as VS Code draws them faintly.
type problemCells struct {
	spans []problem
	worst map[int]int // Line to severity, the lowest number being the worst.
}

func (a *app) visibleProblems(f *buffer.File, firstLine, lastLine int) problemCells {
	pc := problemCells{worst: map[int]int{}}
	for _, p := range a.problemsIn(f) {
		if p.line < firstLine || p.line > lastLine || p.severity == 4 {
			continue
		}
		pc.spans = append(pc.spans, p)
		if w, ok := pc.worst[p.line]; !ok || p.severity < w {
			pc.worst[p.line] = p.severity
		}
	}
	return pc
}

// style puts a wavy underline in the problem's colour on a cell over one.
func (pc problemCells) style(a *app, offset int, st tcell.Style) tcell.Style {
	worst := 0
	for _, p := range pc.spans {
		if p.from <= offset && offset < p.to && (worst == 0 || p.severity < worst) {
			worst = p.severity
		}
	}
	if worst == 0 {
		return st
	}
	fg, _, _ := a.severityStyle(worst).Decompose()
	return st.Underline(tcell.UnderlineStyleCurly, fg)
}

// problemAtCursor is the worst problem the cursor is in, else the first on its line.
func (a *app) problemAtCursor(it *tabItem) (problem, bool) {
	cur := it.ed.CursorOffset()
	line := it.ed.File.LineOf(cur)
	var best problem
	found := false
	for _, p := range a.problemsIn(it.ed.File) {
		inside := p.from <= cur && cur <= p.to
		if p.line == line && (!found || inside && (best.from > cur || best.to < cur || p.severity < best.severity)) {
			best, found = p, true
		}
	}
	return best, found
}

// problemCounts says how many errors and warnings a file has.
func (a *app) problemCounts(f *buffer.File) (errors, warnings int) {
	for _, p := range a.problemsIn(f) {
		switch p.severity {
		case 1:
			errors++
		case 2:
			warnings++
		}
	}
	return errors, warnings
}

// nextProblem is F8, and Shift+F8 with step -1: the cursor goes to the next problem in the file,
// round the end, and its message shows.
func (a *app) nextProblem(step int) {
	it := a.currentFile()
	if it == nil {
		return
	}
	ps := a.problemsIn(it.ed.File)
	if len(ps) == 0 {
		a.message = "No problems in " + it.name() + "."
		return
	}
	cur := it.ed.CursorOffset()
	i := slices.IndexFunc(ps, func(p problem) bool { return p.from > cur })
	if step > 0 && i < 0 {
		i = 0
	} else if step < 0 {
		i = slices.IndexFunc(ps, func(p problem) bool { return p.from >= cur }) // The first not before.
		if i <= 0 {
			i = len(ps)
		}
		i--
	}
	p := ps[i]
	it.ed.GoToOffset(p.from)
	a.message = fmt.Sprintf("%s %s  (%d of %d)", severityIcon(p.severity), p.message, i+1, len(ps))
}

// syncEdited sends servers the text of open files that changed, once typing pauses, so that they
// check it again and send new problems. It runs after every event; comparing Snapshots is cheap.
func (a *app) syncEdited() {
	l := &a.lang
	if len(l.clients) == 0 || l.syncWaiting {
		return
	}
	if l.synced == nil {
		l.synced = map[*buffer.File]buffer.Snapshot{}
	}
	for f := range a.openFiles() {
		if s, ok := l.synced[f]; !ok || !s.Same(f.Snapshot) {
			l.syncWaiting = true
			time.AfterFunc(syncDelay, func() { a.post(a.flushSync) })
			return
		}
	}
}

// flushSync sends each changed open file to its running server. One that has none is noted as
// sent, and sent again when a server starts.
func (a *app) flushSync() {
	l := &a.lang
	l.syncWaiting = false
	if l.synced == nil {
		l.synced = map[*buffer.File]buffer.Snapshot{}
	}
	open := a.openFiles()
	for f := range l.synced {
		if _, ok := open[f]; !ok {
			delete(l.synced, f)
		}
	}
	for f := range open {
		snap := f.Snapshot
		if s, ok := l.synced[f]; ok && s.Same(snap) {
			continue
		}
		l.synced[f] = snap
		if f.ReadOnly() {
			continue
		}
		lc := a.runningServer(f.Path)
		if lc == nil {
			continue
		}
		_, languageID, _ := lsp.ForPath(f.Path)
		path, text := f.Path, snap.Slice(0, snap.Len())
		go lc.Sync(path, languageID, text) //nolint:errcheck // A server that fails says so on the next request.
	}
}

// hoverBox is Alt+I: the problems under the cursor and what the server says about the symbol, in
// a box over it, until the next key.
type hoverBox struct {
	it    *tabItem
	lines []chatLine
	width int
}

// hover asks for what shows in the hover box. Problems show at once; the server's docs join them.
func (a *app) hover() {
	it := a.currentFile()
	if it == nil {
		return
	}
	a.hoverSeq++
	seq := a.hoverSeq
	var problems []problem
	cur := it.ed.CursorOffset()
	for _, p := range a.problemsIn(it.ed.File) {
		if p.from <= cur && cur <= p.to {
			problems = append(problems, p)
		}
	}
	if len(problems) > 0 {
		a.hoverBox = a.layoutHover(it, problems, "")
	}
	if _, _, ok := lsp.ForPath(it.ed.File.Path); !ok {
		if len(problems) == 0 {
			a.message = "Nothing to show here."
		}
		return
	}
	a.withServer(it.ed.File.Path, func(lc *lspClient, languageID string) {
		r := a.newRequest(it)
		go func() {
			doc := lsp.NewDoc(r.text)
			err := lc.Sync(r.file.Path, languageID, r.text)
			docs := ""
			if err == nil {
				docs, err = lc.Hover(r.file.Path, doc.Position(r.off))
			}
			a.post(func() {
				switch {
				case seq != a.hoverSeq || a.tab() != it || it.ed.CursorOffset() != cur: // Moved on.
				case err != nil && len(problems) == 0:
					if m := lc.failure(err); m != "" {
						a.message = m
					}
				case docs != "":
					a.hoverBox = a.layoutHover(it, problems, docs)
				case len(problems) == 0:
					a.message = "Nothing to show here."
				}
			})
		}()
	})
}

// closeHover ends the box, and any answer still coming for it.
func (a *app) closeHover() {
	a.hoverBox = nil
	a.hoverSeq++
}

// layoutHover lays the box out once: the problems in their colours, then the docs as markdown.
func (a *app) layoutHover(it *tabItem, problems []problem, docs string) *hoverBox {
	const width = 66
	var lines []chatLine
	for _, p := range problems {
		var s styled
		s.add(severityIcon(p.severity)+" "+p.message, a.severityStyle(p.severity))
		for _, l := range wrapStyled(s, width) {
			lines = append(lines, chatLine{text: string(l.text), styles: l.styles})
		}
	}
	if docs != "" {
		if lines != nil {
			lines = append(lines, chatLine{})
		}
		lines = append(lines, a.markdown(&chatItem{text: docs}, width)...)
	}
	w := 0
	for i := range lines {
		lines[i].mark = ""
		w = max(w, runewidth.StringWidth(lines[i].text))
	}
	return &hoverBox{it: it, lines: lines, width: w}
}

// drawHover draws the box over the cursor's line, or under it near the top.
func (a *app) drawHover(w, h int) {
	b := a.hoverBox
	if b == nil || !a.caretOn || b.it != a.tab() || !a.tabFocused || !a.overlayFree() {
		return
	}
	bw := min(b.width+chatGutter+3, w)
	bh := min(len(b.lines)+2, 18)
	x0 := max(0, min(a.caretX-2, w-bw))
	y0 := a.caretY - bh
	if y0 < 1 {
		y0 = a.caretY + 1
		bh = min(bh, h-1-y0)
	}
	if bh < 3 {
		return
	}
	a.frame(rect{x0, y0, bw, bh}, a.th.border)
	a.drawChatLines(b.lines, rect{x0 + 1, y0 + 1, bw - 2, bh - 2}, 0)
}

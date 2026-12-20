package app

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Juan17la/lazycode/internal/keymap"
	"github.com/Juan17la/lazycode/internal/run"
	"github.com/Juan17la/lazycode/internal/term"
	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

const (
	// minWidthForRunList is where the list goes above the terminal instead of beside it.
	minWidthForRunList = 90
	gridMost           = 4
)

type runRowKind int

const (
	rowAll     runRowKind = iota // All logs.
	rowHome                      // A folder's name.
	rowService                   // A service, remembered or found.
	rowMore                      // Shows or hides what else was found in a folder.
)

// runRow is a line of the list.
type runRow struct {
	kind runRowKind
	s    *service
	dir  string
}

// rows is the list: this folder, the project's others that are set up, and any other with something
// running, so that nothing runs unseen.
func (p *runPage) rows(a *app) []runRow {
	rows := []runRow{{kind: rowAll}}
	dirs := a.projectDirs()
	for _, dir := range dirs {
		a.runEnv(dir)
	}
	var others []string
	for dir := range p.envs {
		if !slices.Contains(dirs, dir) && len(p.runningIn([]string{dir})) > 0 {
			others = append(others, dir)
		}
	}
	slices.Sort(others)
	for i, dir := range append(dirs, others...) {
		e := p.envs[dir]
		if i > 0 && e.isNew() {
			continue
		}
		rows = append(rows, runRow{kind: rowHome, dir: dir})
		for _, s := range e.services {
			rows = append(rows, runRow{kind: rowService, s: s, dir: dir})
		}
		if !e.isNew() && len(e.found) > 0 {
			rows = append(rows, runRow{kind: rowMore, dir: dir})
		}
		if e.isNew() || e.more {
			for _, s := range e.found {
				rows = append(rows, runRow{kind: rowService, s: s, dir: dir})
			}
		}
	}
	return rows
}

// choose selects a row.
func (p *runPage) choose(row runRow) {
	if row.kind == rowService {
		row.dir = row.s.home
	}
	if p.at != row {
		p.back, p.textTop, p.focused = 0, 0, false
	}
	p.at = row
}

// selected keeps the selection on a row that's there, and that can be selected.
func (p *runPage) selected(rows []runRow) runRow {
	if i := slices.Index(rows, p.at); i >= 0 {
		p.index = i
		return p.at
	}
	p.focused = false
	p.index = max(0, min(p.index, len(rows)-1))
	if rows[p.index].kind == rowHome {
		p.index--
	}
	p.at = rows[p.index]
	return p.at
}

func (p *runPage) move(a *app, delta int) {
	rows := p.rows(a)
	p.selected(rows)
	i := p.index + delta
	if i >= 0 && i < len(rows) && rows[i].kind == rowHome {
		i += pick(delta > 0, 1, -1)
	}
	i = max(0, min(i, len(rows)-1))
	if rows[i].kind == rowHome { // The last can't be one, so it's at the top.
		i = 0
	}
	p.choose(rows[i])
}

// current is the selected service, or nil.
func (p *runPage) current(a *app) *service { return p.selected(p.rows(a)).s }

// envOf is the folder the selection is in.
func (p *runPage) envOf(a *app) *runEnv {
	row := p.selected(p.rows(a))
	if row.dir == "" {
		return a.runEnv(a.dirPath())
	}
	return a.runEnv(row.dir)
}

func (p *runPage) label() string { return "RUN" }

func (p *runPage) hints() string {
	switch {
	case p.focused:
		return "Ctrl+Space back to the list   Keys go to the command"
	case p.filter != "":
		return "Esc shows every line   / changes it   PgUp PgDn scroll"
	case p.at.s != nil && p.at.s.running():
		return "Enter type in it   x stop   r restart   o open   a start all   X stop all   g grid   / filter   Esc close"
	}
	return "Enter start   Space tick   a start all   X stop all   n add   e edit   Del remove   g grid   / filter   Esc close"
}

func (p *runPage) paste(a *app, text string) {
	if s := p.current(a); p.focused && s != nil && s.running() {
		s.it.term.Paste(text)
		return
	}
	a.message = "Not pasted: Enter on a running command types in it."
}

// Keys.

func (p *runPage) key(a *app, ev *tcell.EventKey) bool {
	name := keymap.Name(ev)
	leave := name == keymap.Toggle || term.IsLeaveKey(ev)
	s := p.current(a)
	if p.focused {
		switch {
		case leave:
			p.focused = false
		case s == nil || !s.running(): // It ended while typing: what's typed on mustn't be taken for the page's keys.
			if name == "esc" || name == "enter" {
				p.focused = false
			}
		case strings.HasPrefix(name, "alt+") && slices.Contains(keymap.FromTerminal, a.keys.Lookup(keymap.Global, name)):
			return false
		default:
			s.it.term.Key(ev)
		}
		return true
	}
	if leave {
		if name == keymap.Toggle {
			p.focus(s)
		}
		return true
	}
	if ev.Key() == tcell.KeyRune && ev.Modifiers()&(tcell.ModAlt|tcell.ModCtrl) != 0 {
		return false
	}
	switch name {
	case "up", "k":
		p.move(a, -1)
	case "down", "j":
		p.move(a, 1)
	case "home":
		p.move(a, -len(p.rows(a)))
	case "end":
		p.move(a, len(p.rows(a)))
	case "pgup":
		p.scroll(a, max(1, p.height-2))
	case "pgdn":
		p.scroll(a, -max(1, p.height-2))
	case "enter":
		p.enter(a)
	case "tab":
		p.focus(s)
	case " ":
		p.tick(a, s)
	case "s":
		p.start(a, s)
	case "x":
		if s != nil {
			a.stopRun(s)
		}
	case "r":
		if s != nil {
			a.confirmRun(s, func() { a.restartRun(s) })
		}
	case "a":
		p.startAll(a)
	case "X":
		a.playStop("")
	case "n":
		p.add(a)
	case "e":
		p.edit(a, s)
	case "delete":
		p.remove(a, s)
	case "o":
		p.openURL(a, s)
	case "g":
		p.grid = !p.grid
	case "m":
		e := p.envOf(a)
		e.more = !e.more
	case "c":
		p.clear(a, s)
	case "/":
		p.ask(a)
	case "esc":
		switch {
		case p.filter != "":
			p.filter, p.back = "", 0
		case p.grid:
			p.grid = false
		default:
			return false
		}
	default:
		return false
	}
	return true
}

func (p *runPage) focus(s *service) {
	if s != nil && s.running() && p.filter == "" {
		p.focused = true
	}
}

// enter does what's likeliest: in a new folder it starts what's ticked, and then it starts a service,
// or types in one that's running.
func (p *runPage) enter(a *app) {
	row := p.selected(p.rows(a))
	switch {
	case row.kind == rowMore:
		e := a.runEnv(row.dir)
		e.more = !e.more
	case p.envOf(a).isNew():
		a.startEnv(p.envOf(a), true)
	case row.kind == rowAll:
		p.startAll(a)
	case row.s.running():
		p.focus(row.s)
	default:
		p.start(a, row.s)
	}
}

func (p *runPage) start(a *app, s *service) {
	if s != nil {
		a.confirmRun(s, func() {
			a.startRun(s)
			p.choose(runRow{kind: rowService, s: s})
		})
	}
}

// startAll starts what's ticked in the project's folders, or in the folder being set up.
func (p *runPage) startAll(a *app) {
	if e := p.envOf(a); e.isNew() {
		a.startEnv(e, true)
		return
	}
	a.playAll()
}

func (p *runPage) tick(a *app, s *service) {
	if s == nil {
		return
	}
	s.On = !s.On
	e := a.runEnv(s.home)
	switch {
	case s.saved:
		a.saveRuns(e)
	case !e.isNew(): // In a folder that's set up, ticking one of the rest puts it in.
		s.On = true
		a.keepRun(e, s)
		p.choose(runRow{kind: rowService, s: s})
	}
}

func (p *runPage) add(a *app) {
	e := p.envOf(a)
	a.ask1Line("Command to run in "+filepath.Base(e.dir)+":", "", func(command string) {
		s := a.addRun(e, command, "")
		p.choose(runRow{kind: rowService, s: s})
	})
}

// addRun puts a command the user wrote into a folder's environment, to run in dir under it.
func (a *app) addRun(e *runEnv, command, dir string) *service {
	s := a.runs.newService(e.dir, run.Service{Name: run.Unique(e.list(), run.NameFor(command)), Command: command, Dir: dir, On: true}, false)
	if e.isNew() && len(e.found) > 0 { // Part of what's being chosen.
		e.found = append(e.found, s)
	} else {
		a.keepRun(e, s)
		a.message = "Added " + s.Name + "."
	}
	return s
}

func (p *runPage) edit(a *app, s *service) {
	if s == nil {
		return
	}
	a.ask1Line("Command for "+s.Name+":", s.Command, func(command string) {
		if command == s.Command {
			return
		}
		s.Command = command
		if s.saved {
			a.saveRuns(a.runEnv(s.home))
			a.message = either(s.running(), "Saved. r restarts "+s.Name+" with it.", "Saved. Enter starts it.")
		} else {
			s.Kind, s.On = "", true // The user's own now.
		}
	})
}

func (p *runPage) remove(a *app, s *service) {
	switch {
	case s == nil:
	case s.saved:
		a.removeRun(s)
	case s.Kind == "":
		e := a.runEnv(s.home)
		e.found = slices.DeleteFunc(e.found, func(o *service) bool { return o == s })
	default:
		a.message = s.Name + " comes from this folder's files. Space unticks it."
	}
}

// openURL copies where the service can be reached, and opens it if there's a browser here.
func (p *runPage) openURL(a *app, s *service) {
	if s == nil || s.log == nil || s.log.URL() == "" {
		a.message = "It hasn't said where it can be reached."
		return
	}
	url := s.log.URL()
	a.copyText(url)
	a.message = either(p.browse(url) == nil, "Opened and copied ", "Copied ") + url
}

func (p *runPage) clear(a *app, s *service) {
	list := []*service{s}
	if s == nil {
		list = a.runs.all()
	}
	for _, s := range list {
		if s.it != nil {
			s.it.term.Clear()
			s.log.Clear()
		}
	}
	p.back = 0
}

func (p *runPage) ask(a *app) {
	a.ask1Line("Show lines with:", p.filter, func(text string) {
		p.filter, p.back, p.focused = text, 0, false
	})
}

func (p *runPage) scroll(a *app, lines int) {
	s := p.current(a)
	p.textTop = max(0, p.textTop-lines)
	if s == nil || p.filter != "" {
		p.back = max(0, p.back+lines)
	} else if s.it != nil {
		s.it.term.ScrollView(lines)
	}
}

// Drawing.

func (p *runPage) draw(a *app, r rect) {
	p.drawn.Store(time.Now().UnixNano())
	if r.w < 10 || r.h < 4 {
		return
	}
	rows := p.rows(a)
	row := p.selected(rows)
	p.drawTop(a, rect{r.x, r.y, r.w, 1})
	body := rect{r.x, r.y + 1, r.w, r.h - 1}
	if body.h >= 8 {
		a.drawLine(rect{r.x, body.y, r.w, 1}, a.th.border, '│', '─')
		body.y, body.h = body.y+1, body.h-1
	}
	var list, main, line rect
	if body.w >= minWidthForRunList {
		w := max(28, min(44, body.w*3/10))
		list, line, main = rect{body.x, body.y, w, body.h}, rect{body.x + w, body.y, 1, body.h}, rect{body.x + w + 1, body.y, body.w - w - 1, body.h}
	} else {
		h := min(len(rows), pick(a.runEnv(a.dirPath()).isNew(), body.h/2, max(2, body.h/3)))
		if p.focused { // The terminal matters most now.
			h = 1
		}
		list, line, main = rect{body.x, body.y, body.w, h}, rect{body.x, body.y + h, body.w, 1}, rect{body.x, body.y + h + 1, body.w, body.h - h - 1}
	}
	p.drawList(a, list, rows)
	a.fillBorder(line, pick(p.focused, a.th.borderFocus, a.th.border))
	if main.h < 2 {
		return
	}
	switch {
	case p.grid && len(p.tiles(rows)) > 0:
		p.drawGrid(a, main, p.tiles(rows))
	case row.s != nil:
		p.drawService(a, main, row.s)
	case p.envOf(a).isNew() && len(p.runningIn(nil)) == 0:
		p.drawSetup(a, main, p.envOf(a), nil)
	default:
		p.drawAll(a, main)
	}
}

type runButton struct {
	label, key string
	colour     string
	run        func()
}

// buttons draws buttons at the right end of a line, with their names while those fit. It returns where they start.
func (p *runPage) buttons(a *app, x, maxX, y int, list []runButton) int {
	text := func(b runButton, long bool) string {
		icon, name, _ := strings.Cut(b.label, " ")
		return " " + icon + " " + either(long, name+" ", "") + b.key + " "
	}
	// The last ones lose their names first.
	long, total := len(list), 0
	for _, b := range list {
		total += runewidth.StringWidth(text(b, true)) + 1
	}
	for long > 0 && total > maxX-x {
		long--
		total -= runewidth.StringWidth(text(list[long], true)) - runewidth.StringWidth(text(list[long], false))
	}
	at := maxX
	for i, b := range slices.Backward(list) {
		label := text(b, i < long)
		w := runewidth.StringWidth(label)
		if at-w < x {
			break
		}
		at -= w
		a.put(at, y, at+w, label, a.th.icon[b.colour].Bold(true))
		a.hits = append(a.hits, hit{area: rect{at, y, w, 1}, click: func(int, int, tcell.ModMask) { b.run() }})
		at--
	}
	return at
}

func (p *runPage) drawTop(a *app, r rect) {
	running, failed := p.count()
	x := a.put(r.x+1, r.y, r.x+r.w, a.projects[a.project].Name, a.th.accent)
	if dir := filepath.Base(a.dirPath()); dir != a.projects[a.project].Name {
		x = a.put(x, r.y, r.x+r.w, " › "+dir, a.th.primary)
	}
	x = min(x, r.x+r.w/3) // The buttons come first.
	at := p.buttons(a, x+1, r.x+r.w, r.y, []runButton{
		{"▶ Start all", "a", "green", func() { p.startAll(a) }},
		{"■ Stop all", "X", "red", func() { a.playStop("") }},
		{"+ Add command", "n", "cyan", func() { p.add(a) }},
		{either(p.grid, "□ One", "⊞ Grid"), "g", "blue", func() { p.grid = !p.grid }},
		{"⌕ Filter", "/", "yellow", func() { p.ask(a) }},
		{"⌫ Clear", "c", "muted", func() { p.clear(a, p.current(a)) }},
	})
	for _, part := range []struct {
		n     int
		text  string
		style tcell.Style
	}{{running, "running", a.th.success}, {failed, "failed", a.th.err}} {
		if text := fmt.Sprintf("  %d %s", part.n, part.text); part.n > 0 && x+len(text) < at { // Whole, or not at all: the menu bar has it too.
			x = a.put(x, r.y, at, text, part.style)
		}
	}
}

// runMark is a state's mark, its colour, and what it says.
func (a *app) runMark(s *service) (mark string, style tcell.Style, text string) {
	state, code := s.state()
	switch state {
	case runStarting:
		return "◐", a.th.icon["yellow"], "starting"
	case runRunning:
		return "●", a.th.success, "running " + uptime(time.Since(s.started))
	case runStopping:
		return "◑", a.th.icon["yellow"], either(s.again, "restarting", "stopping")
	case runEnded:
		return "○", a.th.muted, "exited 0"
	case runFailed:
		return "✗", a.th.err, either(s.fault != "", "couldn't start", either(code < 0, "killed", fmt.Sprintf("exited %d", code)))
	}
	return "○", a.th.muted, "stopped"
}

func (p *runPage) drawList(a *app, r rect, rows []runRow) {
	top := max(0, min(p.index-r.h/2, len(rows)-r.h))
	a.hits = append(a.hits, hit{
		area: r,
		click: func(_, y int, _ tcell.ModMask) {
			i := top + y - r.y
			if i < 0 || i >= len(rows) || rows[i].kind == rowHome {
				return
			}
			p.choose(rows[i])
			p.focused = false
			if a.mouse.clicks == 2 || rows[i].kind == rowMore {
				p.enter(a)
			}
		},
		wheel: func(delta int) { p.move(a, delta) },
	})
	maxX := r.x + r.w
	for i := top; i < len(rows) && i < top+r.h; i++ {
		row, y := rows[i], r.y+i-top
		sel := row == p.at
		on := func(st tcell.Style) tcell.Style { // A selection keeps each part's colour.
			if !sel {
				return st
			}
			if a.lowColour() {
				return a.th.active
			}
			return st.Background(bgOf(a.th.active))
		}
		if sel {
			for x := r.x; x < maxX; x++ {
				a.screen.SetContent(x, y, ' ', nil, a.th.active)
			}
		}
		switch row.kind {
		case rowAll:
			a.put(r.x+1, y, maxX, "≡ All logs", on(a.th.icon["cyan"].Bold(true)))
		case rowHome:
			e := p.envs[row.dir]
			x := a.put(r.x+1, y, maxX, filepath.Base(row.dir), a.th.primary.Bold(true))
			if note := either(e.isNew(), either(len(e.found) == 0, "nothing found yet", "what to run?"), ""); note != "" {
				a.put(x+2, y, maxX, note, a.th.icon["yellow"])
			}
		case rowMore:
			e := p.envs[row.dir]
			a.put(r.x+3, y, maxX, fmt.Sprintf("%s %d more found", either(e.more, "▾", "▸"), len(e.found)), on(a.th.muted))
		case rowService:
			p.drawRow(a, row.s, r.x+1, y, maxX, on)
		}
	}
	if top+r.h < len(rows) {
		a.put(maxX-2, r.y+r.h-1, maxX, "↓", a.th.accent)
	}
}

func (p *runPage) drawRow(a *app, s *service, x, y, maxX int, on func(tcell.Style) tcell.Style) {
	start := x
	e := a.runEnv(s.home)
	box := either(s.On, "☑ ", "☐ ")
	if !s.saved && !e.isNew() {
		box = "+ "
	}
	x = a.put(x, y, maxX, box, on(pick(s.On, a.th.icon["green"], a.th.muted)))
	a.hits = append(a.hits, hit{area: rect{start, y, x - start, 1}, click: func(int, int, tcell.ModMask) {
		p.choose(runRow{kind: rowService, s: s})
		p.tick(a, s)
	}})
	right := ""
	if s.saved {
		mark, style, text := a.runMark(s)
		x = a.put(x, y, maxX, mark+" ", on(style))
		right = text
		if s.running() && s.log.URL() != "" {
			right = shortURL(s.log.URL()) + " " + uptime(time.Since(s.started))
		}
	} else {
		right = s.Kind
	}
	end := maxX - 1 - runewidth.StringWidth(right)
	if end > x+8 {
		a.put(end, y, maxX, right, on(a.th.muted))
	} else {
		end = maxX
	}
	name := a.th.primary
	if s.saved {
		name = a.th.icon[s.colour].Bold(true)
	}
	x = a.put(x, y, end-1, runewidth.Truncate(s.Name, max(0, end-1-x), "…"), on(name))
	if room := end - 2 - x; room > 12 { // A wide list has room for what it runs.
		a.put(x+2, y, end-1, runewidth.Truncate(s.Command, room-2, "…"), on(a.th.muted))
	}
}

// shortURL is a URL's port, which is what tells them apart.
func shortURL(url string) string {
	host := strings.TrimPrefix(strings.TrimPrefix(url, "https://"), "http://")
	host, _, _ = strings.Cut(host, "/")
	if i := strings.LastIndexByte(host, ':'); i >= 0 {
		return host[i:]
	}
	return host
}

// drawHead is a service's line over its terminal: its state, where it can be reached, and buttons.
func (p *runPage) drawHead(a *app, r rect, s *service, full bool) {
	maxX := r.x + r.w
	mark, style, text := a.runMark(s)
	end := maxX
	if full {
		var list []runButton
		if s.running() || s.stopping {
			list = append(list, runButton{"■ Stop", "x", "red", func() { a.stopRun(s) }}, runButton{"↻ Restart", "r", "cyan", func() { a.restartRun(s) }})
		} else {
			list = append(list, runButton{"▶ Start", "s", "green", func() { p.start(a, s) }})
		}
		list = append(list, runButton{"✎ Edit", "e", "muted", func() { p.edit(a, s) }}, runButton{"✗ Remove", "Del", "muted", func() { p.remove(a, s) }})
		used := 5 + runewidth.StringWidth(s.Name+text)
		if s.log != nil {
			used += 2 + runewidth.StringWidth(s.log.URL())
		}
		end = p.buttons(a, r.x+min(used, r.w*2/3), maxX, r.y, list)
	}
	x := r.x + 1
	if s.saved {
		x = a.put(x, r.y, end, mark+" ", style)
		x = a.put(x, r.y, end, s.Name, a.th.icon[s.colour].Bold(true))
		x = a.put(x, r.y, end, "  "+text, style)
	} else {
		x = a.put(x, r.y, end, s.Name, a.th.primary.Bold(true))
	}
	if s.it == nil {
		return
	}
	if back := s.it.term.ScrolledBack(); back > 0 {
		x = a.put(x, r.y, end, fmt.Sprintf("  ↑ %d lines", back), a.th.icon["yellow"])
	}
	if url := s.log.URL(); url != "" && s.running() {
		if x+2+runewidth.StringWidth(url) > end {
			url = shortURL(url)
		}
		start := x + 2
		x = a.put(start, r.y, end, url, a.th.icon["blue"].Underline(true))
		a.hits = append(a.hits, hit{area: rect{start, r.y, max(0, x-start), 1}, click: func(int, int, tcell.ModMask) { p.openURL(a, s) }})
	}
}

func (p *runPage) drawService(a *app, r rect, s *service) {
	e := a.runEnv(s.home)
	if !s.saved && e.isNew() {
		p.drawSetup(a, r, e, s)
		return
	}
	p.drawHead(a, rect{r.x, r.y, r.w, 1}, s, true)
	area := rect{r.x, r.y + 1, r.w, r.h - 1}
	p.width, p.height = area.w, area.h
	switch {
	case s.it == nil || s.fault != "":
		lines := []string{"$ " + s.Command, "", "in " + s.path(), "", either(s.saved, "Enter starts it.", "Found in this folder's files. Enter runs it, once you say so.")}
		if s.fault != "" {
			lines = append([]string{s.fault, ""}, lines...)
		}
		p.drawText(a, area, lines, "")
	case p.filter != "":
		p.drawLines(a, area, s.log.Last(p.back+area.h, p.filter), nil)
	default:
		p.drawTerminal(a, area, s, p.focused)
	}
}

// drawTerminal draws a service's screen, after giving it this size.
func (p *runPage) drawTerminal(a *app, r rect, s *service, focused bool) {
	it := s.it
	if r.w < 2 || r.h < 1 {
		return
	}
	if it.w != r.w || it.h != r.h {
		it.w, it.h = r.w, r.h
		it.term.ResizeKeeping(r.w, r.h)
	}
	it.term.Draw(a.screen, r.x, r.y, r.w, r.h)
	a.paintTermSelection(it)
	if x, y, visible := it.term.Cursor(); visible && focused && s.running() && a.overlayFree() {
		a.screen.ShowCursor(r.x+x, r.y+y)
	}
	a.terminalHit(it, r, func() {
		p.choose(runRow{kind: rowService, s: s})
		p.focus(s)
	})
}

// tiles are the services with a screen to show, four at a time, with the selected one among them.
func (p *runPage) tiles(rows []runRow) []*service {
	var out []*service
	at := 0
	for _, row := range rows {
		if row.kind == rowService && row.s.it != nil {
			if row == p.at {
				at = len(out)
			}
			out = append(out, row.s)
		}
	}
	from := at / gridMost * gridMost
	return out[from:min(len(out), from+gridMost)]
}

func (p *runPage) drawGrid(a *app, r rect, tiles []*service) {
	across := 1
	if len(tiles) > 2 || len(tiles) == 2 && r.w >= 120 {
		across = 2
	}
	down := (len(tiles) + across - 1) / across
	for i, s := range tiles {
		col, line := i%across, i/across
		x0, x1 := r.x+col*(r.w+1)/across, r.x+(col+1)*(r.w+1)/across-1
		if i == len(tiles)-1 { // An odd one out takes the rest of its row.
			x1 = r.x + r.w
		}
		y0, y1 := r.y+line*r.h/down, r.y+(line+1)*r.h/down
		if col > 0 {
			a.drawLine(rect{x0 - 1, y0, 1, y1 - y0}, a.th.border, '│', '─')
		}
		head := rect{x0, y0, x1 - x0, 1}
		sel := p.at.s == s
		p.drawHead(a, head, s, false)
		if sel { // Its heading is filled in.
			for x := head.x; x < head.x+head.w; x++ {
				text, style, _ := a.screen.Get(x, y0)
				a.screen.Put(x, y0, text, pick(a.lowColour(), style.Reverse(true), style.Background(bgOf(a.th.active))))
			}
		}
		a.hits = append(a.hits, hit{area: head, click: func(int, int, tcell.ModMask) {
			p.choose(runRow{kind: rowService, s: s})
			if a.mouse.clicks == 2 {
				p.grid = false
			}
		}})
		p.drawTerminal(a, rect{x0, y0 + 1, x1 - x0, y1 - y0 - 1}, s, sel && p.focused)
	}
}

// drawAll merges what every service printed, by when.
func (p *runPage) drawAll(a *app, r rect) {
	maxX := r.x + r.w
	head := either(p.filter == "", "All logs", "Lines with "+p.filter)
	x := a.put(r.x+1, r.y, maxX, head, a.th.accent)
	area := rect{r.x, r.y + 1, r.w, r.h - 1}
	p.height = area.h
	from := map[int64]*service{}
	var lines []run.Line
	need := p.back + area.h
	for _, s := range p.all() {
		if s.log == nil {
			continue
		}
		for _, line := range s.log.Last(need, p.filter) {
			from[line.Seq] = s
			lines = append(lines, line)
		}
	}
	slices.SortFunc(lines, func(x, y run.Line) int { return int(x.Seq - y.Seq) })
	if len(lines) > need {
		lines = lines[len(lines)-need:]
	}
	if len(lines) == 0 {
		p.drawText(a, area, []string{either(p.filter == "", "Nothing has been printed yet.", "No lines have that."), "", either(len(p.runningIn(nil)) > 0, "", "Enter starts what's ticked.")}, "")
		return
	}
	if p.back > 0 {
		a.put(x, r.y, maxX, fmt.Sprintf("  ↑ %d lines", p.back), a.th.icon["yellow"])
	}
	p.drawLines(a, area, lines, from)
}

// drawLines draws the end of some lines, or an earlier part once scrolled, each after its service's name.
func (p *runPage) drawLines(a *app, r rect, lines []run.Line, from map[int64]*service) {
	p.back = max(0, min(p.back, len(lines)-r.h))
	end := len(lines) - p.back
	lines = lines[max(0, end-r.h):end]
	width := 0
	for _, line := range lines {
		if s := from[line.Seq]; s != nil {
			width = max(width, min(r.w/4, runewidth.StringWidth(s.Name)))
		}
	}
	for i, line := range lines {
		x := r.x + 1
		if s := from[line.Seq]; s != nil {
			a.put(x, r.y+i, x+width, runewidth.Truncate(s.Name, width, "…"), a.th.icon[s.colour].Bold(true))
			x = a.put(x+width, r.y+i, r.x+r.w, " │ ", a.th.icon[s.colour])
		}
		a.put(x, r.y+i, r.x+r.w, runewidth.Truncate(line.Text, max(0, r.x+r.w-x), "…"), a.th.primary)
	}
	a.hits = append(a.hits, hit{
		area: r,
		click: func(_, y int, _ tcell.ModMask) { // On a line of all the logs, goes to its service.
			if i := y - r.y; i >= 0 && i < len(lines) && from[lines[i].Seq] != nil && a.mouse.clicks == 2 {
				p.choose(runRow{kind: rowService, s: from[lines[i].Seq]})
			}
		},
		wheel: func(delta int) { p.back = max(0, p.back-delta*wheelLines) },
	})
}

// drawSetup is the main area before anything is remembered for a folder: the selected command, then
// every one that Enter would run, in full.
func (p *runPage) drawSetup(a *app, r rect, e *runEnv, s *service) {
	a.put(r.x+1, r.y, r.x+r.w, either(len(e.found) == 0, "Nothing to run was found in ", "Found in ")+filepath.Base(e.dir), a.th.accent)
	p.height = r.h - 1
	var lines []string
	if len(e.found) == 0 {
		lines = append(lines, "n adds a command to run here.")
	} else {
		lines = append(lines, "Enter runs what's ticked, and remembers it for next time. Space ticks, e edits, n adds.", "")
		lines = append(lines, "Enter runs:")
		for _, f := range e.found {
			if f.On {
				lines = append(lines, "  ☑ "+f.Name, "      "+f.where())
			}
		}
		if s != nil && !s.On {
			lines = append(lines, "", "Not ticked, and selected:", "  ☐ "+s.Name, "      "+s.where())
		}
	}
	p.drawText(a, rect{r.x, r.y + 1, r.w, r.h - 1}, lines, "↓ PgDn shows the rest")
}

// drawText draws wrapped lines, from the top unless scrolled. more is said at the end if they don't fit.
func (p *runPage) drawText(a *app, r rect, text []string, more string) {
	var lines []string
	for _, line := range text {
		indent := line[:len(line)-len(strings.TrimLeft(line, " "))]
		for _, part := range wrapText(strings.TrimLeft(line, " "), max(1, r.w-2-len(indent))) {
			lines = append(lines, indent+part)
		}
	}
	p.textTop = max(0, min(p.textTop, len(lines)-r.h))
	for i := 0; i < r.h && p.textTop+i < len(lines); i++ {
		line := lines[p.textTop+i]
		style := a.th.primary
		if strings.HasPrefix(line, "      ") || strings.HasPrefix(line, "$ ") {
			style = a.th.icon["cyan"]
		}
		a.put(r.x+1, r.y+i, r.x+r.w, line, style)
	}
	if more != "" && p.textTop+r.h < len(lines) {
		w := runewidth.StringWidth(more) + 2
		a.put(r.x+r.w-w, r.y+r.h-1, r.x+r.w, " "+more+" ", a.th.accent.Reverse(true))
	}
	a.hits = append(a.hits, hit{area: r, click: func(int, int, tcell.ModMask) {}, wheel: func(delta int) { p.textTop = max(0, p.textTop+delta*wheelLines) }})
}

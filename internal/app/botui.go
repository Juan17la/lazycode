package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Juan17la/lazycode/internal/bots"
	"github.com/Juan17la/lazycode/internal/keymap"
	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

// Bots in Orchestrator: choosing one, telling it what to do, and making your own. Each is a page drawn
// in Orchestrator's main area, beside the threads, so the list stays in sight.

// dockedPage is a page that Orchestrator draws in its main area rather than over the whole window.
type dockedPage interface{ docked() }

// pageDocked reports whether the open page sits beside Orchestrator's threads.
func (a *app) pageDocked() bool {
	_, ok := a.page.(dockedPage)
	return ok && a.aiMode
}

// openBotPicker shows the bots to choose from, in Orchestrator.
func (a *app) openBotPicker() {
	a.setOrchestrator(true)
	p := &botsPage{}
	p.reload(a)
	a.openPage(p)
}

// modeText says what a mode lets a bot do.
func modeText(mode string) string {
	return map[string]string{"plan": "plan: reads, changes nothing", "edit": "edit: may change files", "ask": "ask: asks before each change"}[mode]
}

// The chat with a bot, before it starts: who it is, how it works, what to ask it, and a box for the task.

type botChat struct {
	set   bots.Set
	bot   bots.Bot // A copy: what's changed here is for this run only.
	task  string
	sel   int // The starter picked out, or -1.
	tools []string
	back  *botsPage
}

func (p *botChat) docked()       {}
func (p *botChat) label() string { return "BOT" }
func (p *botChat) hints() string {
	return "Enter start   ↑↓ suggestions   Tab use it   Ctrl+T tool   Ctrl+E mode   Ctrl+B branch   Esc all bots"
}

// openBotChat shows b, ready for a task.
func (a *app) openBotChat(set bots.Set, b bots.Bot, back *botsPage) {
	p := &botChat{set: set, bot: b, sel: -1, back: back}
	for _, h := range a.tools() {
		p.tools = append(p.tools, h.Name)
	}
	if p.bot.Tool == "" && len(p.tools) > 0 {
		p.bot.Tool = p.tools[0]
	}
	a.setOrchestrator(true)
	a.openPage(p)
}

func (p *botChat) paste(_ *app, text string) {
	p.task += strings.NewReplacer("\r", "", "\n", " ").Replace(text)
}

// useStarter puts a suggestion in the box. One ending in … is a start to finish.
func (p *botChat) useStarter(i int) {
	if i < 0 || i >= len(p.bot.Starters) {
		return
	}
	s := p.bot.Starters[i]
	p.task = strings.TrimSuffix(strings.TrimSuffix(s, "…"), " ") + either(strings.HasSuffix(s, "…"), " ", "")
	p.sel = -1
}

func (p *botChat) cycleTool() {
	if len(p.tools) > 0 {
		p.bot.Tool = cycle(p.tools, p.bot.Tool, 1)
	}
}

func (p *botChat) cycleMode()    { p.bot.Mode = cycle(bots.Modes, p.bot.Mode, 1) }
func (p *botChat) toggleBranch() { p.bot.Worktree = !p.bot.Worktree }
func (p *botChat) start(a *app)  { a.startBot(&p.set, p.bot, p.task) }
func (p *botChat) goBack(a *app) { a.openPage(p.back) }
func (p *botChat) starters() int { return len(p.bot.Starters) }

func (p *botChat) key(a *app, ev *tcell.EventKey) bool {
	switch name := keymap.Name(ev); name {
	case "esc":
		p.goBack(a)
	case "enter":
		if strings.TrimSpace(p.task) == "" && p.sel >= 0 {
			p.useStarter(p.sel)
			return true
		}
		p.start(a)
	case "tab":
		p.useStarter(max(p.sel, 0))
	case "up":
		if p.starters() > 0 {
			p.sel = pick(p.sel <= 0, p.starters()-1, p.sel-1)
		}
	case "down":
		if p.starters() > 0 {
			p.sel = pick(p.sel >= p.starters()-1, -1, p.sel+1)
		}
	case "backspace":
		_, size := utf8.DecodeLastRuneInString(p.task)
		p.task = p.task[:len(p.task)-size]
	case "ctrl+backspace", "alt+backspace":
		p.task = strings.TrimRightFunc(strings.TrimRightFunc(p.task, unicode.IsSpace), func(r rune) bool { return !unicode.IsSpace(r) })
	case "ctrl+t":
		p.cycleTool()
	case "ctrl+e":
		p.cycleMode()
	case "ctrl+b":
		p.toggleBranch()
	default:
		if ev.Key() == tcell.KeyRune && ev.Modifiers()&(tcell.ModCtrl|tcell.ModAlt) == 0 {
			p.task += string(ev.Rune())
			return true
		}
		return false
	}
	return true
}

// introLine is a line of the bot's introduction.
type introLine struct {
	indent int
	text   string
	style  tcell.Style
	click  func()
	sel    bool
}

func (p *botChat) draw(a *app, r rect) {
	if r.w < 20 || r.h < 8 {
		return
	}
	b := &p.bot
	maxX := r.x + r.w
	colour := a.th.icon[badgeColours[max(0, slices.IndexFunc(p.set.Bots, func(o bots.Bot) bool { return o.ID == b.ID }))%len(badgeColours)]]
	badge := colour.Reverse(true).Bold(true)

	// The header: whose chat this is, and the way back.
	x := a.put(r.x+1, r.y, maxX, " "+b.Badge+" ", badge)
	x = a.put(x+1, r.y, maxX, b.Name, a.th.primary.Bold(true))
	bx := a.headerButtons(r.y, x+2, maxX-1, []headerButton{{" ‹ All bots ", " ‹ ", a.th.accent, func() { p.goBack(a) }}})
	a.put(x, r.y, bx-1, "  "+b.Summary, a.th.muted)
	a.fillBorder(rect{r.x, r.y + 1, r.w, 1}, a.th.border)

	// The composer at the foot, as tall as its text.
	area := readable(rect{r.x, r.y + 2, r.w, r.h - 2})
	boxW := area.w
	text := p.task
	wrapped := wrapText(text, max(1, boxW-4))
	if len(wrapped) == 0 {
		wrapped = []string{""}
	}
	if len(wrapped) > 4 {
		wrapped = wrapped[len(wrapped)-4:]
	}
	boxH := len(wrapped) + 2
	chips := r.y + r.h - 1
	box := rect{area.x, chips - boxH, boxW, boxH}
	a.drawBox(box, a.th.borderFocus)
	a.put(box.x+2, box.y, box.x+box.w-2, " Task for "+b.Name+" ", a.th.accent)
	if text == "" {
		a.put(box.x+2, box.y+1, box.x+box.w-2, "Describe what "+b.Name+" should do, or pick a suggestion above…", a.th.muted)
		a.screen.ShowCursor(box.x+2, box.y+1)
	} else {
		for i, line := range wrapped {
			a.put(box.x+2, box.y+1+i, box.x+box.w-2, line, a.th.primary)
		}
		last := wrapped[len(wrapped)-1]
		a.screen.ShowCursor(min(box.x+2+runewidth.StringWidth(last), box.x+box.w-2), box.y+len(wrapped))
	}
	a.hits = append(a.hits, hit{area: box, click: func(int, int, tcell.ModMask) {}})

	// Under it, this run's settings, each a button, and Start, which always has its place.
	startLabel := " ▶ Start "
	sx := area.x + area.w - runewidth.StringWidth(startLabel)
	a.put(sx, chips, maxX, startLabel, pick(strings.TrimSpace(p.task) == "", a.pill("muted"), a.pill("green")))
	a.hits = append(a.hits, hit{area: rect{sx, chips, runewidth.StringWidth(startLabel), 1}, click: func(int, int, tcell.ModMask) { p.start(a) }})
	tool := either(b.Tool == "", "no AI tool installed", b.Tool)
	branch := either(b.Worktree, "☑ own branch", "☐ own branch")
	labels := []string{"◆ " + tool, "◆ " + modeText(b.Mode), branch}
	if width := runewidth.StringWidth(strings.Join(labels, "")) + 3*7; width > sx-area.x-2 { // Narrow: shorter.
		labels = []string{tool, b.Mode, branch}
	}
	cx := area.x + 1
	chip := func(key, label string, style tcell.Style, run func()) {
		start := cx
		cx = a.put(cx, chips, sx-1, key+" ", a.th.muted)
		cx = a.put(cx, chips, sx-1, label, style)
		a.hits = append(a.hits, hit{area: rect{start, chips, cx - start, 1}, click: func(int, int, tcell.ModMask) { run() }})
		cx += 3
	}
	chip("^T", labels[0], a.th.icon["cyan"], p.cycleTool)
	chip("^E", labels[1], a.th.icon["yellow"], p.cycleMode)
	chip("^B", labels[2], a.th.icon["purple"], p.toggleBranch)

	// Above the box, the bot introduces itself, as the first message of a chat.
	room := box.y - area.y - 1
	groups := p.intro(a, area.w-6, colour)
	for len(groups) > 2 && introHeight(groups) > room { // Short of room: the rules go first, then the method.
		groups = groups[:len(groups)-1]
	}
	var lines []introLine
	for _, g := range groups {
		lines = append(lines, g...)
	}
	if len(lines) > room {
		lines = lines[:max(0, room)]
	}
	for i, l := range lines {
		y := area.y + 1 + i
		style := l.style
		if l.sel {
			style = a.th.active
			a.put(area.x+l.indent-2, y, maxX, "❯", a.th.active)
		}
		end := a.put(area.x+l.indent, y, area.x+area.w, runewidth.Truncate(l.text, area.w-l.indent, "…"), style)
		if l.click != nil {
			click := l.click
			a.hits = append(a.hits, hit{area: rect{area.x + l.indent, y, end - area.x - l.indent, 1}, click: func(int, int, tcell.ModMask) { click() }})
		}
	}
}

// intro is what the bot says about itself, in groups that are left out from the end when there isn't
// room: who it is, what to ask it, how it works, its rules.
func (p *botChat) intro(a *app, width int, colour tcell.Style) [][]introLine {
	b := &p.bot
	var groups [][]introLine
	var g []introLine
	add := func(indent int, text string, style tcell.Style) {
		g = append(g, introLine{indent: indent, text: text, style: style})
	}
	end := func() {
		if len(g) > 0 {
			groups = append(groups, g)
		}
		g = nil
	}
	add(0, " "+b.Badge+"  "+b.Name, colour.Bold(true))
	role := ""
	if parts := bots.Sections(b.Prompt); len(parts) > 0 && parts[0].Title == "" {
		role, _, _ = strings.Cut(parts[0].Text, "\n\n")
	}
	if role == "" {
		role = b.Summary
	}
	for _, line := range wrapText(role, max(10, width)) {
		add(4, line, a.th.primary)
	}
	end()
	if len(b.Starters) > 0 {
		add(0, "", a.th.muted)
		add(4, "Try one of these", a.th.accent.Bold(true))
		for i, s := range b.Starters {
			g = append(g, introLine{indent: 6, text: "▸ " + s, style: a.th.icon["cyan"], sel: i == p.sel, click: func() { p.useStarter(i) }})
		}
		end()
	}
	if steps := bots.Steps(b.Prompt); len(steps) > 0 {
		add(0, "", a.th.muted)
		add(4, "How I work", a.th.accent.Bold(true))
		for i, s := range steps {
			add(6, fmt.Sprintf("%d  %s", i+1, s), a.th.muted)
		}
		end()
	}
	if rules := bots.Rules(b.Prompt); len(rules) > 0 {
		add(0, "", a.th.muted)
		add(4, "Rules I keep", a.th.accent.Bold(true))
		for _, s := range rules {
			add(6, "· "+s, a.th.muted)
		}
		end()
	}
	return groups
}

func introHeight(groups [][]introLine) int {
	n := 0
	for _, g := range groups {
		n += len(g)
	}
	return n
}

// Making your own bot, in steps: start from one, name it, choose what it keeps and add rules, how it
// runs, and a look at the result before it's written.

type botPart struct {
	title, text string
	keep        bool
}

type botBuilder struct {
	set                         bots.Set
	step                        int
	base                        *bots.Bot
	name, badge, summary, model string
	lastAuto                    string // The badge made from the name, so it changes with it until typed over.
	parts                       []botPart
	rules                       []string
	rule                        string
	tool, mode                  string
	worktree                    bool
	tools                       []string
	form                        modal
	back                        *botsPage
}

var builderSteps = []string{"Start from", "Name it", "What it knows", "How it runs", "Review"}

func (p *botBuilder) docked()       {}
func (p *botBuilder) label() string { return "NEW BOT" }
func (p *botBuilder) hints() string {
	return "↑↓ move   Enter choose   Space or ←→ change   Esc back a step"
}
func (p *botBuilder) paste(a *app, text string) {
	rows := p.form.rows()
	if p.form.sel < len(rows) && rows[p.form.sel].input != nil {
		*rows[p.form.sel].input += strings.NewReplacer("\r", "", "\n", " ").Replace(text)
	}
}

// openBotBuilder starts making a bot, from base if it's given.
func (a *app) openBotBuilder(back *botsPage, base *bots.Bot) {
	p := &botBuilder{set: back.set, back: back, mode: "edit", worktree: true}
	for _, h := range a.tools() {
		p.tools = append(p.tools, h.Name)
	}
	p.form = modal{inPage: true, submit: func() { p.submit(a) }, build: func() []modalRow { return p.rows(a) }}
	a.setOrchestrator(true)
	a.openPage(p)
	if base != nil {
		p.choose(base)
	}
}

func (p *botBuilder) goTo(step int) {
	p.step = max(0, min(step, len(builderSteps)-1))
	p.form.sel, p.form.top = 0, 0
	p.form.settle(p.form.rows(), 1)
}

// choose sets what the bot starts from, nil for nothing, and goes on to naming it.
func (p *botBuilder) choose(base *bots.Bot) {
	p.base, p.parts = base, nil
	if base != nil {
		for i, s := range bots.Sections(base.Prompt) {
			title := either(i == 0 && s.Title == "", "The role", s.Title)
			p.parts = append(p.parts, botPart{title: title, text: s.Text, keep: true})
		}
		p.summary, p.mode, p.worktree, p.tool, p.model = base.Summary, base.Mode, base.Worktree, base.Tool, base.Model
		if p.name == "" {
			p.name = "My " + base.Name
		}
	}
	p.goTo(1)
}

// id is the file name the bot gets.
func (p *botBuilder) id() string {
	return strings.Join(strings.FieldsFunc(slug(p.name), func(r rune) bool { return r == '-' }), "-")
}

// autoBadge is two letters from the name: its words' first letters, or its first two.
func (p *botBuilder) autoBadge() string {
	b := ""
	for _, w := range strings.Fields(p.name) {
		if r, _ := utf8.DecodeRuneInString(w); unicode.IsLetter(r) || unicode.IsDigit(r) {
			b += string(unicode.ToUpper(r))
		}
	}
	if len([]rune(b)) < 2 {
		b = strings.ToUpper(strings.ReplaceAll(p.id(), "-", ""))
	}
	r := []rune(b)
	return string(r[:min(2, len(r))])
}

func (p *botBuilder) badgeText() string {
	b := strings.ToUpper(strings.TrimSpace(p.badge))
	if b == "" {
		return p.autoBadge()
	}
	r := []rune(b)
	return string(r[:min(2, len(r))])
}

// next checks the step and goes on.
func (p *botBuilder) next(a *app) {
	if p.step == 1 {
		switch id := p.id(); {
		case strings.TrimSpace(p.name) == "" || id == "":
			a.message = "Give the bot a name, with letters or digits."
			return
		case id == bots.TeamFile:
			a.message = "team is kept for the rules every bot shares. Pick another name."
			return
		}
	}
	p.goTo(p.step + 1)
}

// submit is Enter in a text field: a new rule is added, anything else goes on.
func (p *botBuilder) submit(a *app) {
	if p.step == 2 && strings.TrimSpace(p.rule) != "" {
		p.rules = append(p.rules, strings.TrimSpace(p.rule))
		p.rule = ""
		p.form.sel++ // Still on the field, which moved down a row, for the next rule.
		return
	}
	p.next(a)
}

// body is the bot's role prompt, from what was kept and added.
func (p *botBuilder) body() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Your role: %s\n\n", strings.TrimSpace(p.name))
	role := strings.TrimSpace(p.summary) // A bot without its first part's role says what it does in its summary.
	if len(p.parts) > 0 && p.parts[0].title == "The role" && p.parts[0].keep {
		role = p.parts[0].text
	}
	b.WriteString(role)
	for i, part := range p.parts {
		if part.keep && !(i == 0 && part.title == "The role") {
			fmt.Fprintf(&b, "\n\n## %s\n\n%s", part.title, part.text)
		}
	}
	if len(p.rules) > 0 {
		b.WriteString("\n\n## Also\n")
		for _, r := range p.rules {
			b.WriteString("\n- " + r)
		}
	}
	return b.String()
}

func (p *botBuilder) bot() bots.Bot {
	b := bots.Bot{ID: p.id(), Name: strings.TrimSpace(p.name), Badge: p.badgeText(), Summary: strings.TrimSpace(p.summary),
		Tool: p.tool, Model: strings.TrimSpace(p.model), Mode: p.mode, Worktree: p.worktree, Prompt: p.body()}
	if p.base != nil {
		b.Starters = p.base.Starters
	}
	return b
}

// create writes the bot into this folder, then opens its chat, or its file to go on editing.
func (p *botBuilder) create(a *app, edit bool) {
	b := p.bot()
	path := filepath.Join(a.projectBotDir(), b.ID+".md")
	write := func() {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			a.message = "Not made: " + err.Error()
			return
		}
		if err := os.WriteFile(path, []byte(bots.File(&b)), 0o644); err != nil { //nolint:gosec // Meant to be committed and read.
			a.message = "Not made: " + err.Error()
			return
		}
		p.back.reload(a)
		if edit {
			a.editBotFile(path, "", b.Name+" is made. Saved changes here apply to its next thread.")
			return
		}
		if made := p.back.set.Find(b.ID); made != nil {
			a.openBotChat(p.back.set, *made, p.back)
			a.message = b.Name + " is made, in " + filepath.Join(".lazycode", "bots", b.ID+".md") + ". Give it a task."
			return
		}
		a.message = "Made " + path + ", but it didn't load: press r in Bots to see why."
	}
	if _, err := os.Stat(path); err == nil {
		a.ask(filepath.Base(path)+" is here already. Replace it?", choice{'r', "Replace", write}, choice{'c', "Cancel", func() {}})
		return
	}
	write()
}

func (p *botBuilder) rows(a *app) []modalRow {
	nextRow := modalRow{label: "Next ›", action: true, run: func() { p.next(a) }}
	switch p.step {
	case 0:
		rows := []modalRow{{label: "Pick the bot closest to what you want. Its method and rules come with it, and the next steps choose what it keeps and what you add."}}
		for i := range p.set.Bots {
			b := &p.set.Bots[i]
			rows = append(rows, modalRow{mark: b.Badge, markStyle: a.th.icon[badgeColours[i%len(badgeColours)]].Bold(true),
				label: b.Name + "  ·  " + b.Summary, value: b.Mode, run: func() { p.choose(b) }})
		}
		return append(rows, modalRow{mark: "✚", markStyle: a.th.accent, label: "Blank: I'll write what it does", run: func() { p.choose(nil) }})
	case 1:
		// The badge follows the name until it's typed over.
		if auto := p.autoBadge(); p.badge == "" || p.badge == p.lastAuto {
			p.badge, p.lastAuto = auto, auto
		}
		return []modalRow{
			{label: "How it shows in the list of bots and on its threads."},
			{label: "Name   ", input: &p.name},
			{label: "Badge  ", input: &p.badge},
			{label: "Summary", input: &p.summary},
			{label: "Two letters make the badge. The summary is one line: what it does, such as Writes the API docs from the code."},
			nextRow,
		}
	case 2:
		var rows []modalRow
		if p.base != nil {
			rows = append(rows, modalRow{label: "From " + p.base.Name, header: true},
				modalRow{label: "Each part is a piece of " + p.base.Name + "'s instructions. Untick what this bot shouldn't do."})
			for i := range p.parts {
				part := &p.parts[i]
				rows = append(rows, modalRow{label: either(part.keep, "☑ ", "☐ ") + part.title, value: partSize(part.text),
					change: func(int) { part.keep = !part.keep }})
			}
		} else {
			rows = append(rows, modalRow{label: "A blank bot starts with the team's shared rules and its summary. Add what it should always do below."})
		}
		rows = append(rows, modalRow{label: "Your own rules", header: true})
		for i, r := range p.rules {
			rows = append(rows, modalRow{label: "• " + r, change: func(int) {}, remove: func() { p.rules = slices.Delete(p.rules, i, i+1) }})
		}
		rows = append(rows,
			modalRow{label: "New rule", input: &p.rule},
			modalRow{label: "Enter adds a rule. One line each, such as: Use pnpm, never npm. Or: Tests go next to the file they test."},
			nextRow)
		return rows
	case 3:
		tools := append([]string{""}, p.tools...)
		return []modalRow{
			{label: "Tool", value: "‹ " + either(p.tool == "", "the default tool", p.tool) + " ›", change: func(d int) { p.tool = cycle(tools, p.tool, d) }},
			{label: "Mode", value: "‹ " + modeText(p.mode) + " ›", change: func(d int) { p.mode = cycle(bots.Modes, p.mode, d) }},
			{label: "Own branch", value: onOff(p.worktree), change: func(int) { p.worktree = !p.worktree }},
			{label: "Model ", input: &p.model},
			{label: "Own branch starts each task on a new branch in a worktree, so its changes are kept apart. A model left empty is the tool's own default."},
			nextRow,
		}
	}
	b := p.bot()
	from := "a blank bot"
	if p.base != nil {
		from = p.base.Name
	}
	kept := 0
	for _, part := range p.parts {
		if part.keep {
			kept++
		}
	}
	rows := []modalRow{
		{label: "✓ Make " + b.Name, action: true, run: func() { p.create(a, false) }},
		{label: "✎ Make it and open its file, to write more", run: func() { p.create(a, true) }},
		{label: fmt.Sprintf("%s  %s · from %s · keeps %d of %d parts · %d %s of your own · %s · %s · %s",
			b.Badge, b.Name, from, kept, len(p.parts), len(p.rules), either(len(p.rules) == 1, "rule", "rules"),
			either(b.Tool == "", "the default tool", b.Tool), b.Mode, either(b.Worktree, "own branch", "this branch"))},
	}
	if p.base == nil || b.ID != p.base.ID {
		if old := p.set.Find(b.ID); old != nil {
			rows = append(rows, modalRow{label: "⚠ This replaces " + old.Name + " in this folder, as it has the same file name."})
		}
	}
	rows = append(rows, modalRow{label: "What it's told", header: true})
	for _, line := range strings.Split(b.Prompt, "\n") {
		if strings.TrimSpace(line) != "" {
			rows = append(rows, modalRow{label: line})
		}
	}
	return rows
}

// partSize says how much a part of a prompt holds.
func partSize(text string) string {
	if n := len(bots.Steps(text)); n > 0 {
		return fmt.Sprintf("%d steps", n)
	}
	if n := strings.Count(text, "\n- ") + pick(strings.HasPrefix(text, "- "), 1, 0); n > 0 {
		return fmt.Sprintf("%d rules", n)
	}
	return fmt.Sprintf("%d words", len(strings.Fields(text)))
}

func (p *botBuilder) key(a *app, ev *tcell.EventKey) bool {
	if ev.Key() == tcell.KeyEsc {
		if p.step == 0 {
			a.openPage(p.back)
		} else {
			p.goTo(p.step - 1)
		}
		return true
	}
	if ev.Modifiers()&(tcell.ModCtrl|tcell.ModAlt) != 0 {
		return false
	}
	a.formKey(&p.form, ev)
	return true
}

func (p *botBuilder) draw(a *app, r rect) {
	if r.w < 20 || r.h < 6 {
		return
	}
	maxX := r.x + r.w
	x := a.put(r.x+1, r.y, maxX, "✚ Make your own bot", a.th.accent.Bold(true))
	x += 3
	full := 0
	for _, s := range builderSteps {
		full += runewidth.StringWidth(s) + 7
	}
	for i, s := range builderSteps { // The steps, each a way back to it once it's done.
		if full > maxX-x && i != p.step { // Narrow: the other steps are only numbered.
			s = ""
		}
		style := a.th.muted
		switch {
		case i == p.step:
			style = a.th.primary.Bold(true)
		case i < p.step:
			style = a.th.success
		}
		label := strings.TrimSpace(fmt.Sprintf("%d %s", i+1, s))
		if i < p.step {
			label = strings.TrimSpace("✓ " + s)
		}
		start := x
		x = a.put(x, r.y, maxX, label, style)
		if i < p.step {
			step := i
			a.hits = append(a.hits, hit{area: rect{start, r.y, x - start, 1}, click: func(int, int, tcell.ModMask) { p.goTo(step) }})
		}
		if i < len(builderSteps)-1 {
			x = a.put(x, r.y, maxX, either(full > maxX-x, " › ", "  ›  "), a.th.muted)
		}
	}
	a.fillBorder(rect{r.x, r.y + 1, r.w, 1}, a.th.border)
	area := readable(rect{r.x, r.y + 3, r.w, r.h - 3})
	a.put(area.x+1, area.y, area.x+area.w, builderSteps[p.step], a.th.accent.Bold(true))
	list := rect{area.x - 1, area.y + 2, area.w + 2, area.h - 2}
	rows := p.form.rows()
	p.form.settle(rows, 1)
	// First, as the last hit under the mouse wins: the rows' own clicks go after it.
	a.hits = append(a.hits, hit{area: list, click: func(int, int, tcell.ModMask) {}, wheel: func(d int) {
		if len(rows) > 0 {
			p.form.sel = max(0, min(p.form.sel+d, len(rows)-1))
			p.form.settle(rows, d)
		}
	}})
	a.drawRows(&p.form, rows, list)
}

package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Juan17la/lazycode/internal/bots"
	"github.com/Juan17la/lazycode/internal/clipboard"
	"github.com/Juan17la/lazycode/internal/config"
	"github.com/Juan17la/lazycode/internal/git"
	"github.com/Juan17la/lazycode/internal/keymap"
	"github.com/Juan17la/lazycode/internal/session"
	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

// Lazy Bots (doc 18): AI teammates with one role each. A bot is a preset for starting a thread: a tool,
// its flags, a prompt made of the team rules, the role and the task, and maybe a branch of its own.
// The gallery is a page; starting one is a window over it.

// botDirs are where the user's bots are, after the built-in ones: theirs for every project, then this
// folder's, which wins.
func (a *app) botDirs() []string {
	var dirs []string
	if dir, err := config.Dir(); err == nil {
		dirs = append(dirs, filepath.Join(dir, "bots"))
	}
	return append(dirs, a.projectBotDir())
}

// projectBotDir is where this folder's bots go, so a team can commit them.
func (a *app) projectBotDir() string { return filepath.Join(a.dirPath(), ".lazycode", "bots") }

// toggleBots opens the gallery, or closes it if it's open.
func (a *app) toggleBots() {
	if _, ok := a.page.(*botsPage); ok {
		a.closePage()
		return
	}
	p := &botsPage{}
	p.reload(a)
	a.openPage(p)
}

// Starting a bot.

// botTool is the installed tool a bot asks for, or the first installed one when it names none.
func (a *app) botTool(name string) (session.Harness, error) {
	tools := a.tools()
	if len(tools) == 0 {
		return session.Harness{}, errors.New("no AI tools found on this machine: install Claude Code, Codex, OpenCode or Gemini CLI")
	}
	if name == "" {
		return tools[0], nil
	}
	if i := slices.IndexFunc(tools, func(h session.Harness) bool { return strings.EqualFold(h.Name, name) }); i >= 0 {
		return tools[i], nil
	}
	return session.Harness{}, fmt.Errorf("%s isn't installed", name)
}

// botBranch is the branch a bot's task gets: bots/ and its first words.
func botBranch(task string) string {
	words := strings.FieldsFunc(slug(task), func(r rune) bool { return r == '-' })
	name := ""
	for _, w := range words {
		if name == "" {
			w = w[:min(len(w), 40)] // One long word still names the branch.
		}
		if len(name)+len(w) > 40 {
			break
		}
		name = strings.TrimPrefix(name+"-"+w, "-")
	}
	return "bots/" + either(name == "", "task", name)
}

// freeBranch is branch, or branch-2, -3… when a branch or worktree of that name is there already, so
// two bots can be given the same task.
func freeBranch(ctx context.Context, root, branch string) string {
	have, _ := git.Branches(ctx, root) //nolint:errcheck // Without the list, git itself refuses a clash.
	for n, try := 2, branch; ; n++ {
		_, err := os.Stat(worktreePath(root, try))
		if !slices.ContainsFunc(have, func(b git.Branch) bool { return b.Name == try }) && os.IsNotExist(err) {
			return try
		}
		try = fmt.Sprintf("%s-%d", branch, n)
	}
}

// botThreadName is how a bot's thread is listed: its badge and the start of the task, kept unique.
func (a *app) botThreadName(b *bots.Bot, task string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(task), "\n")
	name := b.Badge + ": " + runewidth.Truncate(line, 36, "…")
	for n, try := 2, name; ; n++ {
		if !slices.ContainsFunc(a.sessions.entries, func(e *sessionEntry) bool { return e.Name == try }) {
			return try
		}
		try = fmt.Sprintf("%s %d", name, n)
	}
}

// startBot starts b on task in the active folder: on a new branch in a worktree if b.Worktree, then as
// a thread of its tool with the whole prompt as the first message.
func (a *app) startBot(set *bots.Set, b bots.Bot, task string) {
	task = strings.TrimSpace(task)
	if task == "" {
		a.message = "Give the bot a task first."
		return
	}
	h, err := a.botTool(b.Tool)
	if err != nil {
		a.message = "Bot not started: " + err.Error()
		return
	}
	dir := a.dirPath()
	vars := bots.Vars{Project: filepath.Base(dir)}
	path, worktree := dir, ""
	a.background("Starting "+b.Name, func(ctx context.Context) (string, error) {
		root, err := git.Root(ctx, dir)
		if err != nil {
			if b.Worktree {
				return "", errors.New(filepath.Base(dir) + " isn't a Git repository, so the bot can't have its own branch. Turn off Own branch")
			}
			return "", nil
		}
		if st, err := git.ReadStatus(ctx, dir); err == nil {
			vars.Base, vars.Branch = st.Branch, st.Branch
		}
		if !b.Worktree {
			return "", nil
		}
		branch := freeBranch(ctx, root, botBranch(task))
		rel, err := filepath.Rel(root, dir)
		if err != nil {
			return "", err
		}
		wt := worktreePath(root, branch)
		if err := git.AddWorktree(ctx, root, wt, branch); err != nil {
			return "", err
		}
		path, worktree, vars.Branch = filepath.Join(wt, rel), branch, branch
		return "", nil
	}, func(_ string, err error) {
		if err != nil {
			a.message = "Bot not started: " + shown(err.Error())
			return
		}
		vars.Task = vars.Expand(task)
		prompt := set.Prompt(&b, vars)
		extra, given := b.CommandArgs(h.Name, h.Command, prompt)
		id, err := session.NewID()
		if err != nil {
			a.message = err.Error()
			return
		}
		e := &sessionEntry{Session: session.Session{ID: id, Name: a.botThreadName(&b, task), Harness: h.Name, Dir: path,
			Created: time.Now(), Worktree: worktree, Base: either(worktree == "", "", dir), Bot: b.ID}}
		a.closePage()
		if !a.launch(e, h, append(h.ArgsTool(id, "", false), extra...), false) {
			return
		}
		a.sessions.entries = append(a.sessions.entries, e)
		a.saveSessions()
		a.selectEntry(e)
		switch {
		case !given && clipboard.Write(prompt) == nil:
			a.message = h.Name + " can't be given a first message: the bot's prompt is on the clipboard, paste it in."
		case !given:
			a.message = h.Name + " can't be given a first message, and the clipboard isn't available."
		case worktree != "":
			a.message = b.Name + " is working on " + worktree + ", in " + path
		default:
			a.message = b.Name + " started."
		}
	})
}

// openBotStart is the window that starts a bot: the task, its starters, and the bot's settings for
// this run only.
func (a *app) openBotStart(set *bots.Set, b bots.Bot) {
	task := ""
	var names []string
	for _, h := range a.tools() {
		names = append(names, h.Name)
	}
	if b.Tool == "" && len(names) > 0 {
		b.Tool = names[0]
	}
	submit := func() {
		if strings.TrimSpace(task) == "" {
			a.message = "Give the bot a task first."
			return
		}
		a.closeModal(false)
		a.startBot(set, b, task)
	}
	a.openModal(&modal{title: b.Badge + "  Start " + b.Name, width: 72, hint: "Enter start   Tab next   ←→ change   Esc cancel", submit: submit,
		build: func() []modalRow {
			rows := []modalRow{{label: b.Summary}, {label: "Task", input: &task}}
			for _, s := range b.Starters {
				rows = append(rows, modalRow{label: "▸ " + s, run: func() {
					task = strings.TrimSuffix(strings.TrimSuffix(s, "…"), " ") + either(strings.HasSuffix(s, "…"), " ", "")
				}})
			}
			rows = append(rows,
				modalRow{label: "Settings for this run", header: true},
				modalRow{label: "Tool", value: "‹ " + either(b.Tool == "", "none installed", b.Tool) + " ›", change: func(d int) {
					if len(names) > 0 {
						b.Tool = cycle(names, b.Tool, d)
					}
				}},
				modalRow{label: "Model ", input: &b.Model},
				modalRow{label: "Mode", value: "‹ " + b.Mode + " ›", change: func(d int) { b.Mode = cycle(bots.Modes, b.Mode, d) }},
				modalRow{label: "Own branch", value: onOff(b.Worktree), change: func(int) { b.Worktree = !b.Worktree }},
				modalRow{label: "▶ Start " + b.Name, action: true, run: submit},
			)
			return rows
		}})
}

// Changing bots: each is a file the user edits in Code.

// editBotFile writes text to path unless something's there, then opens it in Code.
func (a *app) editBotFile(path, text, msg string) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			a.message = err.Error()
			return
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil { //nolint:gosec // Meant to be committed and read.
			a.message = err.Error()
			return
		}
	}
	a.closePage()
	a.setOrchestrator(false)
	a.openFile(a.dir(), path)
	a.message = msg
}

// editBot opens the file that changes b. A built-in bot gets a small file in this folder that extends it.
func (a *app) editBot(b *bots.Bot) {
	if b.Path != "" {
		a.editBotFile(b.Path, "", "Saved changes apply to the next bot you start.")
		return
	}
	a.editBotFile(filepath.Join(a.projectBotDir(), b.ID+".md"), fmt.Sprintf(`+++
extends = %q
# Change any of %s's settings here, such as:
# tool = "Codex"
# model = ""
# mode = "plan"
# worktree = false
+++
`, b.ID, b.Name), "Fields here replace "+b.Name+"'s; text under the +++ is added to its prompt.")
}

// duplicateBot copies b's whole prompt into this folder, to rewrite it rather than add to it.
func (a *app) duplicateBot(b *bots.Bot) {
	text := bots.File(b)
	a.editBotFile(filepath.Join(a.projectBotDir(), b.ID+".md"), text, "This file now replaces "+b.Name+" in this folder.")
}

// newBot asks for a name and writes a template for it.
func (a *app) newBot() {
	a.ask1Line("Name of the new bot:", "", func(name string) {
		name = strings.TrimSpace(name)
		id := strings.Join(strings.FieldsFunc(slug(name), func(r rune) bool { return r == '-' }), "-")
		if id == "" || id == bots.TeamFile {
			a.message = "A bot needs a name with letters or digits, other than team."
			return
		}
		a.editBotFile(filepath.Join(a.projectBotDir(), id+".md"), bots.Template(name), "Fill in the role, then start it from Bots.")
	})
}

// resetBot deletes the file that changed b, after asking.
func (a *app) resetBot(p *botsPage, b *bots.Bot) {
	if b.Path == "" {
		a.message = b.Name + " is the built-in one already."
		return
	}
	a.ask("Delete "+b.Path+"? "+b.Name+" goes back to what's under it.",
		choice{'y', "Delete", func() {
			if err := os.Remove(b.Path); err != nil {
				a.message = err.Error()
				return
			}
			p.reload(a)
			a.message = "Deleted " + filepath.Base(b.Path) + "."
		}},
		choice{'n', "Cancel", func() {}})
}

// The gallery.

type botsPage struct {
	set   bots.Set
	sel   int
	cols  int
	top   int // The first row of cards shown.
	shown int // How many rows of cards fit.
	// defTool is the tool a bot that names none runs on, looked up once rather than every frame.
	defTool string
}

func (p *botsPage) reload(a *app) {
	p.set = bots.Load(a.botDirs()...)
	p.defTool = "no tool installed"
	if tools := a.tools(); len(tools) > 0 {
		p.defTool = tools[0].Name
	}
	p.sel = max(0, min(p.sel, len(p.set.Bots)-1))
}

func (p *botsPage) label() string { return "BOTS" }

func (p *botsPage) hints() string {
	return "Enter start   e edit   d duplicate   n new   x reset   r reload   Esc close"
}

func (p *botsPage) paste(*app, string) {}

func (p *botsPage) cur() *bots.Bot {
	if p.sel < len(p.set.Bots) {
		return &p.set.Bots[p.sel]
	}
	return nil
}

func (p *botsPage) key(a *app, ev *tcell.EventKey) bool {
	if ev.Modifiers()&(tcell.ModAlt|tcell.ModCtrl) != 0 {
		return false
	}
	n, cols := len(p.set.Bots), max(1, p.cols)
	b := p.cur()
	switch keymap.Name(ev) {
	case "left", "h":
		p.sel = max(0, p.sel-1)
	case "right", "l", "tab":
		p.sel = min(n-1, p.sel+1)
	case "up", "k":
		p.sel = max(p.sel%cols, p.sel-cols)
	case "down", "j":
		p.sel = min(n-1, p.sel+cols)
	case "home":
		p.sel = 0
	case "end":
		p.sel = n - 1
	case "enter", " ":
		if b != nil {
			a.openBotStart(&p.set, *b)
		}
	case "e":
		if b != nil {
			a.editBot(b)
		}
	case "d":
		if b != nil {
			a.duplicateBot(b)
		}
	case "n":
		a.newBot()
	case "x":
		if b != nil {
			a.resetBot(p, b)
		}
	case "r":
		p.reload(a)
		a.message = fmt.Sprintf("%d bots.", len(p.set.Bots))
	default:
		return false
	}
	return true
}

// cardW is the narrowest a card gets; cards share what's left over.
const cardW, cardH = 30, 7

// badgeColours give each card's badge its own colour, in turn.
var badgeColours = []string{"blue", "green", "yellow", "purple", "cyan", "orange", "red"}

func (p *botsPage) draw(a *app, r rect) {
	if r.w < 20 || r.h < 4 {
		return
	}
	a.put(r.x+1, r.y, r.x+r.w, "Bots", a.th.accent.Bold(true))
	a.put(r.x+7, r.y, r.x+r.w, "· "+filepath.Base(a.dirPath())+" · "+fmt.Sprintf("%d teammates", len(p.set.Bots)), a.th.muted)
	y := r.y + 1
	if len(p.set.Errs) > 0 {
		msg := shown(p.set.Errs[0].Error())
		if len(p.set.Errs) > 1 {
			msg += fmt.Sprintf(" (and %d more)", len(p.set.Errs)-1)
		}
		a.put(r.x+1, y, r.x+r.w, "⚠ "+msg, a.th.err)
		y++
	}
	y++
	inner := r.w - 2
	p.cols = max(1, (inner+1)/(cardW+1))
	w := (inner - (p.cols - 1)) / p.cols
	p.shown = max(1, (r.y+r.h-y)/cardH)
	row := p.sel / p.cols
	p.top = max(min(p.top, row), row-p.shown+1)
	for i := range p.set.Bots {
		row, col := i/p.cols, i%p.cols
		if row < p.top || row >= p.top+p.shown {
			continue
		}
		box := rect{r.x + 1 + col*(w+1), y + (row-p.top)*cardH, w, cardH - 1}
		p.drawCard(a, i, box)
	}
	a.hits = append(a.hits, hit{area: rect{r.x, y, r.w, r.y + r.h - y}, click: func(int, int, tcell.ModMask) {}, wheel: func(d int) {
		p.sel = max(0, min(len(p.set.Bots)-1, p.sel+d*p.cols))
	}})
}

func (p *botsPage) drawCard(a *app, i int, box rect) {
	b := &p.set.Bots[i]
	on := i == p.sel
	border := pick(on, a.th.borderFocus, a.th.border)
	a.drawBox(box, border)
	badge := a.th.icon[badgeColours[i%len(badgeColours)]].Reverse(true).Bold(true)
	x := a.put(box.x+2, box.y, box.x+box.w-1, " "+b.Badge+" ", badge)
	x = a.put(x, box.y, box.x+box.w-1, " "+b.Name+" ", pick(on, a.th.accent.Bold(true), a.th.primary.Bold(true)))
	if b.Path != "" {
		x = a.put(x+1, box.y, box.x+box.w-1, "✎", a.th.muted)
	}
	a.putRight(box.y, x+1, box.x+box.w-2, " "+b.Mode+" ", a.th.muted)
	for j, line := range wrapText(b.Summary, max(1, box.w-4)) {
		if j == 3 {
			break
		}
		a.put(box.x+2, box.y+1+j, box.x+box.w-2, line, a.th.primary)
	}
	tool := either(b.Tool == "", p.defTool, b.Tool) + " · " + either(b.Worktree, "own branch", "this branch")
	a.put(box.x+2, box.y+4, box.x+box.w-2, tool, a.th.muted)
	a.hits = append(a.hits, hit{area: box, click: func(int, int, tcell.ModMask) {
		if p.sel == i && a.mouse.clicks >= 2 {
			a.openBotStart(&p.set, *b)
		}
		p.sel = i
	}})
}

// drawBox draws a rounded box's border in r, leaving its inside as it is.
func (a *app) drawBox(r rect, style tcell.Style) {
	if r.w < 2 || r.h < 2 {
		return
	}
	for x := r.x + 1; x < r.x+r.w-1; x++ {
		a.screen.SetContent(x, r.y, '─', nil, style)
		a.screen.SetContent(x, r.y+r.h-1, '─', nil, style)
	}
	for y := r.y + 1; y < r.y+r.h-1; y++ {
		a.screen.SetContent(r.x, y, '│', nil, style)
		a.screen.SetContent(r.x+r.w-1, y, '│', nil, style)
	}
	a.screen.SetContent(r.x, r.y, '╭', nil, style)
	a.screen.SetContent(r.x+r.w-1, r.y, '╮', nil, style)
	a.screen.SetContent(r.x, r.y+r.h-1, '╰', nil, style)
	a.screen.SetContent(r.x+r.w-1, r.y+r.h-1, '╯', nil, style)
}

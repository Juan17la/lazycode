package app

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"strings"

	"github.com/Juan17la/lazycode/internal/config"
	"github.com/Juan17la/lazycode/internal/lsp"
	"github.com/Juan17la/lazycode/internal/run"
	"github.com/gdamore/tcell/v2"
)

// askFirstQuestions turns off onboarding, which would otherwise stop every test that isn't about it
// at the first key.
var askFirstQuestions = true

// onboarding is the first-run screen (doc 07). It isn't shown again once config.toml exists, so it
// needs no marker of its own, and anyone who already has settings never sees it.
type onboarding struct {
	light, autoSave bool
	tools           []toolChoice
	row             int
	again           bool // Opened from the menus, so settings already exist and skipping changes nothing.
}

type toolChoice struct {
	lsp.Language
	status  string // "installed", "missing", or "needs" and the tools it can't install without.
	command string // What installs it here.
	picked  bool
}

// The rows that keys move between. The language tools follow these.
const (
	rowTheme = iota
	rowAutoSave
	rowTools
)

// firstQuestions opens onboarding on a first run.
func (a *app) firstQuestions() {
	if _, err := os.Stat(a.settingsPath("config.toml")); askFirstQuestions && errors.Is(err, fs.ErrNotExist) {
		a.onboard = newOnboarding()
	}
}

func newOnboarding() *onboarding {
	o := &onboarding{}
	for _, lang := range lsp.Languages {
		status, command := languageStatus(lang.Server)
		o.tools = append(o.tools, toolChoice{Language: lang, status: status, command: command})
	}
	return o
}

func (o *onboarding) rows() int { return rowTools + len(o.tools) }

// changeOnboardRow flips what the row holds. Only a tool that's missing can be picked.
func (a *app) changeOnboardRow() {
	o := a.onboard
	switch o.row {
	case rowTheme:
		o.light = !o.light
		a.setTheme(o.theme()) // So the choice can be seen while making it.
	case rowAutoSave:
		o.autoSave = !o.autoSave
	default:
		if t := &o.tools[o.row-rowTools]; t.status == "missing" {
			t.picked = !t.picked
		}
	}
}

func (o *onboarding) theme() string {
	if o.light {
		return "light"
	}
	return config.DefaultTheme
}

func (a *app) handleOnboardKey(ev *tcell.EventKey) {
	o := a.onboard
	switch ev.Key() {
	case tcell.KeyEsc:
		a.finishOnboarding(&onboarding{})
	case tcell.KeyEnter:
		a.finishOnboarding(o)
	case tcell.KeyUp, tcell.KeyBacktab:
		o.row = (o.row + o.rows() - 1) % o.rows()
	case tcell.KeyDown, tcell.KeyTab:
		o.row = (o.row + 1) % o.rows()
	case tcell.KeyLeft, tcell.KeyRight:
		a.changeOnboardRow()
	case tcell.KeyRune:
		if ev.Rune() == ' ' {
			a.changeOnboardRow()
		}
	}
}

// finishOnboarding saves the choices, then asks before running each picked install. Skipping
// passes an empty one: the defaults are saved too, because a skipped screen stays skipped.
func (a *app) finishOnboarding(o *onboarding) {
	again := a.onboard != nil && a.onboard.again
	a.onboard = nil
	if again {
		a.finishOnboardingAgain(o)
		return
	}
	a.cfg.UI.Theme, a.cfg.Editor.AutoSave = o.theme(), o.autoSave
	a.setTheme(o.theme())
	if err := config.EnsureFile(a.settingsPath("config.toml"), config.FirstConfig(o.theme(), o.autoSave)); err != nil {
		a.message = "Your choices weren't saved, so this screen will come back: " + err.Error()
	}
	a.askInstalls(o)
}

// finishOnboardingAgain applies only what was changed. Skipping passes an empty one, which changes nothing.
func (a *app) finishOnboardingAgain(o *onboarding) {
	if !o.again {
		a.setTheme(a.cfg.UI.Theme)
		return
	}
	if wasDark := a.cfg.UI.Theme != "light"; (o.light && wasDark) || (!o.light && a.cfg.UI.Theme == "light") {
		a.chooseTheme(o.theme())
	} else {
		a.setTheme(a.cfg.UI.Theme) // A theme that's neither stays, unless the row really changed it.
	}
	if o.autoSave != a.cfg.Editor.AutoSave {
		a.setConfig("editor", "auto_save", fmt.Sprint(o.autoSave))
	}
	a.askInstalls(o)
}

// languageStatus is "installed", "missing" with the command that installs it here, or "needs" and
// the tools it can't install without.
func languageStatus(srv lsp.Server) (status, command string) {
	if srv.Installed() {
		return "installed", ""
	}
	command, needs := srv.InstallCommand()
	if command == "" {
		return "needs " + needs, ""
	}
	return "missing", command
}

// askInstalls asks before running the picked installs.
func (a *app) askInstalls(o *onboarding) {
	var picked []lsp.Language
	for _, t := range o.tools {
		if t.picked {
			picked = append(picked, t.Language)
		}
	}
	if len(picked) > 0 {
		a.installLanguages(picked)
	}
}

// installLanguages asks once before running the installs of the languages not yet installed, each
// in a terminal tab of its own.
func (a *app) installLanguages(langs []lsp.Language) {
	var commands, names, missing []string
	for _, l := range langs {
		switch status, command := languageStatus(l.Server); {
		case status == "missing":
			commands, names = append(commands, command), append(names, l.Name)
		case status != "installed":
			missing = append(missing, l.Name+" "+status)
		}
	}
	if len(missing) > 0 {
		a.message = "Can't install " + strings.Join(missing, "; ") + "."
	}
	if len(commands) == 0 {
		if len(missing) == 0 {
			a.message = "Already installed."
		}
		return
	}
	a.ask(fmt.Sprintf("Install language support for %s by running: %s", strings.Join(names, ", "), strings.Join(commands, "  ·  ")),
		choice{'r', "Run", func() {
			for _, c := range commands {
				a.runInstall(c)
			}
		}},
		choice{'s', "Skip", func() {}})
}

// runInstall shows the install in a terminal tab, so its output and any failure can be read. It runs
// in the home folder, because from a project a go.mod could pick the Go toolchain and an .npmrc the
// package registry. Install is a fixed string, so a shell is
// safe, and on Windows it's what finds npm.cmd.
func (a *app) runInstall(command string) {
	home, err := os.UserHomeDir()
	if err != nil {
		a.message = "Can't install without a home folder: " + err.Error()
		return
	}
	it, err := a.openTerminal(home, run.Shell(command))
	if err != nil {
		a.message = err.Error()
		return
	}
	it.term.Name = command
}

// detail explains the row the cursor is on. A command gets a line of its own, so it can be read whole.
func (o *onboarding) detail() []string {
	if o.row < rowTools {
		return []string{"Space changes this."}
	}
	t := o.tools[o.row-rowTools]
	switch t.status {
	case "installed":
		return []string{t.Server.Name + " is ready to use."}
	case "missing":
		return []string{"Space selects it. You'll be asked before this runs:", t.command}
	}
	return []string{"Installing " + t.Server.Name + " needs " + strings.TrimPrefix(t.status, "needs ") + ", and none is installed."}
}

// onboardNotes are what the screen explains or discloses (Q-79, Q-80). The first, tips, is left out
// when the screen is short.
func onboardNotes(goos string) []string {
	notes := []string{
		"Shortcuts come in families: Alt+letter goes or shows, Alt+Shift+letter makes, Ctrl+Space goes in and out of a tab. Alt+P and Alt+D switch project and folder from anywhere. F1 finds any command and shows its key, F10 or Alt+M opens the menus.",
		"LazyCode looks on GitHub for a new version once a day. Set check = false under [updates] in :config to stop that.",
	}
	if goos == "darwin" {
		notes = append(notes, "On macOS, shortcuts shown as Alt+key are Ctrl+K, then that key. Option types special characters by default.")
	}
	return notes
}

func (a *app) drawOnboard(w, h int) {
	o := a.onboard
	width := max(1, min(62, w-2))
	var notes []string
	for _, part := range o.detail() {
		notes = append(notes, wrapText(part, width)...)
	}
	notes = append(notes, "")
	all := onboardNotes(runtime.GOOS)
	var rest []string
	for _, note := range all[1:] {
		rest = append(rest, append(wrapText(note, width), "")...)
	}
	if tips := append(wrapText(all[0], width), ""); 10+len(o.tools)+len(notes)+len(tips)+len(rest) <= h {
		notes = append(notes, tips...) // On a short screen the tips go; what's disclosed stays (Q-79).
	}
	notes = append(notes, rest...)
	// On a short screen the language list scrolls, so that Continue stays on it.
	shown := max(1, min(len(o.tools), h-10-len(notes)))
	first := min(max(0, o.row-rowTools-shown+1), len(o.tools)-shown)
	x0, y := (w-width)/2, max(0, (h-(8+shown+len(notes)))/2)
	maxX := x0 + width

	a.hits = append(a.hits[:0], hit{area: rect{0, 0, w, h}, click: func(int, int, tcell.ModMask) {}})
	for row := range h {
		for col := range w {
			a.screen.SetContent(col, row, ' ', nil, a.th.primary)
		}
	}
	line := func(text string, style tcell.Style) {
		a.put(x0, y, maxX, text, style)
		y++
	}
	// A row is clicked like it's pressed: that moves to it, and changes it.
	option := func(row int, text string) {
		style := a.th.primary
		if o.row == row {
			style = a.th.active
		}
		a.hits = append(a.hits, hit{area: rect{x0, y, width, 1}, click: func(int, int, tcell.ModMask) {
			o.row = row
			a.changeOnboardRow()
		}})
		line(text, style)
	}

	a.frame(rect{x0 - 2, y - 1, width + 4, 10 + shown + len(notes)}, a.th.borderFocus)
	line("✻ Welcome to LazyCode", a.th.accent)
	y++
	option(rowTheme, "Theme      "+either(o.light, "Dark   [Light]", "[Dark]  Light"))
	option(rowAutoSave, "Auto-save  "+either(o.autoSave, "Off    [On]", "[Off]   On"))
	y++
	line("Language tools", a.th.primary.Bold(true))
	for i := first; i < first+shown; i++ {
		t := o.tools[i]
		box := either(t.picked || t.status == "installed", "[x]", "[ ]")
		option(rowTools+i, fmt.Sprintf("%s %-15s %-27s %s", box, t.Name, t.Server.Name, t.status))
	}
	y++
	for _, note := range notes {
		line(note, a.th.muted)
	}
	skip := "[Esc] Skip"
	done := "[Enter] Continue"
	a.hits = append(a.hits,
		hit{area: rect{x0, y, len(skip), 1}, click: func(int, int, tcell.ModMask) { a.finishOnboarding(&onboarding{}) }},
		hit{area: rect{x0 + len(skip) + 3, y, len(done), 1}, click: func(int, int, tcell.ModMask) { a.finishOnboarding(o) }})
	line(skip+"   "+done, a.th.accent)
}

func either(cond bool, yes, no string) string {
	if cond {
		return yes
	}
	return no
}

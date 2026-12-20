package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Juan17la/lazycode/internal/run"
	"github.com/mattn/go-runewidth"
)

// playCommand is :play (Q-56, Q-57): alone, it shows Run and starts the folder's environment. With one
// of its words or the name of a service, it acts on that. Anything else is a command to run here and remember.
func (a *app) playCommand(command string) {
	words := strings.Fields(command)
	if len(words) == 0 {
		a.openRun()
		return
	}
	name := strings.Join(words[1:], " ")
	switch words[0] {
	case "stop":
		a.playStop(name)
		return
	case "restart":
		a.playRestart(name)
		return
	case "all":
		if name == "" {
			a.playAll()
			return
		}
	}
	if len(words) == 1 {
		a.runEnv(a.dirPath())
		a.detectRuns(a.runEnv(a.dirPath()))
		if s := a.findRun(words[0]); s != nil {
			a.confirmRun(s, func() {
				a.startRun(s)
				a.showRun(s)
			})
			return
		}
	}
	a.rememberAndRun(a.dirPath(), command)
}

// openRun shows the page, and starts whatever isn't running of what's remembered for this folder.
// The first time, the page shows what was found instead, and Enter starts that.
func (a *app) openRun() {
	dir := a.dirPath()
	e := a.runEnv(dir)
	if !e.isNew() && !slices.ContainsFunc(e.services, func(s *service) bool { return s.it != nil }) {
		delete(a.runs.envs, dir) // Nothing to lose by reading it again, in case it was changed outside.
		e = a.runEnv(dir)
	}
	a.detectRuns(e)
	a.openPage(a.runs)
	if !e.isNew() {
		a.startEnv(e, false)
		return
	}
	if len(e.found) > 0 {
		a.runs.choose(runRow{kind: rowService, s: e.found[0]})
		return
	}
	a.ask1Line("Command to run here:", "", func(typed string) { a.rememberAndRun(dir, typed) })
}

// runButtonPressed is Run on the menu bar, and its key: the Run window, over whatever is open.
func (a *app) runButtonPressed() {
	e := a.runEnv(a.dirPath())
	if !slices.ContainsFunc(e.services, func(s *service) bool { return s.it != nil }) {
		delete(a.runs.envs, e.dir) // Read again, in case it was changed outside.
		e = a.runEnv(e.dir)
	}
	a.detectRuns(e)
	a.openRunSetup(e)
}

// runLogLines is how much of the chosen command's output the Run window shows.
const runLogLines = 6

// openRunSetup is the Run window: a folder's commands, each with its state and the folder it runs in,
// and the output of the one chosen. Everything is started, stopped and added here; Logs opens the
// page with all the output. Until something is remembered, what the project's files offer is listed.
func (a *app) openRunSetup(e *runEnv) {
	list := func() []*service { return pick(e.isNew(), e.found, e.services) }
	var chosen *service // Whose output shows under the list.
	toggle := func(s *service) {
		if s.running() && !s.stopping {
			a.stopRun(s)
			return
		}
		a.confirmRun(s, func() { a.startRun(s) }) // While it's stopping, it starts again once it has.
	}
	stopAll := func() {
		for _, s := range e.services {
			if s.running() && !s.stopping {
				a.stopRun(s)
			}
		}
	}
	logs := func() {
		a.closeModal(false)
		if chosen != nil && chosen.saved {
			a.showRun(chosen)
			return
		}
		a.openPage(a.runs)
	}
	edit := func() {
		if chosen != nil {
			a.openEditRun(e, chosen)
		}
	}
	a.openModal(&modal{title: "▶ Run " + filepath.Base(e.dir), width: 88,
		hint: "Enter start or stop   Space tick   Del remove   Esc close",
		buttons: []modalButton{
			{"Run all", 'r', func() { a.startEnv(e, true) }},
			{"Stop all", 's', stopAll},
			{"Add command", 'a', func() { a.openAddRun(e) }},
			{"Edit", 'e', edit},
			{"Logs", 'l', logs},
		},
		build: func() []modalRow {
			a.runs.drawn.Store(time.Now().UnixNano()) // So output draws the window again while it's open.
			services := list()
			if !slices.Contains(services, chosen) {
				chosen = nil
				if len(services) > 0 {
					chosen = services[0]
				}
			}
			var rows []modalRow
			for _, s := range services {
				mark, style, state := a.runMark(s)
				rows = append(rows, modalRow{
					mark: mark, markStyle: style,
					label:  either(s.On, "☑ ", "☐ ") + s.Name + "   " + s.where(),
					value:  state,
					run:    func() { chosen = s; toggle(s) },
					change: func(int) { chosen = s; a.tickRun(e, s) },
					moved:  func() { chosen = s },
					remove: func() { a.runs.remove(a, s) },
				})
			}
			if len(rows) == 0 {
				rows = append(rows, modalRow{label: "Nothing to run here yet. Add a command, such as npm run dev, and the folder it runs in. Each one you add runs beside the others."})
			}
			rows = append(rows, modalRow{label: "+ Add command…", action: true, run: func() { a.openAddRun(e) }})
			if chosen != nil {
				rows = append(rows, modalRow{label: "Output · " + chosen.Name, header: true})
				var lines []run.Line
				if chosen.log != nil {
					lines = chosen.log.Last(runLogLines, "")
				}
				if len(lines) == 0 {
					rows = append(rows, modalRow{label: either(chosen.it == nil, "Not started yet. Enter starts it.", "Nothing printed yet.")})
				}
				for _, l := range lines {
					rows = append(rows, modalRow{label: runewidth.Truncate(l.Text, 78, "…")})
				}
				for range runLogLines - max(len(lines), 1) { // Its full height: a window that grows as output comes moves rows from under a click.
					rows = append(rows, modalRow{})
				}
			}
			return rows
		}})
}

// tickRun puts a command in or out of what Run all starts.
func (a *app) tickRun(e *runEnv, s *service) {
	s.On = !s.On
	if s.saved {
		a.saveRuns(e)
	}
}

// openEditRun changes what a command runs and where.
func (a *app) openEditRun(e *runEnv, s *service) {
	command, folder := s.Command, either(s.Dir == "", ".", filepath.FromSlash(s.Dir))
	a.openRunForm("✎ Edit "+s.Name, "Save", e, &command, &folder, func(typed, dir string) {
		if typed == s.Command && dir == s.Dir {
			return
		}
		s.Command, s.Dir = typed, dir
		if s.saved {
			a.saveRuns(e)
		} else {
			s.Kind, s.On = "", true // The user's own now.
		}
		a.message = either(s.running(), "Saved. Enter on it restarts it with that.", "Saved.")
		if s.running() {
			a.restartRun(s)
		}
	})
}

// openAddRun asks for a command and the folder, under e's, that it runs in.
func (a *app) openAddRun(e *runEnv) {
	command, folder := "", "."
	a.openRunForm("+ Add command", "Add", e, &command, &folder, func(typed, dir string) { a.addRun(e, typed, dir) })
}

// openRunForm asks for a command and its folder, which has to be in e's, and gives them to done.
func (a *app) openRunForm(title, verb string, e *runEnv, command, folder *string, done func(command, dir string)) {
	submit := func() {
		typed := strings.TrimSpace(*command)
		if typed == "" {
			a.message = "Write the command to run."
			return
		}
		path := *folder
		if !filepath.IsAbs(path) {
			path = filepath.Join(e.dir, path)
		}
		rel, err := filepath.Rel(e.dir, path)
		if info, statErr := os.Stat(path); err != nil || statErr != nil || !info.IsDir() || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			a.message = *folder + " isn't a folder in " + filepath.Base(e.dir) + "."
			return
		}
		a.closeModal(false)
		done(typed, either(rel == ".", "", filepath.ToSlash(rel)))
	}
	a.openModal(&modal{title: title, hint: "Enter " + strings.ToLower(verb) + "   Tab next field   Esc cancel", width: 72, submit: submit, build: func() []modalRow {
		return []modalRow{
			{label: "Command", input: command},
			{label: "Folder ", input: folder},
			{label: "▸ Browse for a folder…", run: func() {
				a.openFolderBrowser("Folder it runs in", "Run it here", e.dir, func(path string) {
					if rel, err := filepath.Rel(e.dir, path); err == nil {
						*folder = rel
					}
				})
			}},
			{label: "✓ " + verb, run: submit},
		}
	}})
}

// showRun opens the page on a service.
func (a *app) showRun(s *service) {
	if a.page != a.runs {
		a.detectRuns(a.runEnv(a.dirPath()))
	}
	a.openPage(a.runs)
	a.runs.choose(runRow{kind: rowService, s: s})
}

// projectDirs are the project's folders, this one first.
func (a *app) projectDirs() []string {
	dirs := []string{a.dirPath()}
	for _, dir := range a.projects[a.project].Dirs {
		if dir != dirs[0] {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

// findRun looks for a service by name: in this folder, the project's others, then anywhere. Last, in
// what was found here, where "dev" also means web's "web:dev", if that's the only one.
func (a *app) findRun(name string) *service {
	named := func(s *service) bool { return strings.EqualFold(s.Name, name) }
	dirs := a.projectDirs()
	for _, dir := range dirs {
		e := a.runEnv(dir)
		if i := slices.IndexFunc(e.services, named); i >= 0 {
			return e.services[i]
		}
	}
	found := a.runEnv(dirs[0]).found
	if i := slices.IndexFunc(found, named); i >= 0 {
		return found[i]
	}
	all := a.runs.all()
	if i := slices.IndexFunc(all, func(s *service) bool { return named(s) && s.running() }); i >= 0 {
		return all[i]
	}
	var last []*service
	for _, s := range found {
		if strings.HasSuffix(strings.ToLower(s.Name), ":"+strings.ToLower(name)) {
			last = append(last, s)
		}
	}
	if len(last) == 1 {
		return last[0]
	}
	return nil
}

// rememberAndRun runs a command the user gave, as a service of the folder's environment.
func (a *app) rememberAndRun(dir, command string) {
	e := a.runEnv(dir)
	i := slices.IndexFunc(e.services, func(s *service) bool { return s.Command == command && s.Dir == "" })
	if i < 0 {
		name := run.Unique(e.list(), run.NameFor(command))
		i = len(e.services)
		a.keepRun(e, a.runs.newService(dir, run.Service{Name: name, Command: command, On: true}, false))
	}
	a.startRun(e.services[i])
	a.showRun(e.services[i])
}

func (a *app) playStop(name string) {
	if name != "" {
		s := a.findRun(name)
		if s == nil || !s.running() {
			a.message = name + " isn't running."
			return
		}
		a.stopRun(s)
		a.message = "Stopping " + s.Name + "."
		return
	}
	dirs := a.projectDirs()
	here := a.runs.runningIn(dirs)
	for _, s := range here {
		if !s.stopping {
			a.stopRun(s)
		}
	}
	elsewhere := len(a.runs.runningIn(nil)) - len(here)
	a.message = either(len(here) == 0, "Nothing is running in this project.", "Stopping "+a.runs.names(dirs)+".")
	if elsewhere > 0 {
		a.message += fmt.Sprintf(" %d more in other projects.", elsewhere)
	}
}

func (a *app) playRestart(name string) {
	if name != "" {
		s := a.findRun(name)
		if s == nil {
			a.message = "Nothing here is called " + name + "."
			return
		}
		a.confirmRun(s, func() {
			a.restartRun(s)
			a.message = "Restarting " + s.Name + "."
		})
		return
	}
	n := 0
	for _, s := range a.runs.all() {
		state, _ := s.state()
		if slices.Contains(a.projectDirs(), s.home) && (s.running() || state == runFailed) {
			a.restartRun(s)
			n++
		}
	}
	a.message = either(n == 0, "Nothing is running in this project.", fmt.Sprintf("Restarting %d.", n))
}

// playAll starts everything ticked in the project's folders. A folder that's new to Run isn't started
// without its list being shown, which is this one's first.
func (a *app) playAll() {
	e := a.runEnv(a.dirPath())
	if e.isNew() {
		a.openRun()
		return
	}
	for _, dir := range a.projectDirs() {
		if e := a.runEnv(dir); !e.isNew() {
			a.startEnv(e, true)
		}
	}
	a.openPage(a.runs)
}

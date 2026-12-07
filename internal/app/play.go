package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Juan17la/lazycode/internal/run"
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

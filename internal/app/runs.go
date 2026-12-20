package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Juan17la/lazycode/internal/run"
	"github.com/Juan17la/lazycode/internal/term"
	"github.com/gdamore/tcell/v2"
)

// Run: the folder's development environment. Each service is a command in a terminal of its own,
// outside the panes: closing the page leaves them running, and quitting stops them.

const (
	// runScrollback is less than a tab's: there are several at once, and the log has the rest as text.
	runScrollback = 300
	// stopGrace is how long a service has to stop once interrupted, and composeGrace one that stops containers.
	stopGrace    = 5 * time.Second
	composeGrace = 15 * time.Second
	// startingFor is how long a service that has printed nothing is taken to be starting.
	startingFor = 3 * time.Second
	// shownLately is how recently the page was drawn for output to be worth drawing again. While it's
	// open that's at least once a second.
	shownLately = 2 * time.Second
)

// service is a command of a folder's environment, and its terminal once it has run.
type service struct {
	run.Service
	home     string   // The folder it's remembered for.
	saved    bool     // Remembered: the user has seen what it runs. Otherwise only found in the project's files.
	it       *tabItem // Nil until it has started.
	log      *run.Log
	started  time.Time
	fault    string // Why it couldn't start.
	stopping bool
	again    bool // Starts again once it has stopped.
	held     bool // Stopped by hand, so Run leaves it alone while the rest runs.
	colour   string
}

type runState int

const (
	runStopped runState = iota
	runStarting
	runRunning
	runStopping
	runEnded  // By itself, with no error.
	runFailed // Or it couldn't start.
)

// running reports whether its command is.
func (s *service) running() bool {
	if s.it == nil {
		return false
	}
	done, _ := s.it.term.Exited()
	return !done
}

func (s *service) state() (state runState, code int) {
	switch {
	case s.stopping:
		return runStopping, 0
	case s.running() && s.log.Empty() && time.Since(s.started) < startingFor:
		return runStarting, 0
	case s.running():
		return runRunning, 0
	case s.held:
		return runStopped, 0
	case s.fault != "":
		return runFailed, 0
	case s.it == nil:
		return runStopped, 0
	}
	_, code = s.it.term.Exited()
	return pick(code == 0, runEnded, runFailed), code
}

// path is the folder it runs in.
func (s *service) path() string { return filepath.Join(s.home, filepath.FromSlash(s.Dir)) }

// where is what it runs and where, in one line.
func (s *service) where() string {
	return s.Command + either(s.Dir == "", "", "   in "+s.Dir+"/")
}

// runEnv is a folder's services: those remembered, which is nothing until Run is first used there, and
// what its files offer besides.
type runEnv struct {
	dir      string
	services []*service
	found    []*service
	more     bool // What else was found is listed.
}

// isNew reports whether nothing is remembered here yet, so that what's ticked is only a suggestion.
func (e *runEnv) isNew() bool { return len(e.services) == 0 }

func (e *runEnv) list() []run.Service {
	var out []run.Service
	for _, s := range e.services {
		out = append(out, s.Service)
	}
	return out
}

// runPage is the Run page, and everything it runs (D-27).
type runPage struct {
	envs    map[string]*runEnv
	at      runRow // What's selected.
	index   int    // And where it was, for when it goes.
	grid    bool
	focused bool // Keys go to the selected service.
	filter  string
	back    int // How far the logs are scrolled up.
	textTop int // And the first line shown of text that starts at its top.
	width   int // Of the terminals when last drawn, for the next one to start with.
	height  int
	colours int          // How many have been given out.
	drawn   atomic.Int64 // When the page was last drawn, in Unix nanoseconds.
	jobs    sync.WaitGroup
	browse  func(url string) error // Replaced by tests.
}

func newRunPage() *runPage {
	return &runPage{envs: map[string]*runEnv{}, browse: run.Browse, at: runRow{kind: rowAll}}
}

// env is a folder's environment, read from directories.toml the first time.
func (a *app) runEnv(dir string) *runEnv {
	p := a.runs
	if e := p.envs[dir]; e != nil {
		return e
	}
	e := &runEnv{dir: dir}
	p.envs[dir] = e
	saved, err := a.playSaved.Services(dir)
	if err != nil {
		a.message = err.Error()
	}
	for _, s := range saved {
		e.services = append(e.services, p.newService(dir, s, true))
	}
	return e
}

func (p *runPage) newService(dir string, s run.Service, saved bool) *service {
	out := &service{Service: s, home: dir, saved: saved}
	if saved {
		p.colour(out)
	}
	return out
}

func (p *runPage) colour(s *service) {
	colours := []string{"cyan", "yellow", "purple", "green", "orange", "blue"}
	s.colour = colours[p.colours%len(colours)]
	p.colours++
}

// detect looks again at what a folder's files offer, keeping what was ticked or written here.
func (a *app) detectRuns(e *runEnv) {
	old := e.found
	e.found = nil
	for _, s := range run.Detect(e.dir) {
		same := func(o *service) bool { return o.Command == s.Command && o.Dir == s.Dir }
		if slices.ContainsFunc(e.services, same) {
			continue
		}
		if i := slices.IndexFunc(old, same); i >= 0 {
			e.found = append(e.found, old[i])
			continue
		}
		e.found = append(e.found, a.runs.newService(e.dir, s, false))
	}
	for _, s := range old {
		if s.Kind == "" && !slices.Contains(e.found, s) {
			e.found = append(e.found, s)
		}
	}
}

// saveRuns remembers a folder's services.
func (a *app) saveRuns(e *runEnv) {
	if err := a.playSaved.SetServices(e.dir, e.list()); err != nil {
		a.message = "That won't be remembered: " + err.Error()
	}
}

// keepRun moves what was found to the folder's own services.
func (a *app) keepRun(e *runEnv, found ...*service) {
	for _, s := range found {
		if s.saved {
			continue
		}
		e.found = slices.DeleteFunc(e.found, func(o *service) bool { return o == s })
		s.Name = run.Unique(e.list(), s.Name)
		s.saved = true
		a.runs.colour(s)
		e.services = append(e.services, s)
	}
	a.saveRuns(e)
}

// all is every remembered service, of every folder that has been looked at.
func (p *runPage) all() []*service {
	var out []*service
	for _, e := range p.envs {
		out = append(out, e.services...)
	}
	return out
}

// runningIn is what's running in some folders, or anywhere with nil.
func (p *runPage) runningIn(dirs []string) []*service {
	return slices.DeleteFunc(p.all(), func(s *service) bool {
		return !s.running() || dirs != nil && !slices.Contains(dirs, s.home)
	})
}

func (p *runPage) namesIn(dirs []string) []string {
	var out []string
	for _, s := range p.runningIn(dirs) {
		out = append(out, s.Name)
	}
	slices.Sort(out)
	return out
}

func (p *runPage) names(dirs []string) string { return strings.Join(p.namesIn(dirs), ", ") }

// count is how many run, and how many ended badly and haven't been seen to.
func (p *runPage) count() (running, failed int) {
	for _, s := range p.all() {
		switch state, _ := s.state(); {
		case s.running():
			running++
		case state == runFailed:
			failed++
		}
	}
	return running, failed
}

// Starting and stopping.

// startRun starts a service, unless it's running. Only a remembered one: see confirmRun.
func (a *app) startRun(s *service) {
	p := a.runs
	if s.stopping { // Once it has.
		s.again = true
		return
	}
	if s.running() {
		return
	}
	s.held, s.again, s.fault = false, false, ""
	if info, err := os.Stat(s.path()); err != nil || !info.IsDir() {
		s.fault = "Its folder is missing: " + s.path()
		return
	}
	w, h := p.width, p.height
	if w < 2 || h < 2 {
		w, h = a.screen.Size()
		w, h = max(20, w-32), max(5, h-8)
	}
	log := &run.Log{}
	t, err := term.StartTee(s.path(), run.Shell(s.Command), w, h, func() {
		if time.Since(time.Unix(0, p.drawn.Load())) < shownLately {
			a.requestRedraw()
		}
	}, func(b []byte) { log.Write(b) }) //nolint:errcheck // It never fails.
	if err != nil {
		s.fault = err.Error()
		return
	}
	t.SetScrollback(min(a.cfg.Terminal.Scrollback, runScrollback))
	t.Name = s.Name
	if old := s.it; old != nil { // It has ended, and only its screen is left.
		p.jobs.Go(func() { old.term.Stop(0) })
	}
	s.it, s.log, s.started = &tabItem{term: t, w: w, h: h}, log, time.Now()
}

// stopRun stops a service and everything it started, in the background. Asked twice, it doesn't wait.
func (a *app) stopRun(s *service) {
	s.held = true
	switch {
	case s.stopping:
		s.again = false
		s.it.term.Force()
		return
	case !s.running():
		s.fault = ""
		return
	}
	s.stopping = true
	t, grace := s.it.term, graceFor(s.Command) // Read here: the command can be edited while it stops.
	a.runs.jobs.Go(func() {
		t.Stop(grace)
		a.post(func() {
			s.stopping = false
			if s.again {
				a.startRun(s)
			}
		})
	})
}

func graceFor(command string) time.Duration {
	return pick(strings.Contains(command, "docker") || strings.Contains(command, "compose") || strings.Contains(command, "podman"), composeGrace, stopGrace)
}

func (a *app) restartRun(s *service) {
	if !s.running() && !s.stopping {
		a.startRun(s)
		return
	}
	if !s.stopping {
		a.stopRun(s)
	}
	s.again = true
}

// stopRuns stops everything, as LazyCode quits, and waits for it. Each service's own limit bounds that.
func (a *app) stopRuns() {
	p := a.runs
	names := p.names(nil)
	for _, s := range p.all() {
		if s.it != nil {
			t, grace := s.it.term, graceFor(s.Command)
			p.jobs.Go(func() { t.Stop(grace) })
		}
	}
	if names != "" { // It can take some seconds, and nothing else would say why.
		w, h := a.screen.Size()
		for x := range w {
			a.screen.SetContent(x, h-1, ' ', nil, a.th.primary)
		}
		a.put(1, h-1, w, "Stopping "+names+"…", a.th.accent)
		a.screen.Show()
	}
	p.jobs.Wait()
}

// closeRuns stops what runs in folders that are being closed, and forgets it here: what's remembered
// is read again if they're opened again.
func (a *app) closeRuns(dirs []string) {
	for _, dir := range dirs {
		if e := a.runs.envs[dir]; e != nil {
			for _, s := range e.services {
				a.dropRun(s)
			}
			delete(a.runs.envs, dir)
		}
	}
}

// dropRun stops a service that's no longer listed, and frees its terminal.
func (a *app) dropRun(s *service) {
	if s.it != nil {
		s.again = false
		t, grace := s.it.term, graceFor(s.Command)
		a.runs.jobs.Go(func() { t.Stop(grace) })
	}
}

// removeRun takes a service out of its folder, whether it's running or not.
func (a *app) removeRun(s *service) {
	e := a.runEnv(s.home)
	remove := func() {
		a.dropRun(s)
		e.services = slices.DeleteFunc(e.services, func(o *service) bool { return o == s })
		a.saveRuns(e)
		a.detectRuns(e) // If it came from the project's files, it's offered again.
	}
	if !s.running() {
		remove()
		return
	}
	a.ask(s.Name+" is running, and removing it stops it.", choice{'r', "Remove", remove}, choice{'k', "Keep", func() {}})
}

// confirmRun runs do if the user has seen what s runs: it's remembered, or they say so now. A command
// found in a folder's files never runs otherwise.
func (a *app) confirmRun(s *service, do func()) {
	if s.saved {
		do()
		return
	}
	a.ask(fmt.Sprintf("This folder's %s would run: %s", pick(s.Kind == "", "command", s.Kind), s.where()),
		choice{'r', "Run", func() {
			s.On = s.On || a.runEnv(s.home).isNew()
			a.keepRun(a.runEnv(s.home), s)
			do()
		}},
		choice{'c', "Cancel", func() {}})
}

// startEnv starts what's ticked in a folder, remembering it if it wasn't. The page shows what that is
// the first time. With all, it also starts what was stopped by hand.
func (a *app) startEnv(e *runEnv, all bool) {
	if e.isNew() {
		ticked := slices.DeleteFunc(slices.Clone(e.found), func(s *service) bool { return !s.On })
		if len(ticked) == 0 {
			a.message = either(len(e.found) == 0, "Nothing to run here yet. n adds a command.", "Nothing's ticked. Space ticks a command.")
			return
		}
		a.keepRun(e, ticked...)
	}
	// What was stopped by hand stays that way while the rest runs, and starts with it otherwise.
	all = all || !slices.ContainsFunc(e.services, func(s *service) bool { return s.On && s.running() })
	for _, s := range e.services {
		if s.On && (all || !s.held) {
			a.startRun(s)
		}
	}
}

// runButton is Run on the menu bar: what's running, if anything is. It's short if there isn't room.
func (a *app) runButton(w, room int) (label string, style tcell.Style) {
	running, failed := a.runs.count()
	long := w >= minWidthForModeName
	var parts []string
	if running > 0 {
		parts = append(parts, fmt.Sprintf("■ %d", running)+either(long, " running", ""))
	}
	if failed > 0 {
		parts = append(parts, fmt.Sprintf("✗ %d", failed)+either(long, " failed", ""))
	}
	switch {
	case failed > 0:
		style = a.th.err
	case running > 0:
		style = a.th.success
	default:
		return either(room >= len("> Run "), "▶ Run ", "▶ "), a.th.icon["green"]
	}
	return strings.Join(parts, " ") + " ", style
}

// uptime is a duration as it reads short.
func uptime(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
}

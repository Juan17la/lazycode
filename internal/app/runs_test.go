package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Juan17la/lazycode/internal/project"
	"github.com/gdamore/tcell/v2"
)

// runUI starts LazyCode where the commands can be sh's, in a window of this size, with files that can
// be in subfolders. The app is for what only its state shows: read it with onUI.
func runUI(t *testing.T, w, h int, files map[string]string) (*ui, *app) {
	t.Helper()
	if os.PathSeparator == '\\' {
		t.Skip("the commands here are for sh")
	}
	dir := workDir(t, nil)
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root := filepath.Dir(dir)
	for _, name := range []string{"HOME", "USERPROFILE"} {
		t.Setenv(name, root)
	}
	for _, name := range []string{"XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(name, filepath.Join(root, "config"))
	}
	for _, name := range []string{"XDG_CACHE_HOME", "LocalAppData"} {
		t.Setenv(name, filepath.Join(root, "cache"))
	}
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("DISPLAY", "")
	var state *app
	u := launchTweaked(t, dir, func(a *app) { state = a })
	u.screen.SetSize(w, h)
	u.post(tcell.NewEventResize(w, h))
	u.until(func() bool { return len(strings.Split(u.text(), "\n")) == h+1 })
	return u, state
}

// onUI runs f where the state can be read.
func (u *ui) onUI(a *app, f func()) {
	done := make(chan struct{})
	a.post(func() { f(); close(done) })
	<-done
}

const loops = "web: echo web-up on http://localhost:5173/; while :; do echo web-line; sleep 0.2; done\n" +
	"api: echo $$ >api.pid; echo api-up; sleep 100 & echo $! >child.pid; wait\n"

func (u *ui) waitPid(name string) int {
	u.t.Helper()
	pid := 0
	u.until(func() bool {
		data, _ := os.ReadFile(filepath.Join(u.dir, name))
		pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		return pid > 0 && strings.HasSuffix(string(data), "\n")
	})
	return pid
}

// The first time, what would run is shown, and it takes Enter. After that it takes one key.
func TestRunAsksOnceThenStarts(t *testing.T) {
	u, _ := runUI(t, 120, 30, map[string]string{"Procfile.dev": loops})
	u.wait("▶ Run")
	u.run("play")
	u.wait("Enter runs what's ticked")
	u.wait("☑ web")
	u.wait("echo web-up on http://localhost:5173/; while :; do echo web-line;") // In full.
	time.Sleep(300 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(u.dir, "api.pid")); err == nil {
		t.Fatal("ran before being confirmed")
	}
	u.key(tcell.KeyEnter)
	u.wait("2 running")
	pid := u.waitPid("api.pid")
	u.wait("■ 2 running")
	u.key(tcell.KeyHome) // All logs, each line after its service's name.
	u.wait("web │ web-line")
	u.wait("api │ api-up")
	u.wait(":5173")

	// Closing the page leaves them running.
	u.key(tcell.KeyEsc)
	u.wait("Files")
	u.wait("■ 2 running")

	// Quitting says what it stops, and stops it all.
	u.run("q")
	u.wait("2 running, which quitting stops: api, web.")
	child := u.waitPid("child.pid")
	u.press("q")
	u.quit()
	if !processGone(pid) || !processGone(child) {
		t.Fatal("left running")
	}

	// Remembered: it starts at once.
	later := launch(t, u.dir)
	later.run("play")
	later.wait("■ 2")
}

func TestRunUntickedStaysOut(t *testing.T) {
	u, _ := runUI(t, 120, 30, map[string]string{"Procfile.dev": loops})
	u.run("play")
	u.wait("☑ web")
	u.clickOn("☑ web") // Its box, in the list.
	u.wait("☐ web")
	u.key(tcell.KeyEnter)
	u.wait("1 running")
	u.waitPid("api.pid")
	u.wait("1 more found")
	// Starting the other asks first, as it hasn't been seen to.
	u.run("play web")
	u.wait("would run: echo web-up")
	u.press("c")
	u.waitGone("would run:")
	u.run("play web")
	u.wait("would run:")
	u.press("r")
	u.wait("2 running")
}

func TestRunStopAndRestart(t *testing.T) {
	u, a := runUI(t, 120, 30, map[string]string{"Procfile.dev": loops})
	u.run("play")
	u.wait("☑ web")
	u.key(tcell.KeyEnter)
	u.wait("2 running")
	pid, child := u.waitPid("api.pid"), u.waitPid("child.pid")
	u.run("play stop api")
	u.wait("1 running")
	if !processGone(pid) || !processGone(child) {
		t.Fatal("stopping left a process")
	}
	u.wait("stopped")
	u.alt('r') // The Run window: Run all starts what was stopped by hand too.
	u.wait("[r Run all]")
	u.press("r")
	u.wait("2 running")
	u.key(tcell.KeyEsc)
	u.waitGone("[r Run all]")
	u.run("play api") // Already running: nothing more starts.
	u.wait("2 running")
	var first time.Time
	u.onUI(a, func() { first = a.findRun("web").started })
	u.run("play restart web")
	u.until(func() bool {
		again := false
		u.onUI(a, func() { s := a.findRun("web"); again = s.running() && s.started.After(first) })
		return again
	})
	u.run("play stop")
	u.waitGone("running")
	u.wait("▶ Run")
	u.alt('r')
	u.press("r") // Run all.
	u.wait("2 running")
	u.key(tcell.KeyEsc)
	u.waitGone("[r Run all]")
	u.press("X")
	u.wait("▶ Run")
	u.press("a")
	u.wait("2 running")
	u.run("play stop nothing")
	u.wait("nothing isn't running.")
}

func TestRunFailuresShow(t *testing.T) {
	u, a := runUI(t, 120, 30, nil)
	u.run("play echo broke; exit 3")
	u.wait("exited 3")
	u.wait("✗ 1 failed")
	u.wait("broke")
	u.key(tcell.KeyEsc)
	u.wait("✗ 1 failed") // On the button.
	u.run("play")        // Runs again, and doesn't by itself.
	u.wait("exited 3")
	u.press("x") // Seen to.
	u.waitGone("1 failed")
	u.press("e")
	u.wait("Command for echo:")
	for range len("echo broke; exit 3") {
		u.key(tcell.KeyBackspace)
	}
	u.sendLine("cat")
	u.wait("Enter starts it")
	u.key(tcell.KeyEnter)
	u.wait("1 running")

	// Keys go to it, the page's own included, and Ctrl+Space gives them back.
	u.key(tcell.KeyEnter)
	u.wait("Keys go to the command")
	u.sendLine("x:qaX")
	u.waitCount("x:qaX", 2)
	u.mod(tcell.KeyCtrlSpace, tcell.ModCtrl)
	u.waitGone("Keys go to the command")

	// A drag in its terminal copies.
	x, y := u.find("x:qaX")
	u.drag(x, y, x+4, y)
	u.wait("Copied.")
	u.until(func() bool {
		text := ""
		u.onUI(a, func() { text = a.register })
		return text == "x:qaX"
	})
	u.key(tcell.KeyCtrlBackslash)

	// It ends while being typed in: the rest of what's typed does nothing.
	u.key(tcell.KeyEnter)
	u.wait("Keys go to the command")
	u.key(tcell.KeyCtrlD)
	u.wait("exited 0")
	u.press("nx")
	u.key(tcell.KeyEsc)
	u.waitGone("Keys go to the command")
	u.wait("exited 0")

	u.key(tcell.KeyDelete)
	u.waitGone("exited 0")
	var saved int
	u.onUI(a, func() { list, _ := a.playSaved.Services(u.dir); saved = len(list) })
	if saved != 0 {
		t.Fatalf("%d still remembered", saved)
	}
}

func TestRunURLIsCopiedAndOpened(t *testing.T) {
	u, a := runUI(t, 120, 30, map[string]string{"Procfile.dev": "web: echo Local: http://localhost:5173/; sleep 60\n"})
	var opened string
	u.onUI(a, func() {
		a.runs.browse = func(url string) error { opened = url; return nil }
	})
	u.run("play")
	u.wait("☑ web")
	u.key(tcell.KeyEnter)
	u.wait("1 running")
	u.wait(" :5173 ")
	u.key(tcell.KeyEnd)
	u.press("o")
	u.wait("Opened and copied http://localhost:5173")
	u.onUI(a, func() {
		if opened != "http://localhost:5173" || a.register != opened {
			t.Errorf("opened %q, copied %q", opened, a.register)
		}
		opened, a.register = "", ""
		a.runs.browse = func(string) error { return os.ErrNotExist }
	})
	u.clickOn("http://localhost:5173 ") // In the heading.
	u.wait("Copied http://localhost:5173")
}

func TestRunGridAndFilter(t *testing.T) {
	var procfile strings.Builder
	for i := range 5 {
		fmt.Fprintf(&procfile, "s%d: echo hello-%d; echo other; sleep 60\n", i, i)
	}
	u, _ := runUI(t, 130, 34, map[string]string{"Procfile.dev": procfile.String()})
	u.run("play")
	u.wait("☑ s0")
	u.key(tcell.KeyEnter)
	u.wait("5 running")
	u.key(tcell.KeyHome)
	u.wait("s4 │ hello-4")
	u.press("g")
	u.wait("hello-0")
	u.wait("hello-3")
	u.waitCount("s4  ", 1) // Four at a time: this is its row of the list.
	u.key(tcell.KeyEnd)
	u.wait("● s4  running")
	u.key(tcell.KeyEsc)
	u.key(tcell.KeyHome)
	u.wait("All logs")
	u.press("/")
	u.sendLine("HELLO")
	u.waitGone("│ other")
	u.wait("s2 │ hello-2")
	u.key(tcell.KeyEsc)
	u.wait("│ other")
	u.press("c")
	u.waitGone("│ other")
}

func TestRunMergedLinesArePlain(t *testing.T) {
	u, _ := runUI(t, 120, 30, map[string]string{"Procfile.dev": `a: printf '\033[31mred\033[0m \033]0;title\007done\n'; sleep 60` + "\n"})
	u.run("play")
	u.wait("☑ a")
	u.key(tcell.KeyEnter)
	u.wait("1 running")
	u.key(tcell.KeyHome)
	u.wait("a │ red done")
}

// At 80x24 the list is above the terminal, and everything's there.
func TestRunAt80x24(t *testing.T) {
	u, _ := runUI(t, 80, 24, map[string]string{"Procfile.dev": loops, "Makefile": "lint:\n\techo lint\n"})
	u.wait("▶ Run")
	u.run("play")
	u.wait("☑ web")
	u.wait("Enter runs:")
	u.clickOn("▶ Start") // Or its button.
	u.wait("■ 2")
	u.wait("All logs")
	u.key(tcell.KeyHome)
	u.wait("web │ web-line")
	u.key(tcell.KeyDown)
	u.wait("web-up on http://localhost:5173/")
	u.wait("■")
	u.key(tcell.KeyEnter)
	u.wait("Ctrl+Space back to the list")
	u.waitGone("All logs") // The terminal has the room while it's typed in.
	u.key(tcell.KeyCtrlBackslash)
	u.press("g")
	u.wait("api-up")
	for _, line := range strings.Split(u.text(), "\n") {
		if n := len([]rune(line)); n > 80 {
			t.Fatalf("%d wide: %q", n, line)
		}
	}
}

func TestRunMenuAndMouse(t *testing.T) {
	u, _ := runUI(t, 120, 30, map[string]string{"Procfile.dev": loops})
	u.clickOn("▶ Run")
	u.wait("☑ web")
	u.clickOn("[r Run all]") // In the window the button opens, which stays open.
	u.wait("■ 2 running")
	u.wait("Output · ")
	u.clickOn("☑ api") // A click on a running command stops it, and another starts it.
	u.wait("■ 1 running")
	u.clickOn("☑ api")
	u.wait("■ 2 running")
	u.clickOn("[l Logs]") // All the output, on the page.
	u.clickOn("● api")
	u.wait("api-up")
	u.clickOn("■ Stop x")
	u.wait("■ 1 running")
	u.clickOn("▶ Start s")
	u.wait("■ 2 running")
	u.clickOn("× Close")
	u.wait("Files")
	u.clickOn("■ 2 running") // The menu bar's, which opens the window.
	u.clickOn("[s Stop all]")
	u.waitGone("running") // Not on the menu bar, nor beside either command.
	u.waitCount("○ ☑ ", 2)
}

// A folder that isn't here any more doesn't start, and says so.
func TestRunFolderMissing(t *testing.T) {
	u, _ := runUI(t, 120, 30, map[string]string{"web/Procfile": "web: sleep 60\n"})
	u.run("play")
	u.wait("☑ web")
	u.key(tcell.KeyEnter)
	u.wait("1 running")
	u.run("play stop")
	u.wait("stopped")
	if err := os.RemoveAll(filepath.Join(u.dir, "web")); err != nil {
		t.Fatal(err)
	}
	u.alt('r')
	u.press("r")
	u.wait("couldn't start")
}

// A file that can't be read is said, and kept as it is.
func TestRunBrokenFile(t *testing.T) {
	u, a := runUI(t, 120, 30, map[string]string{"Procfile.dev": "web: sleep 60\n"})
	path := settingsFile(t, "directories.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[[broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	u.run("play")
	u.wait("directories.toml:")
	u.wait("☑ web")
	u.key(tcell.KeyEnter)
	u.wait("That won't be remembered")
	u.wait("1 running")
	if data, _ := os.ReadFile(path); string(data) != "[[broken" {
		t.Fatalf("replaced: %s", data)
	}
	u.onUI(a, func() {
		if n := len(a.sessions.entries); n != 0 {
			t.Errorf("listed as %d sessions", n)
		}
		for _, p := range a.dir().panes() {
			if len(p.tabs) > 0 {
				t.Error("in a pane")
			}
		}
	})
}

// What was remembered before there were services is the environment's one.
func TestRunOldPlayCommand(t *testing.T) {
	u, _ := runUI(t, 120, 30, map[string]string{"Procfile.dev": "web: sleep 60\n"})
	path := settingsFile(t, "directories.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, fmt.Appendf(nil, "[[directory]]\npath = %q\nplay = \"echo old-one; sleep 60\"\n", u.dir), 0o644); err != nil {
		t.Fatal(err)
	}
	u.run("play")
	u.wait("1 running")
	u.wait("1 more found")
	u.key(tcell.KeyHome)
	u.wait("echo │ old-one")
}

// Another project's services stay in sight, and stop when it closes.
func TestRunAcrossProjects(t *testing.T) {
	if os.PathSeparator == '\\' {
		t.Skip("the command here is for sh")
	}
	one := workDir(t, nil)
	two := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(filepath.Dir(one), "config"))
	t.Setenv("HOME", filepath.Dir(one))
	u := launchWith(t, one, []project.Project{{Name: "first", Dirs: []string{one}}, {Name: "second", Dirs: []string{two}}})
	u.run("play echo up; echo $$ >server.pid; sleep 100")
	pid := u.waitPid("server.pid")
	u.wait("● echo")
	u.run("project")
	u.wait("second")
	u.press("second")
	u.key(tcell.KeyEnter)
	u.wait("second ›")
	u.wait("■ 1") // Still counted, and listed.
	u.run("play")
	u.wait("Command to run here:")
	u.key(tcell.KeyEsc)
	u.wait("● echo")
	u.run("play stop")
	u.wait("Nothing is running in this project. 1 more in other projects.")
	u.run("play stop echo") // By name, wherever it is.
	u.until(func() bool { return processGone(pid) })
	u.alt('p')
	u.press("first")
	u.key(tcell.KeyEnter)
	u.wait("first ›")
	u.run("play")
	u.wait("● echo")
	pid2 := 0
	u.until(func() bool { pid2 = u.waitPid("server.pid"); return pid2 != pid })
	u.run("project close")
	u.wait("Closing first stops: echo.")
	u.press("c")
	u.wait("Closed first.")
	u.until(func() bool { return processGone(pid2) && processGone(pid) })
	u.waitGone("■ 1")
}

// The Run button opens a small window: commands are added with the folder each runs in, and Run starts them together.
func TestRunWindowAddsAndRunsTogether(t *testing.T) {
	u, a := runUI(t, 120, 30, map[string]string{"api/keep": "", "web/keep": ""})
	u.clickOn("▶ Run")
	u.wait("Nothing to run here yet.")
	add := func(command, folder string) {
		u.press("a")
		u.wait("+ Add command")
		u.press(command)
		u.key(tcell.KeyTab)
		u.key(tcell.KeyBackspace) // The folder starts as ".".
		u.press(folder)
		u.key(tcell.KeyEnter)
		u.wait("in " + folder + "/")
	}
	add("pwd >where.txt; sleep 60", "web")
	add("pwd >where.txt; sleep 60", "api")
	u.press("r")
	u.wait("■ 2 running")
	u.waitFile("web/where.txt", filepath.Join(u.dir, "web")+"\n")
	u.waitFile("api/where.txt", filepath.Join(u.dir, "api")+"\n")
	u.onUI(a, func() {
		if list, _ := a.playSaved.Services(u.dir); len(list) != 2 || list[0].Dir != "web" || list[1].Dir != "api" {
			t.Errorf("remembered %+v", list)
		}
	})
}

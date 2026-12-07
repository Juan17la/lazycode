package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Juan17la/lazycode/internal/git"
	"github.com/Juan17la/lazycode/internal/github"
	"github.com/Juan17la/lazycode/internal/keymap"
	"github.com/Juan17la/lazycode/internal/session"
	"github.com/Juan17la/lazycode/internal/term"
	"github.com/gdamore/tcell/v2"
)

// Parallel agents (doc 17, O5): a thread can have its own worktree, a new branch in a folder next to
// the repository's, so several agents work on one repository at once. From the ◆ menu a thread commits,
// merges its branch back, or opens a pull request. Each thread can have a terminal in a drawer, in its
// own folder. Notifications were there already (doc 10).

// home is the folder a thread is listed under: the one its worktree was made from, or its own.
func (e *sessionEntry) home() string { return either(e.Base == "", e.Dir, e.Base) }

// thread is the thread shown in Orchestrator, or nil with a message.
func (a *app) thread() *sessionEntry {
	if e := a.sessions.cur; a.aiMode && e != nil {
		return e
	}
	a.message = "Open a thread in Orchestrator first."
	return nil
}

// Worktrees.

// chooseWorktreeTool asks which tool to start in a new worktree of the active folder's repository.
func (a *app) chooseWorktreeTool() {
	dir := a.dirPath()
	tools := a.tools()
	if len(tools) == 0 {
		a.message = "No AI tools found on this machine: install Claude Code, Codex, OpenCode or Gemini CLI, or add one in the config."
		return
	}
	s := &switcher{title: "Start in a new worktree"}
	for _, h := range tools {
		s.labels = append(s.labels, h.Name)
	}
	s.pick = func(i int) { a.askBranch(tools[i], dir) }
	a.switcher = s
}

// slug makes a name fit for a branch.
func slug(name string) string {
	return strings.Trim(strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			return r
		case r >= 'A' && r <= 'Z':
			return r + 'a' - 'A'
		}
		return '-'
	}, name), "-")
}

// worktreePath is where a branch's worktree goes: next to the repository, in <repo>.worktrees.
func worktreePath(root, branch string) string {
	return filepath.Join(filepath.Dir(root), filepath.Base(root)+".worktrees", strings.ReplaceAll(branch, "/", "-"))
}

// askBranch asks for the new branch's name, makes the worktree, and starts the tool in it, in the same
// folder of it that dir is of the repository.
func (a *app) askBranch(h session.Harness, dir string) {
	a.ask1Line("Branch for the worktree:", "lazycode/"+slug(a.nextName(h.Name)), func(branch string) {
		a.background("Making the worktree", func(ctx context.Context) (string, error) {
			root, err := git.Root(ctx, dir)
			if err != nil {
				return "", err
			}
			rel, err := filepath.Rel(root, dir)
			if err != nil {
				return "", err
			}
			wt := worktreePath(root, branch)
			if err := git.AddWorktree(ctx, root, wt, branch); err != nil {
				return "", err
			}
			return filepath.Join(wt, rel), nil
		}, func(path string, err error) {
			if err != nil {
				a.message = "No worktree: " + shown(err.Error())
				return
			}
			a.startSessionIn(h, path, branch, dir)
			a.message = "The worktree is in " + path
		})
	})
}

// Commit, merge back, pull request.

// threadCommit commits everything changed in the thread's repository, with a message asked for.
func (a *app) threadCommit() {
	e := a.thread()
	if e == nil {
		return
	}
	a.ask1Line("Commit everything changed in "+filepath.Base(e.Dir)+", with the message:", "", func(msg string) {
		a.background("Committing", func(ctx context.Context) (string, error) {
			root, err := git.Root(ctx, e.Dir)
			if err != nil {
				return "", err
			}
			if err := git.Stage(ctx, root, "."); err != nil {
				return "", err
			}
			return git.Commit(ctx, root, msg)
		}, func(out string, err error) {
			a.message = outcome(err, "Committed. "+oneLine(out), "Not committed: ")
		})
	})
}

// threadMerge merges a worktree thread's branch into the branch of the folder it was made from, once
// its changes are committed.
func (a *app) threadMerge() {
	e := a.thread()
	if e == nil {
		return
	}
	if e.Worktree == "" {
		a.message = "Only a thread in its own worktree merges back. Commit Thread is for this one."
		return
	}
	a.ask(fmt.Sprintf("Merge %s into the branch %s is on?", e.Worktree, filepath.Base(e.Base)),
		choice{'y', "Merge", func() {
			a.background("Merging", func(ctx context.Context) (string, error) {
				st, err := git.ReadStatus(ctx, e.Dir)
				if err != nil {
					return "", err
				}
				if len(st.Files) > 0 {
					return "", errors.New("the thread has changes that aren't committed. Commit them first")
				}
				root, err := git.Root(ctx, e.Base)
				if err != nil {
					return "", err
				}
				return git.Merge(ctx, root, e.Worktree)
			}, func(out string, err error) {
				a.message = outcome(err, "Merged "+e.Worktree+". "+oneLine(out), "Not merged: ")
			})
		}},
		choice{'n', "Cancel", func() {}})
}

// threadPR pushes the thread's branch to origin and opens a pull request for it with gh.
func (a *app) threadPR() {
	e := a.thread()
	if e == nil {
		return
	}
	a.ask("Push this thread's branch to origin and open a pull request on GitHub?",
		choice{'y', "Push and open", func() {
			a.background("Opening a pull request", func(ctx context.Context) (string, error) {
				st, err := git.ReadStatus(ctx, e.Dir)
				if err != nil {
					return "", err
				}
				if st.Branch == "" {
					return "", errors.New("the thread isn't on a branch")
				}
				if _, err := git.Push(ctx, st.Root, st.Branch, true); err != nil {
					return "", err
				}
				return github.CreatePR(ctx, st.Root, st.Branch)
			}, func(out string, err error) {
				a.message = outcome(err, "Pull request: "+oneLine(out), "No pull request: ")
			})
		}},
		choice{'n', "Cancel", func() {}})
}

// outcome says how an operation went: ok, or failed and the error.
func outcome(err error, ok, failed string) string {
	if err != nil {
		return failed + shown(err.Error())
	}
	return ok
}

// The terminal drawer.

// drawerFocused reports whether the shown thread's drawer has the keys.
func (a *app) drawerFocused() bool {
	e := a.sessions.cur
	return a.aiMode && a.tabFocused && a.sessions.inDrawer && e != nil && e.drawer != nil && e.drawerOn
}

// toggleDrawer is the terminal key in Orchestrator: it opens the thread's drawer, starting its shell
// the first time, gives it the keys, and hides it again. The shell keeps running while it's hidden.
func (a *app) toggleDrawer() {
	e := a.thread()
	if e == nil {
		return
	}
	s := &a.sessions
	switch {
	case e.drawer == nil:
		t, err := term.Start(e.Dir, defaultShell(), 80, 10, a.requestRedraw)
		if err != nil {
			a.message = err.Error()
			return
		}
		t.SetScrollback(a.cfg.Terminal.Scrollback)
		e.drawer, e.drawerW, e.drawerH = t, 80, 10
		e.drawerOn, s.inDrawer, a.tabFocused = true, true, true
	case !a.drawerFocused():
		e.drawerOn, s.inDrawer, a.tabFocused = true, true, true
	default:
		e.drawerOn, s.inDrawer = false, false
	}
}

// drawerKey gives the drawer's shell a key, but for the Alt+ keys that switch, as in a terminal tab.
func (a *app) drawerKey(ev *tcell.EventKey) {
	if name := keymap.Name(ev); strings.HasPrefix(name, "alt+") {
		action := a.keys.Lookup(keymap.Global, name)
		if slices.Contains(keymap.FromTerminal, action) || slices.Contains([]string{"view.terminal", "tab.previous", "tab.next"}, action) {
			a.do(action)
			return
		}
	}
	a.sessions.cur.drawer.Key(ev)
}

// closeDrawer stops a thread's shell.
func (e *sessionEntry) closeDrawer() {
	if e.drawer != nil {
		e.drawer.Close()
	}
	e.drawer, e.drawerOn = nil, false
}

// drawDrawer draws the drawer in r: a line with its name, then the shell.
func (a *app) drawDrawer(e *sessionEntry, r rect) {
	if done, _ := e.drawer.Exited(); done {
		e.closeDrawer()
		a.sessions.inDrawer = false
		return
	}
	focused := a.drawerFocused()
	a.fillBorder(rect{r.x, r.y, r.w, 1}, pick(focused, a.th.borderFocus, a.th.border))
	a.put(r.x+1, r.y, r.x+r.w, " Terminal · "+a.keyFor("view.terminal")+" hides it ", a.th.muted)
	body := rect{r.x, r.y + 1, r.w, max(1, r.h-1)}
	if e.drawerW != body.w || e.drawerH != body.h {
		e.drawer.Resize(body.w, body.h)
		e.drawerW, e.drawerH = body.w, body.h
	}
	e.drawer.Draw(a.screen, body.x, body.y, body.w, body.h)
	if x, y, visible := e.drawer.Cursor(); visible && focused && a.overlayFree() {
		a.screen.ShowCursor(body.x+x, body.y+y)
	}
	a.hits = append(a.hits, hit{area: body, click: func(int, int, tcell.ModMask) { a.tabFocused, a.sessions.inDrawer = true, true }})
}

// drawerHeight is how much of h the drawer takes, if it's shown.
func (e *sessionEntry) drawerHeight(h int) int {
	if e.drawer == nil || !e.drawerOn {
		return 0
	}
	return max(4, h*2/5)
}

// startSessionIn starts a new thread of a tool in dir. A worktree thread has its branch, and the folder
// it was made from.
func (a *app) startSessionIn(h session.Harness, dir, worktree, base string) {
	id, err := session.NewID()
	if err != nil {
		a.message = err.Error()
		return
	}
	e := &sessionEntry{Session: session.Session{ID: id, Name: a.nextName(h.Name), Harness: h.Name, Dir: dir, Created: time.Now(), Worktree: worktree, Base: base}}
	if a.startThread(e, h) {
		a.sessions.entries = append(a.sessions.entries, e)
		a.saveSessions()
		a.selectEntry(e)
	}
}

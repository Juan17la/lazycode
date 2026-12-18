package app

import (
	"fmt"
)

// Orchestrator's sidebar is the tree of threads, with Changes, Todo and History.

// listed reports whether the entry is one of the threads: not a shell and not deleted.
func (e *sessionEntry) listed() bool {
	return !e.isShell && !e.Hidden
}

// aiRows are the sidebar's rows.
func (a *app) aiRows() []aiRow {
	return a.threadRowsAll()
}

// isFolded reports whether a group is folded.
func (a *app) isFolded(key string) bool {
	return a.sessions.folded[key]
}

// threadCount is how many threads the sidebar lists.
func (a *app) threadCount() int {
	n := 0
	for _, e := range a.sessions.entries {
		if e.listed() {
			n++
		}
	}
	return n
}

// sidebarTitle draws the sidebar's first line: Threads and how many there are.
func (a *app) sidebarTitle(r rect) {
	a.put(r.x+1, r.y, r.x+r.w-1, " ✻ Threads "+fmt.Sprint(a.threadCount())+" ", a.th.active.Bold(true))
}

// drawEmptySidebar says what an empty sidebar is for.
func (a *app) drawEmptySidebar(x, y, maxX int) {
	for i, l := range []string{"No threads yet", "n new thread", a.keyFor("app.bots") + " new bot"} {
		a.put(x, y+i, maxX, l, a.th.muted)
	}
}

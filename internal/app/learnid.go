package app

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Juan17la/lazycode/internal/session"
	"github.com/Juan17la/lazycode/internal/term"
)

// OpenCode makes its own session IDs, and its free tier refuses one made up here. So a thread in its
// screen starts with none, and the ID is learned from `opencode session list` once the thread has a
// session, which only happens with its first message.

// ocSession is one of `opencode session list --format json`, the times in milliseconds.
type ocSession struct {
	ID        string `json:"id"`
	Created   int64  `json:"created"`
	Directory string `json:"directory"`
}

// listOpenCode is replaced by the tests, so that they never run the real tool.
var listOpenCode = func(command, dir string, env []string) ([]ocSession, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, command, "session", "list", "--standalone", "--format", "json") // Standalone, or it would start its background service.
	cmd.Dir, cmd.Env = dir, env
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var list []ocSession
	return list, json.Unmarshal(out, &list)
}

// beginLearn starts looking for the ID of a thread just launched, if the tool makes its own and this
// thread hasn't been told it.
func (a *app) beginLearn(e *sessionEntry, h session.Harness) {
	e.learnFrom = time.Time{}
	if !h.LearnsID() || e.isShell || e.toolID(h) != "" {
		return
	}
	now := time.Now()
	e.learnFrom, e.learnAt, e.learnSeen, e.learnGap = now, now.Add(3*time.Second), time.Time{}, 0
}

// learnToolID asks the tool for its sessions, from housekeeping, if the thread is still without its
// ID. It's cheap: only after new output, backed off up to a minute, and never two at once.
func (a *app) learnToolID(e *sessionEntry, now time.Time) {
	s := &a.sessions
	if e.learnFrom.IsZero() || e.ToolID != "" || s.learning || now.Before(e.learnAt) || e.tab == nil || e.tab.term == nil {
		return
	}
	out := e.tab.term.LastOutput()
	h, ok := a.harness(e.Harness)
	if !ok || !h.LearnsID() {
		e.learnFrom = time.Time{}
		return
	}
	if !out.After(e.learnSeen) {
		return
	}
	e.learnSeen = out
	e.learnGap = min(max(2*e.learnGap, 3*time.Second), time.Minute)
	e.learnAt = now.Add(e.learnGap)
	s.learning = true
	command, dir, env := h.Command, e.Dir, term.ToolEnv(os.Environ())
	go func() {
		list, err := listOpenCode(command, dir, env)
		a.post(func() {
			s.learning = false
			if err != nil || e.ToolID != "" || e.tab == nil {
				return
			}
			if id := a.pickOpenCode(e, list); id != "" {
				e.ToolID, e.learnFrom = id, time.Time{}
				a.saveSessions()
			}
		})
	}()
}

// pickOpenCode is the session that's this thread's: made since it launched, in its folder, and not
// another thread's. With several fitting it's the earliest, and only for the earliest launched of the
// threads still waiting in that folder: a later one waits until the earlier has its own.
func (a *app) pickOpenCode(e *sessionEntry, list []ocSession) string {
	taken := map[string]bool{}
	earlier := false
	for _, o := range a.sessions.entries {
		if o == e {
			continue
		}
		taken[o.ToolID] = true
		if o.Past { // A past session's ID is the tool's, without the ses_ it takes.
			taken["ses_"+strings.TrimPrefix(o.ID, "ses_")] = true
		}
		if o.Harness == e.Harness && o.ToolID == "" && !o.learnFrom.IsZero() && o.tab != nil && samePath(o.Dir, e.Dir) && o.learnFrom.Before(e.learnFrom) {
			earlier = true
		}
	}
	if earlier {
		return ""
	}
	var fit []ocSession
	for _, c := range list {
		if c.Created >= e.learnFrom.UnixMilli() && samePath(c.Directory, e.Dir) && !taken[c.ID] {
			fit = append(fit, c)
		}
	}
	if len(fit) == 0 {
		return ""
	}
	return slices.MinFunc(fit, func(l, r ocSession) int { return int(l.Created - r.Created) }).ID
}

// samePath reports whether two folders are the same, through links too.
func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if a == b {
		return true
	}
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	return err1 == nil && err2 == nil && ra == rb
}

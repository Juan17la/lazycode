package app

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Juan17la/lazycode/internal/agent"
	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

// Usage: what the agents used, counted as they work. A thread keeps its own; the log keeps every
// thread's, by provider, model, day and tool, in usage.json next to the saved threads. Once a thread
// has a first message, a bar over its composer says how full the context is (or the plan's limit,
// where the tool says it), the tokens and the cost, and a click on it, or /stats, drops down the rest.

// usageTotals is what a thread, provider, model or day used.
type usageTotals struct {
	Turns  int          `json:"turns"`
	Errors int          `json:"errors,omitempty"`
	Tokens agent.Tokens `json:"tokens"`
	Cost   float64      `json:"cost,omitempty"`
	Millis int64        `json:"ms,omitempty"` // Time spent working.
	Tools  int          `json:"tools,omitempty"`
}

func (u *usageTotals) add(o usageTotals) {
	u.Turns, u.Errors, u.Cost, u.Millis, u.Tools = u.Turns+o.Turns, u.Errors+o.Errors, u.Cost+o.Cost, u.Millis+o.Millis, u.Tools+o.Tools
	u.Tokens.Add(o.Tokens)
}

// usageLog is every thread's usage, kept on disk.
type usageLog struct {
	Threads   int                     `json:"threads"`
	Providers map[string]*usageTotals `json:"providers"`
	Models    map[string]*usageTotals `json:"models"`
	Days      map[string]*usageTotals `json:"days"` // By date, 2026-11-22.
	Tools     map[string]int          `json:"tools"`
	// Daily is each day's by "tool|model", for the Usage page, which can't tell them apart from Days.
	Daily map[string]map[string]*usageTotals `json:"daily,omitempty"`
}

func newUsageLog() *usageLog {
	return &usageLog{Providers: map[string]*usageTotals{}, Models: map[string]*usageTotals{}, Days: map[string]*usageTotals{}, Tools: map[string]int{}}
}

func (a *app) usagePath() string {
	if a.sessions.path == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(a.sessions.path), "usage.json")
}

// usageLog is the log, read from disk the first time.
func (a *app) usageLog() *usageLog {
	if a.usage != nil {
		return a.usage
	}
	a.usage = newUsageLog()
	if path := a.usagePath(); path != "" {
		if data, err := os.ReadFile(path); err == nil {
			l := newUsageLog()
			if json.Unmarshal(data, l) == nil {
				for _, m := range []*map[string]*usageTotals{&l.Providers, &l.Models, &l.Days} {
					if *m == nil {
						*m = map[string]*usageTotals{}
					}
				}
				if l.Tools == nil {
					l.Tools = map[string]int{}
				}
				a.usage = l
			}
		}
	}
	return a.usage
}

func (a *app) saveUsage() {
	path := a.usagePath()
	if path == "" || a.usage == nil {
		return
	}
	if data, err := json.Marshal(a.usage); err == nil {
		os.WriteFile(path, data, 0o600) //nolint:errcheck // Usage is a nicety: losing a turn's isn't worth a message.
	}
}

func bucket(m map[string]*usageTotals, key string) *usageTotals {
	if m[key] == nil {
		m[key] = &usageTotals{}
	}
	return m[key]
}

func today() string { return time.Now().Format(time.DateOnly) }

// noteTool counts a tool call, for the thread and the log.
func (a *app) noteTool(e *sessionEntry, tool string) {
	c := e.chat
	c.stats.Tools++
	l := a.usageLog()
	l.Tools[tool]++
	bucket(l.Providers, e.Harness).Tools++
	bucket(l.Days, today()).Tools++
}

// noteTurn counts a turn that ended. A tool that reports running totals (Claude Code's cost and
// tokens are for the whole run) is counted by what grew since the last turn; one that starts again
// lower started over, as after a restart, and counts whole.
func (a *app) noteTurn(e *sessionEntry, ev agent.Event) {
	c := e.chat
	turn := usageTotals{Turns: 1, Tokens: ev.Tokens, Cost: ev.Cost}
	if !ev.PerTurn {
		if ev.Tokens.Total() >= c.ranTokens.Total() {
			t := ev.Tokens
			t.In, t.Out, t.CacheRead, t.CacheWrite = t.In-c.ranTokens.In, t.Out-c.ranTokens.Out, t.CacheRead-c.ranTokens.CacheRead, t.CacheWrite-c.ranTokens.CacheWrite
			turn.Tokens = agent.Tokens{In: max(0, t.In), Out: max(0, t.Out), CacheRead: max(0, t.CacheRead), CacheWrite: max(0, t.CacheWrite)}
		}
		if ev.Cost >= c.ranCost {
			turn.Cost = ev.Cost - c.ranCost
		}
		c.ranTokens, c.ranCost = ev.Tokens, ev.Cost
	}
	if ev.IsError {
		turn.Errors = 1
	}
	turn.Millis = int64(ev.Millis)
	if turn.Millis == 0 && !c.sentTime.IsZero() {
		turn.Millis = time.Since(c.sentTime).Milliseconds()
	}
	c.stats.add(turn)
	l := a.usageLog()
	bucket(l.Providers, e.Harness).add(turn)
	bucket(l.Models, a.modelLabel(e.Harness, c.model)+either(c.model == "", " ("+e.Harness+")", "")).add(turn)
	bucket(l.Days, today()).add(turn)
	if l.Daily == nil {
		l.Daily = map[string]map[string]*usageTotals{}
	}
	if l.Daily[today()] == nil {
		l.Daily[today()] = map[string]*usageTotals{}
	}
	bucket(l.Daily[today()], e.Harness+"|"+a.modelLabel(e.Harness, c.model)).add(turn)
	a.saveUsage()
}

// Drawing.

// count is a number as it reads short: 950, 12.4K, 3.1M.
func count(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 10_000:
		return fmt.Sprintf("%.0fK", float64(n)/1e3)
	case n >= 1000:
		return fmt.Sprintf("%.1fK", float64(n)/1e3)
	}
	return fmt.Sprint(n)
}

func money(v float64) string {
	if v > 0 && v < 0.01 {
		return "<$0.01"
	}
	return fmt.Sprintf("$%.2f", v)
}

func duration(ms int64) string {
	d := time.Duration(ms) * time.Millisecond
	switch {
	case d >= time.Hour:
		return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	case d >= time.Minute:
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%.1fs", d.Seconds())
}

// meterStyle is a meter's colour: green, then yellow from 60%, then red from 85%.
func (a *app) meterStyle(pct int) tcell.Style {
	return pick(pct < 60, a.th.icon["green"], pick(pct < 85, a.th.icon["yellow"], a.th.icon["red"]))
}

// meter draws a bar of cells cells, pct full, and returns where it ends.
func (a *app) meter(x, y, maxX, cells, pct int, style tcell.Style) int {
	full := min(cells, (pct*cells+50)/100)
	x = a.put(x, y, maxX, strings.Repeat("━", full), style)
	return a.put(x, y, maxX, strings.Repeat("─", cells-full), a.th.muted)
}

// contextUsed is how full the thread's context is, in percent.
func (c *chat) contextUsed() int {
	return min(100, c.context*100/max(c.window, 200000))
}

// limitName is how a plan limit's kind reads.
func limitName(kind string) string {
	switch kind {
	case "five_hour":
		return "5-hour limit"
	case "seven_day":
		return "Weekly limit"
	case "seven_day_opus":
		return "Weekly Opus limit"
	case "":
		return "Plan limit"
	}
	return strings.ReplaceAll(kind, "_", " ") + " limit"
}

// drawUsageBar is the line over the composer once the thread has a first message: the tool, a
// meter of its plan's limit or of the context, then the tokens, cost and turns, as many as fit.
func (a *app) drawUsageBar(e *sessionEntry, r rect) {
	c := e.chat
	maxX := r.x + r.w
	bg := a.th.muted
	if !a.lowColour() {
		bg = bg.Background(a.th.code)
		for x := r.x + 1; x < maxX-1; x++ {
			a.screen.SetContent(x, r.y, ' ', nil, bg)
		}
	}
	on := func(st tcell.Style) tcell.Style {
		if a.lowColour() {
			return st
		}
		return st.Background(a.th.code)
	}
	narrow := r.w < 70 // The tool's name goes, and the meter and the button are shorter.
	cells := pick(narrow, 6, 10)
	x := r.x + chatGutter - 1
	if !narrow {
		x = a.put(x, r.y, maxX, e.Harness+" ", on(a.th.primary.Bold(true)))
	}
	var parts []string
	if l := c.limit; l != nil && l.Used >= 0 {
		pct := int(l.Used + 0.5)
		x = a.put(x, r.y, maxX, limitName(l.Kind)+" ", on(a.th.muted))
		x = a.meter(x, r.y, maxX, cells, pct, on(a.meterStyle(pct)))
		x = a.put(x, r.y, maxX, fmt.Sprintf(" %d%%", pct), on(a.meterStyle(pct)))
		if l.Resets > 0 {
			parts = append(parts, "resets "+time.Unix(l.Resets, 0).Format("15:04"))
		}
		parts = append(parts, fmt.Sprintf("%d%% context", c.contextUsed()))
	} else {
		pct := c.contextUsed()
		x = a.meter(x, r.y, maxX, cells, pct, on(a.meterStyle(pct)))
		x = a.put(x, r.y, maxX, fmt.Sprintf(" %d%% context", pct), on(a.meterStyle(pct)))
	}
	if n := c.stats.Tokens.Total(); n > 0 {
		parts = append(parts, count(n)+" tokens")
	}
	if c.cost > 0 {
		parts = append(parts, money(c.cost))
	}
	parts = append(parts, fmt.Sprintf("%d turn%s", c.stats.Turns, either(c.stats.Turns == 1, "", "s")))
	more := either(c.statsOpen, " ▴", " ▾") + either(narrow, " ", " stats ")
	room := maxX - 1 - runewidth.StringWidth(more)
	for _, p := range parts {
		if x+3+runewidth.StringWidth(p) > room {
			break
		}
		x = a.put(x, r.y, maxX, " · "+p, on(a.th.muted))
	}
	if room > x {
		a.put(room, r.y, maxX, more, on(a.th.accent))
	}
	a.hits = append(a.hits, hit{area: rect{r.x, r.y, r.w, 1}, click: func(int, int, tcell.ModMask) { c.statsOpen = !c.statsOpen; c.statsTop = 0 }})
}

// statLine is a line of the stats: a label, its value, and optionally a share drawn as a bar.
type statLine struct {
	head         bool // A section's name.
	label, value string
	share        int // Percent, for a bar; -1 for none.
	style        tcell.Style
}

// usageStats are the dropdown's lines: this thread, today, the last 7 days, everything, then the
// providers and models by their share of the turns, and the tools used most.
func (a *app) usageStats(e *sessionEntry) []statLine {
	c := e.chat
	l := a.usageLog()
	var out []statLine
	head := func(s string) { out = append(out, statLine{head: true, label: s, share: -1}) }
	row := func(label, value string) { out = append(out, statLine{label: label, value: value, share: -1}) }
	shared := func(label, value string, pct int) {
		out = append(out, statLine{label: label, value: value, share: pct})
	}
	totals := func(u usageTotals, turnsToo bool) {
		t := u.Tokens
		if turnsToo {
			row("Turns", fmt.Sprintf("%d", u.Turns)+either(u.Errors > 0, fmt.Sprintf(" (%d failed)", u.Errors), ""))
		}
		row("Tokens", fmt.Sprintf("%s  (in %s · out %s)", count(t.Total()), count(t.In+t.CacheWrite), count(t.Out)))
		if read := t.CacheRead; read > 0 {
			row("Cache", fmt.Sprintf("%s read · %d%% of the input", count(read), read*100/max(1, t.In+t.CacheRead+t.CacheWrite)))
		}
		if u.Cost > 0 {
			row("Cost", money(u.Cost)+either(u.Turns > 0, " · "+money(u.Cost/float64(max(1, u.Turns)))+" a turn", ""))
		}
		if u.Turns > 0 && u.Millis > 0 {
			row("Working", duration(u.Millis)+" · "+duration(u.Millis/int64(u.Turns))+" a turn")
		}
	}

	head("This thread · " + e.Harness + " · " + either(c.model == "", "default model", a.modelLabel(e.Harness, c.model)))
	totals(c.stats, true)
	row("Context", fmt.Sprintf("%d%% of %s", c.contextUsed(), tokens(max(c.window, 200000))))
	row("Tool calls", fmt.Sprint(c.stats.Tools))
	if lim := c.limit; lim != nil {
		value := either(lim.Used >= 0, fmt.Sprintf("%.0f%% used", lim.Used), either(lim.Status == "", "known", strings.ReplaceAll(lim.Status, "_", " ")))
		if lim.Resets > 0 {
			value += " · resets " + time.Unix(lim.Resets, 0).Format("Mon 15:04")
		}
		row(limitName(lim.Kind), value)
	}

	day := today()
	var week, all usageTotals
	active, streak := 0, 0
	for d, u := range l.Days {
		all.add(*u)
		if t, err := time.Parse(time.DateOnly, d); err == nil && time.Since(t) < 7*24*time.Hour {
			week.add(*u)
			active++
		}
	}
	for t := time.Now(); l.Days[t.Format(time.DateOnly)] != nil; t = t.AddDate(0, 0, -1) {
		streak++
	}
	if u := l.Days[day]; u != nil {
		head("Today")
		totals(*u, true)
	}
	head("Last 7 days")
	totals(week, true)
	row("Active days", fmt.Sprintf("%d of 7", active)+either(streak > 1, fmt.Sprintf(" · %d in a row", streak), ""))
	head("All time")
	row("Threads", fmt.Sprint(l.Threads))
	totals(all, true)
	if len(l.Days) > 0 {
		row("Per active day", money(all.Cost/float64(len(l.Days)))+" · "+count(all.Tokens.Total()/len(l.Days))+" tokens")
	}

	// The shares, by turns, the biggest first.
	byShare := func(title string, m map[string]*usageTotals, n int) {
		keys := slices.SortedFunc(maps.Keys(m), func(x, y string) int { return cmp.Or(m[y].Turns-m[x].Turns, strings.Compare(x, y)) })
		total := 0
		for _, k := range keys {
			total += m[k].Turns
		}
		if total == 0 {
			return
		}
		head(title)
		for i, k := range keys {
			if i == n {
				break
			}
			u := m[k]
			shared(k, fmt.Sprintf("%d%% · %s tokens", u.Turns*100/total, count(u.Tokens.Total()))+either(u.Cost > 0, " · "+money(u.Cost), ""), u.Turns*100/total)
		}
	}
	byShare("Providers", l.Providers, 6)
	byShare("Models", l.Models, 5)
	if len(l.Tools) > 0 {
		keys := slices.SortedFunc(maps.Keys(l.Tools), func(x, y string) int { return cmp.Or(l.Tools[y]-l.Tools[x], strings.Compare(x, y)) })
		total := 0
		for _, k := range keys {
			total += l.Tools[k]
		}
		head("Tools used most")
		for i, k := range keys {
			if i == 5 {
				break
			}
			shared(k, fmt.Sprintf("%d%% · %d calls", l.Tools[k]*100/total, l.Tools[k]), l.Tools[k]*100/total)
		}
	}
	return out
}

// drawUsageStats drops the stats down over the chat, from the usage bar at y up.
func (a *app) drawUsageStats(e *sessionEntry, chatArea rect, barY int) {
	c := e.chat
	lines := a.usageStats(e)
	w := min(64, chatArea.w-2)
	h := min(len(lines)+2, barY-chatArea.y)
	if w < 30 || h < 4 {
		return
	}
	r := rect{chatArea.x + chatArea.w - w - 1, barY - h, w, h}
	shown := h - 2
	c.statsTop = max(0, min(c.statsTop, len(lines)-shown))
	a.frame(r, a.th.borderFocus)
	a.put(r.x+2, r.y, r.x+r.w-2, " Usage · Esc closes ", a.th.accent.Bold(true))
	if c.statsTop+shown < len(lines) {
		a.put(r.x+r.w-4, r.y+r.h-1, r.x+r.w-1, " ↓", a.th.accent)
	}
	in := rect{r.x + 2, r.y + 1, r.w - 4, shown}
	labelW := 16
	for i := 0; i < shown && c.statsTop+i < len(lines); i++ {
		l := lines[c.statsTop+i]
		y := in.y + i
		maxX := in.x + in.w
		if l.head {
			a.put(in.x, y, maxX, runewidth.Truncate(l.label, in.w, "…"), a.th.accent.Bold(true))
			continue
		}
		x := a.put(in.x+1, y, in.x+labelW, runewidth.Truncate(l.label, labelW-2, "…"), a.th.muted)
		x = in.x + labelW
		if l.share >= 0 {
			x = a.meter(x, y, maxX, 8, l.share, a.th.icon["blue"])
			x++
		}
		a.put(x, y, maxX, runewidth.Truncate(l.value, max(0, maxX-x), "…"), a.th.primary)
	}
	a.hits = append(a.hits,
		hit{area: chatArea, click: func(int, int, tcell.ModMask) { c.statsOpen = false }}, // A click elsewhere closes it.
		hit{area: r, click: func(int, int, tcell.ModMask) {}, wheel: func(delta int) { c.statsTop = max(0, c.statsTop+delta) }})
}

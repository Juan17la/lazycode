package app

import (
	"context"
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Juan17la/lazycode/internal/keymap"
	"github.com/Juan17la/lazycode/internal/usage"
	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

// The Usage page: what the AI tools were used for, by provider, model, day, hour, folder and tool,
// read from the tools' own records (internal/usage), because a thread that runs in the tool's own
// screen is never seen by LazyCode. The numbers show at once from what was read last time, and are
// read again behind them, off the UI goroutine.

type usagePage struct {
	src     usage.Source
	exports string // The folder an export goes to.
	now     func() time.Time

	data     *usage.Data
	stats    map[usage.Range]*usage.Stats
	provs    []string // Every tool with anything, so that a colour keeps its tool whatever the range.
	rng      usage.Range
	measure  usage.Measure
	top      int
	maxTop   int
	loading  bool
	prog     atomic.Pointer[usage.Progress]
	gen      int
	cancel   context.CancelFunc
	updated  time.Time
	bodyArea rect
}

// usageSource is where the tools' records are: the home folder's, and OpenCode asked about every folder
// of every project, as it lists one folder at a time.
func (a *app) usageSource() usage.Source {
	home, _ := os.UserHomeDir()
	s := usage.Default(home)
	if dir := a.usagePath(); dir != "" {
		s.Lazy, s.Cache = dir, filepath.Join(filepath.Dir(dir), "usage-cache.json.gz")
	}
	for _, p := range a.projects {
		s.OpenCodeDirs = append(s.OpenCodeDirs, p.Dirs...)
	}
	return s
}

// toggleUsage opens the page, or closes it if it's open.
func (a *app) toggleUsage() {
	if _, ok := a.page.(*usagePage); ok {
		a.closePage()
		return
	}
	p := &usagePage{src: a.usageSource(), now: time.Now, rng: usage.Week, stats: map[usage.Range]*usage.Stats{}}
	if dir := a.usagePath(); dir != "" {
		p.exports = filepath.Dir(dir)
	}
	a.openPage(p)
	p.refresh(a)
}

// refresh reads again behind what's shown: what was kept comes first, then what changed since.
func (p *usagePage) refresh(a *app) {
	if p.cancel != nil {
		p.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel, p.loading = cancel, true
	p.gen++
	gen, src := p.gen, p.src
	p.prog.Store(&usage.Progress{Phase: "Reading…"})
	go func() {
		if d := src.Cached(); d != nil && ctx.Err() == nil {
			a.post(func() {
				if gen == p.gen && p.data == nil {
					p.setData(d)
				}
			})
		}
		last := time.Now()
		d := src.Load(ctx, func(pr usage.Progress) {
			p.prog.Store(&pr)
			if time.Since(last) > 80*time.Millisecond {
				last = time.Now()
				a.requestRedraw()
			}
		})
		if ctx.Err() != nil {
			return
		}
		a.post(func() {
			if gen == p.gen {
				p.setData(d)
				p.loading, p.updated = false, p.now()
			}
		})
	}()
}

func (p *usagePage) setData(d *usage.Data) {
	p.data, p.provs = d, d.Providers()
	clear(p.stats)
}

// closePage's hook: stop reading.
func (p *usagePage) close() {
	p.gen++
	if p.cancel != nil {
		p.cancel()
	}
}

func (p *usagePage) label() string { return "USAGE" }

func (p *usagePage) hints() string {
	return "←→ range   m rank by   ↑↓ scroll   r refresh   e export   Esc close"
}

func (p *usagePage) paste(*app, string) {}

func (p *usagePage) current() *usage.Stats {
	if p.data == nil {
		return nil
	}
	if p.stats[p.rng] == nil {
		p.stats[p.rng] = p.data.Stats(p.rng, p.now())
	}
	return p.stats[p.rng]
}

func (p *usagePage) setRange(r usage.Range) { p.rng, p.top = r, 0 }

func (p *usagePage) key(a *app, ev *tcell.EventKey) bool {
	if ev.Modifiers()&(tcell.ModAlt|tcell.ModCtrl) != 0 {
		return false
	}
	page := max(1, p.bodyArea.h-1)
	switch name := keymap.Name(ev); name {
	case "left", "h":
		p.setRange(usage.Range((int(p.rng) + 3) % 4))
	case "right", "l", "tab":
		p.setRange(usage.Range((int(p.rng) + 1) % 4))
	case "1", "2", "3", "4":
		p.setRange(usage.Range(name[0] - '1'))
	case "m":
		p.measure = (p.measure + 1) % 3
	case "r":
		p.refresh(a)
	case "e":
		p.export(a)
	case "up", "k":
		p.top = max(0, p.top-1)
	case "down", "j":
		p.top = min(p.maxTop, p.top+1)
	case "pgup":
		p.top = max(0, p.top-page)
	case "pgdn", " ":
		p.top = min(p.maxTop, p.top+page)
	case "home":
		p.top = 0
	case "end":
		p.top = p.maxTop
	default:
		return false
	}
	return true
}

// Colours: a tool keeps its colour, and its shade, which is what tells it apart where colour can't.
var provColours = []string{"orange", "green", "blue", "purple", "cyan", "yellow", "red"}
var provShades = []string{"█", "▓", "▒", "░"}

func (p *usagePage) colour(a *app, prov string) tcell.Style {
	i := slices.Index(p.provs, prov)
	return a.th.icon[provColours[max(0, i)%len(provColours)]]
}

func (p *usagePage) shade(prov string) string {
	return provShades[max(0, slices.Index(p.provs, prov))%len(provShades)]
}

func (p *usagePage) draw(a *app, r rect) {
	if r.w < 20 || r.h < 4 {
		return
	}
	// The header: the title and how the reading is going, the ranges, and what ranks.
	a.put(r.x+1, r.y, r.x+r.w, "Usage", a.th.accent.Bold(true))
	a.put(r.x+8, r.y, r.x+r.w-1, runewidth.Truncate(p.status(), max(0, r.w-10), "…"), a.th.muted)
	x := r.x + 1
	tab := func(label string, on bool, y int, click func()) {
		label = " " + label + " "
		w := runewidth.StringWidth(label)
		a.put(x, y, r.x+r.w, label, pick(on, a.th.active.Bold(true), a.th.muted))
		a.hits = append(a.hits, hit{area: rect{x, y, w, 1}, click: func(int, int, tcell.ModMask) { click() }})
		x += w + 1
	}
	for i, name := range usage.Names {
		tab(name, int(p.rng) == i, r.y+1, func() { p.setRange(usage.Range(i)) })
	}
	x++
	a.put(x, r.y+1, r.x+r.w, "Rank by", a.th.muted)
	x += 8
	for i, name := range []string{"Turns", "Tokens", "Cost"} {
		tab(name, int(p.measure) == i, r.y+1, func() { p.measure = usage.Measure(i) })
	}
	body := rect{r.x, r.y + 2, r.w, r.h - 2}
	p.bodyArea = body
	a.hits = append(a.hits, hit{area: body, click: func(int, int, tcell.ModMask) {}, wheel: func(d int) { p.top = max(0, min(p.maxTop, p.top+3*d)) }})

	st := p.current()
	switch {
	case st == nil:
		p.drawReading(a, body)
		return
	case st.Empty:
		p.drawEmpty(a, body, st)
		return
	}
	cols := pick(r.w >= 110, 2, 1)
	cw := (r.w - 2 - 2*(cols-1)) / cols
	full := newCanvas(r.w - 2)
	p.tiles(a, full, st)
	cs := make([]*canvas, cols)
	for i := range cs {
		cs[i] = newCanvas(cw)
	}
	for _, b := range p.blocks(a, st, cw, r.h) {
		c := cs[0]
		for _, o := range cs[1:] {
			if o.h() < c.h() {
				c = o
			}
		}
		if c.h() > 0 {
			c.put(0, c.h(), "", a.th.muted) // A blank row between blocks.
		}
		b(c)
	}
	height := full.h() + 1 + cs[0].h()
	for _, c := range cs[1:] {
		height = max(height, full.h()+1+c.h())
	}
	p.maxTop = max(0, height-body.h)
	p.top = min(p.top, p.maxTop)
	for y := range body.h { // The canvases scroll as one.
		row := p.top + y
		switch {
		case row < full.h():
			a.blit(&canvas{rows: full.rows[row : row+1]}, body.x+1, body.y+y, 0, 1)
		case row > full.h():
			for i, c := range cs {
				a.blit(&canvas{rows: [][]vcell{rowOf(c, row-full.h()-1)}}, body.x+1+i*(cw+2), body.y+y, 0, 1)
			}
		}
	}
	if p.maxTop > 0 {
		at := p.top * 100 / p.maxTop
		a.putRight(r.y, r.x+30, r.x+r.w-1, fmt.Sprintf("%d%%  %s", at, either(p.top < p.maxTop, "↓ more", "end")), a.th.muted)
	}
}

func rowOf(c *canvas, i int) []vcell {
	if i < len(c.rows) {
		return c.rows[i]
	}
	return nil
}

// status is the header's second half: what is being read, or when it was.
func (p *usagePage) status() string {
	if !p.loading {
		if p.updated.IsZero() {
			return ""
		}
		return "updated " + p.updated.Format("15:04") + " · r reads again"
	}
	pr := p.prog.Load()
	if pr == nil {
		return "Reading…"
	}
	text := "Reading…"
	if pr.Total > 0 {
		text += fmt.Sprintf(" %d%%", min(100, pr.Done*100/pr.Total))
	}
	return text
}

func (p *usagePage) drawReading(a *app, r rect) {
	pr := p.prog.Load()
	y := r.y + r.h/2 - 1
	a.put(r.x+max(1, r.w/2-5), y, r.x+r.w, "Reading…", a.th.accent.Bold(true))
	if pr != nil && pr.Total > 0 {
		pct := int(min(100, pr.Done*100/pr.Total))
		x := a.meter(r.x+max(1, r.w/2-12), y+1, r.x+r.w, 20, pct, a.th.icon["blue"])
		a.put(x, y+1, r.x+r.w, fmt.Sprintf(" %d%%", pct), a.th.muted)
	}
	a.put(r.x+max(1, r.w/2-18), y+3, r.x+r.w, "The first time reads every record once.", a.th.muted)
}

func (p *usagePage) drawEmpty(a *app, r rect, st *usage.Stats) {
	lines := []string{"Nothing used " + either(p.rng == usage.All, "yet", "in this range") + ".", ""}
	if p.rng != usage.All {
		lines = append(lines, "Try a longer range: → or 4.")
	}
	lines = append(lines, "Read from Claude Code's, Codex's and OpenCode's own records,", "and LazyCode's count for the other tools.")
	y := r.y + max(1, r.h/2-len(lines)/2)
	for i, l := range lines {
		a.put(r.x+max(1, (r.w-runewidth.StringWidth(l))/2), y+i, r.x+r.w, l, pick(i == 0, a.th.primary.Bold(true), a.th.muted))
	}
}

// The tiles: the headline numbers, four across at 80 columns, and eight where there's room.
func (p *usagePage) tiles(a *app, c *canvas, st *usage.Stats) {
	type tile struct{ value, label string }
	top := func(rows []usage.Row) string {
		if len(rows) == 0 {
			return "–"
		}
		return modelName(usage.Sorted(rows, usage.Turns)[0].Name)
	}
	prov, model := top(st.Providers), top(st.Models)
	cost := "–"
	if st.Total.CostN > 0 {
		cost = money(st.Total.Cost)
	}
	days := len(st.Days)
	tiles := []tile{
		{count(st.Total.Turns), "turns"},
		{count(st.Total.Tok.Total()), "tokens"},
		{cost, "cost known"},
		{fmt.Sprint(st.Sessions), "sessions"},
		{prov, "top provider"},
		{model, "top model"},
		{fmt.Sprintf("%d of %d", st.ActiveDays, days), "active days"},
		{fmt.Sprintf("%d day%s", st.Streak, either(st.Streak == 1, "", "s")), fmt.Sprintf("streak · best %d", st.BestStreak)},
	}
	per := pick(c.w >= 130, 8, pick(c.w >= 60, 4, 2))
	tw := c.w / per
	for i, t := range tiles {
		x, y := (i%per)*tw, (i/per)*3
		c.put(x, y, runewidth.Truncate(t.value, tw-1, "…"), a.th.accent.Bold(true))
		c.put(x, y+1, runewidth.Truncate(t.label, tw-1, "…"), a.th.muted)
	}
	y := (len(tiles)+per-1)/per*3 - 1
	t := st.Total.Tok
	c.put(0, y, fmt.Sprintf("Tokens  in %s · out %s · cache read %s · cache write %s", count(t.In), count(t.Out), count(t.CacheRead), count(t.CacheWrite)), a.th.primary)
	note := fmt.Sprintf("Cost is known for %d of %d turns: OpenCode and some tools report it, Claude Code and Codex don't, and none is guessed.", st.Total.CostN, st.Total.Turns)
	for i, l := range wrapText(note, c.w) {
		c.put(0, y+1+i, l, a.th.muted)
	}
}

var dated = regexp.MustCompile(`-20\d{6}$`)

// modelName is a model as it reads short: without a date at the end.
func modelName(s string) string { return dated.ReplaceAllString(s, "") }

// blocks are the page's parts, each drawn on a canvas of the width it's given.
func (p *usagePage) blocks(a *app, st *usage.Stats, w, h int) []func(*canvas) {
	var out []func(*canvas)
	out = append(out,
		func(c *canvas) { p.rank(a, c, "Providers", st.Providers, 6, st, false) },
		func(c *canvas) { p.rank(a, c, "Models", st.Models, pick(w >= 60, 8, 6), st, true) })
	if len(st.Days) > 1 {
		out = append(out, func(c *canvas) { p.dayChart(a, c, st, h) })
	}
	if p.rng >= usage.Month {
		out = append(out, func(c *canvas) { p.calendar(a, c, st) })
	}
	out = append(out,
		func(c *canvas) { p.when(a, c, st) },
		func(c *canvas) { p.rank(a, c, "Folders", st.Projects, 8, st, false) },
		func(c *canvas) { p.toolRank(a, c, st) },
		func(c *canvas) { p.sources(a, c, st) })
	return out
}

func (p *usagePage) value(c usage.Cell) string {
	switch p.measure {
	case usage.Tokens:
		return count(c.Tok.Total()) + " tokens"
	case usage.Cost:
		return either(c.CostN > 0, money(c.Cost), "no cost")
	}
	return fmt.Sprintf("%s turn%s", count(c.Turns), either(c.Turns == 1, "", "s"))
}

func (p *usagePage) title(a *app, c *canvas, text string) {
	c.put(0, c.h(), text, a.th.accent.Bold(true))
}

// rank is a ranked list with a share bar for each, the biggest by the chosen measure first. Each row
// starts with its tool's shade and colour: the shade is for where colour doesn't show.
func (p *usagePage) rank(a *app, c *canvas, title string, rows []usage.Row, limit int, st *usage.Stats, byModel bool) {
	p.title(a, c, title+" · by "+strings.ToLower([]string{"Turns", "Tokens", "Cost"}[p.measure]))
	rows = usage.Sorted(rows, p.measure)
	total := 0.0
	for _, r := range rows {
		total += r.Value(p.measure)
	}
	if len(rows) == 0 {
		c.put(0, c.h(), "None.", a.th.muted)
		return
	}
	lw := max(10, min(24, c.w/3))
	bar := max(4, min(14, c.w-lw-26))
	for i, r := range rows {
		if i == limit {
			c.put(2, c.h(), fmt.Sprintf("+ %d more", len(rows)-limit), a.th.muted)
			break
		}
		y := c.h()
		prov := either(r.Prov != "", r.Prov, r.Name)
		name := r.Name
		if byModel {
			name = modelName(name)
		} else if title == "Folders" {
			name = tilde(name)
		}
		if slices.Contains(p.provs, prov) {
			c.put(0, y, p.shade(prov), p.colour(a, prov))
		}
		if title == "Folders" {
			name = tail(name, lw-3)
		}
		c.put(2, y, runewidth.Truncate(name, lw-3, "…"), a.th.primary)
		pct := 0
		if total > 0 {
			pct = int(r.Value(p.measure)/total*100 + 0.5)
		}
		full := min(bar, (pct*bar+50)/100)
		x := c.put(lw, y, strings.Repeat("━", full), p.colour(a, prov))
		x = c.put(x, y, strings.Repeat("─", bar-full), a.th.muted)
		c.put(x, y, fmt.Sprintf(" %3d%%  %s", pct, p.value(r.Cell)), a.th.muted)
	}
}

// tail is the end of a path, with … for what's cut, so that the folder's own name stays.
func tail(s string, w int) string {
	if runewidth.StringWidth(s) <= w {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && runewidth.StringWidth(string(r)) > w-1 {
		r = r[1:]
	}
	return "…" + string(r)
}

// tilde writes a folder with ~ for the home folder.
func tilde(path string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && (path == home || strings.HasPrefix(path, home+string(filepath.Separator))) {
		return "~" + path[len(home):]
	}
	return path
}

func (p *usagePage) toolRank(a *app, c *canvas, st *usage.Stats) {
	p.title(a, c, "Tools used most")
	rows := usage.Sorted(st.Tools, usage.Turns)
	if len(rows) == 0 {
		c.put(0, c.h(), "None counted.", a.th.muted)
		return
	}
	total := 0
	for _, r := range rows {
		total += r.Calls
	}
	lw := max(10, min(20, c.w/3))
	bar := max(4, min(14, c.w-lw-20))
	for i, r := range rows {
		if i == 8 {
			c.put(2, c.h(), fmt.Sprintf("+ %d more", len(rows)-8), a.th.muted)
			break
		}
		y := c.h()
		pct := r.Calls * 100 / max(1, total)
		c.put(0, y, runewidth.Truncate(r.Name, lw-1, "…"), a.th.primary)
		full := min(bar, (pct*bar+50)/100)
		x := c.put(lw, y, strings.Repeat("━", full), a.th.icon["cyan"])
		x = c.put(x, y, strings.Repeat("─", bar-full), a.th.muted)
		c.put(x, y, fmt.Sprintf(" %3d%%  %s calls", pct, count(r.Calls)), a.th.muted)
	}
}

// columns draws bars of values, h rows high, from y downwards: each column colW wide with a gap, a
// bar of eighths. segs tells which tool a part of a column belongs to, for the stacked chart.
type seg struct {
	prov string
	v    float64
}

func (p *usagePage) columns(a *app, c *canvas, x0, y0, h, colW int, cols [][]seg, scale float64, plain tcell.Style) {
	bars := colW
	if colW >= 2 {
		bars = colW - 1
	}
	for i, segs := range cols {
		total := 0.0
		for _, s := range segs {
			total += s.v
		}
		if total <= 0 {
			continue
		}
		eighths := max(1, min(h*8, int(total/scale*float64(h*8)+0.5)))
		// bound[j] is where segment j ends, in eighths.
		bound, cum := make([]int, len(segs)), 0.0
		for j, s := range segs {
			cum += s.v
			bound[j] = int(cum/total*float64(eighths) + 0.5)
		}
		for row := 0; row < h; row++ {
			level := min(8, max(0, eighths-row*8))
			if level == 0 {
				break
			}
			mid := row*8 + level/2
			j := 0
			for j < len(segs)-1 && mid >= bound[j] {
				j++
			}
			style, glyph := plain, "█"
			if segs[j].prov != "" {
				style = p.colour(a, segs[j].prov)
				if a.lowColour() {
					glyph = p.shade(segs[j].prov)
				}
			}
			if level < 8 {
				glyph = string([]rune("▁▂▃▄▅▆▇")[level-1])
			}
			c.put(x0+i*colW, y0+h-1-row, strings.Repeat(glyph, bars), style)
		}
	}
}

func (p *usagePage) dayChart(a *app, c *canvas, st *usage.Stats, screenH int) {
	p.title(a, c, "Activity per day")
	h := pick(screenH >= 36, 8, 5)
	gutter := 7
	room := c.w - gutter
	days := st.Days
	k := 1 // Days to a column, once there are more days than room.
	for (len(days)+k-1)/k > room {
		k++
	}
	var cols [][]seg
	var maxV float64
	for i := 0; i < len(days); i += k {
		by := map[string]float64{}
		for _, d := range days[i:min(len(days), i+k)] {
			for prov, cell := range d.ByProv {
				by[prov] += cell.Value(p.measure)
			}
		}
		var segs []seg
		total := 0.0
		for _, prov := range p.provs {
			if by[prov] > 0 {
				segs = append(segs, seg{prov, by[prov]})
				total += by[prov]
			}
		}
		cols = append(cols, segs)
		maxV = max(maxV, total)
	}
	colW := max(1, min(4, room/len(cols)))
	y := c.h()
	if maxV <= 0 {
		c.put(0, y, "Nothing measured in this range.", a.th.muted)
		return
	}
	for range h {
		c.put(0, c.h(), "", a.th.muted)
	}
	p.columns(a, c, gutter, y, h, colW, cols, maxV, a.th.icon["blue"])
	c.put(0, y, runewidth.FillLeft(p.short(maxV), gutter-1), a.th.muted)
	c.put(0, y+h-1, runewidth.FillLeft("0", gutter-1), a.th.muted)
	// The first and last day under the bars.
	first, last := days[0].Date.Format("Jan 2"), days[len(days)-1].Date.Format("Jan 2")
	end := gutter + len(cols)*colW
	c.put(gutter, y+h, first, a.th.muted)
	if gutter+len(first)+1+len(last) <= end {
		c.put(end-len(last), y+h, last, a.th.muted)
	}
	if k > 1 {
		c.put(0, y+h+1, fmt.Sprintf("%d days to a bar", k), a.th.muted)
	}
	p.legend(a, c, c.h())
}

// short is a value of the measure, as a scale reads.
func (p *usagePage) short(v float64) string {
	if p.measure == usage.Cost {
		return money(v)
	}
	return count(int(v))
}

// legend names each tool with its colour and shade.
func (p *usagePage) legend(a *app, c *canvas, y int) {
	x := 0
	for _, prov := range p.provs {
		name := runewidth.Truncate(prov, 20, "…")
		w := runewidth.StringWidth(name) + 4
		if x+w > c.w {
			x, y = 0, y+1
		}
		c.put(x, y, either(a.lowColour(), p.shade(prov), "█"), p.colour(a, prov))
		c.put(x+2, y, name, a.th.muted)
		x += w
	}
}

// calendar is a heatmap: a column for each week, a row for each weekday, darker for more.
func (p *usagePage) calendar(a *app, c *canvas, st *usage.Stats) {
	p.title(a, c, "Calendar")
	start := st.From
	start = start.AddDate(0, 0, -((int(start.Weekday()) + 6) % 7)) // Back to Monday.
	weeks := (int(st.To.Sub(start).Hours()/24) + 7) / 7
	room := (c.w - 4) / 2
	if weeks > room {
		start = start.AddDate(0, 0, 7*(weeks-room))
		weeks = room
	}
	var maxV float64
	vals := map[time.Time]float64{}
	for _, d := range st.Days {
		vals[d.Date] = d.Total.Value(p.measure)
		maxV = max(maxV, vals[d.Date])
	}
	y := c.h()
	for wd, name := range []string{"Mon", "", "Wed", "", "Fri", "", ""} {
		c.put(0, y+1+wd, name, a.th.muted)
	}
	month := -1
	for wk := range weeks {
		day := start.AddDate(0, 0, 7*wk)
		if day.Month() != time.Month(month) && c.w > 0 {
			month = int(day.Month())
			c.put(4+wk*2, y, day.Format("Jan"), a.th.muted)
		}
		for wd := range 7 {
			d := day.AddDate(0, 0, wd)
			v, in := vals[d]
			switch {
			case d.After(st.To):
			case !in && d.Before(st.From):
			case v <= 0:
				c.put(4+wk*2, y+1+wd, "·", a.th.muted)
			default:
				level := min(4, int(v/maxV*4+0.999))
				c.put(4+wk*2, y+1+wd, []string{"░", "▒", "▓", "█"}[level-1], a.th.icon["green"])
			}
		}
	}
	c.put(0, y+8, "· none   ░ ▒ ▓ █ more", a.th.muted)
}

// when is the hours of the day and the weekdays, in bars three rows high.
func (p *usagePage) when(a *app, c *canvas, st *usage.Stats) {
	p.title(a, c, "Hours of the day")
	hv := make([][]seg, 24)
	var maxH float64
	for i, cell := range st.Hours {
		hv[i] = []seg{{"", cell.Value(p.measure)}}
		maxH = max(maxH, cell.Value(p.measure))
	}
	colW := pick(c.w >= 56, 2, 1)
	y := c.h()
	for range 3 {
		c.put(0, c.h(), "", a.th.muted)
	}
	if maxH > 0 {
		p.columns(a, c, 0, y, 3, colW, hv, maxH, a.th.icon["cyan"])
	} else {
		c.put(0, y+1, "No times are known for this range.", a.th.muted)
	}
	for _, hr := range []int{0, 6, 12, 18} {
		c.put(hr*colW, y+3, fmt.Sprintf("%02d", hr), a.th.muted)
	}
	p.title(a, c, "Days of the week")
	wv := make([][]seg, 7)
	var maxW float64
	for i, cell := range st.Weekdays {
		wv[i] = []seg{{"", cell.Value(p.measure)}}
		maxW = max(maxW, cell.Value(p.measure))
	}
	y = c.h()
	for range 3 {
		c.put(0, c.h(), "", a.th.muted)
	}
	if maxW > 0 {
		p.columns(a, c, 0, y, 3, 5, wv, maxW, a.th.icon["cyan"])
	}
	for i, n := range []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"} {
		c.put(i*5, y+3, n, a.th.muted)
	}
}

// sources says where each tool's numbers come from, and what a turn is.
func (p *usagePage) sources(a *app, c *canvas, st *usage.Stats) {
	p.title(a, c, "Where this comes from")
	for _, prov := range []string{usage.Claude, usage.Codex, usage.OpenCode} {
		n := p.data.Files[prov]
		text := fmt.Sprintf("%s: %d %s read", prov, n, either(prov == usage.OpenCode, "sessions", "files"))
		if n == 0 {
			text = prov + ": no records found"
		}
		c.put(0, c.h(), runewidth.Truncate(text, c.w, "…"), a.th.muted)
	}
	note := "Other tools are LazyCode's own count. A turn is one answer from a model (an API call) in the tools' own records, and one prompt in LazyCode's. Only counts, models, folders and tool names are read; nothing is kept of what was said."
	for _, l := range wrapText(note, c.w) {
		c.put(0, c.h(), l, a.th.muted)
	}
}

// export writes the numbers on screen as CSV next to the usage log.
func (p *usagePage) export(a *app) {
	st := p.current()
	if st == nil || p.exports == "" {
		a.message = "There's nothing to export yet."
		return
	}
	path := filepath.Join(p.exports, "usage-export.csv")
	os.MkdirAll(p.exports, 0o700) //nolint:errcheck // Creating the file says if it failed.
	f, err := os.Create(path)
	if err != nil {
		a.message = "Couldn't write " + path + ": " + err.Error()
		return
	}
	defer f.Close()
	w := csv.NewWriter(f)
	w.Write([]string{"section", "name", "turns", "input", "output", "cache_read", "cache_write", "cost", "cost_known_turns"}) //nolint:errcheck // Checked by Error below.
	cell := func(section, name string, c usage.Cell) {
		w.Write([]string{section, name, fmt.Sprint(c.Turns), fmt.Sprint(c.Tok.In), fmt.Sprint(c.Tok.Out), fmt.Sprint(c.Tok.CacheRead), fmt.Sprint(c.Tok.CacheWrite), fmt.Sprintf("%.4f", c.Cost), fmt.Sprint(c.CostN)}) //nolint:errcheck
	}
	for _, r := range usage.Sorted(st.Providers, p.measure) {
		cell("provider", r.Name, r.Cell)
	}
	for _, r := range usage.Sorted(st.Models, p.measure) {
		cell("model", r.Name, r.Cell)
	}
	for _, r := range usage.Sorted(st.Projects, p.measure) {
		cell("folder", r.Name, r.Cell)
	}
	for _, d := range st.Days {
		cell("day", d.Date.Format(time.DateOnly), d.Total)
	}
	w.Flush()
	if w.Error() != nil {
		a.message = "Couldn't write " + path
		return
	}
	a.message = "Wrote " + path
}

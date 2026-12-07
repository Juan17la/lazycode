package app

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

// Checkpoints: when a pipeline waits for the user (after the plan, after a step they asked to review,
// after failed tests, and once the work is done) what the step did is shown over the flow, whole and
// scrollable, with what can be done next: approve it, edit the plan, have it done again with a note,
// pause or stop. Esc puts it off, and d opens it again.

// pipeReview is a decision waiting, shown over the flow.
type pipeReview struct {
	step    int
	title   string
	choices []choice
	scroll  int
	height  int // Of the text, as last drawn, for paging.
}

// reviewText is what the review shows: the plan, the step's agents' answers, or every step's after
// the work is done.
func (p *pipeline) reviewText(rv *pipeReview) string {
	st := p.stages[rv.step]
	answers := func(i int) string {
		s := p.stages[i]
		if len(s.agents) == 1 {
			return strings.TrimSpace(s.agents[0].reply())
		}
		var b strings.Builder
		for k, ag := range s.agents {
			fmt.Fprintf(&b, "── Agent %d of %d ──\n%s\n\n", k+1, len(s.agents), strings.TrimSpace(ag.reply()))
		}
		return strings.TrimSpace(b.String())
	}
	switch {
	case st.kind == stPlan:
		return strings.TrimSpace(st.out)
	case p.lastWork(rv.step) && !(st.kind == stTest && p.failed > 0):
		var b strings.Builder
		for i := 1; i <= rv.step; i++ {
			fmt.Fprintf(&b, "━━ %s ━━\n%s\n\n", p.name(i), answers(i))
		}
		return strings.TrimSpace(b.String())
	}
	return answers(rv.step)
}

// reviewKey is a key while a review is shown: scrolling it, or one of its choices. It reports
// whether the key was the review's.
func (a *app) reviewKey(name string) bool {
	p := a.pipe
	rv := p.review
	page := max(1, rv.height-1)
	switch name {
	case "up", "k":
		rv.scroll--
	case "down", "j":
		rv.scroll++
	case "pgup":
		rv.scroll -= page
	case "pgdn", " ", "space":
		rv.scroll += page
	case "home":
		rv.scroll = 0
	case "end":
		rv.scroll = 1 << 30
	case "esc", "l":
		p.review = nil
		a.message = "The decision waits: d in the pipeline shows it again."
	default:
		for _, c := range rv.choices {
			if len(name) == 1 && rune(name[0]) == c.key {
				a.reviewChoose(c)
				return true
			}
		}
		return false
	}
	rv.scroll = max(0, rv.scroll)
	return true
}

// reviewChoose closes the review and does what was chosen.
func (a *app) reviewChoose(c choice) {
	a.pipe.review = nil
	c.run()
}

// drawPipeReview draws the review over the flow: its question, the text, and its choices as buttons.
func (a *app) drawPipeReview(r rect) {
	p := a.pipe
	rv := p.review
	if r.w < 20 || r.h < 8 {
		return
	}
	box := rect{r.x + 1, r.y + 2, r.w - 2, r.h - 2} // Under the steps' names and states, which stay in sight.
	border := a.pipeNeedsYou()
	maxX := box.x + box.w
	clear := strings.Repeat(" ", box.w)
	for y := box.y; y < box.y+box.h; y++ {
		a.put(box.x, y, maxX, clear, a.th.primary)
	}
	edge := strings.Repeat("─", box.w-2)
	a.put(box.x, box.y, maxX, "╭"+edge+"╮", border)
	a.put(box.x+2, box.y, maxX-1, runewidth.Truncate(" ● Review · "+p.name(rv.step)+" ", box.w-4, "…"), border.Bold(true))
	for y := box.y + 1; y < box.y+box.h-1; y++ {
		a.put(box.x, y, maxX, "│", border)
		a.put(maxX-1, y, maxX, "│", border)
	}
	a.put(box.x, box.y+box.h-1, maxX, "╰"+edge+"╯", border)
	in := rect{box.x + 2, box.y + 1, box.w - 4, box.h - 2}

	a.put(in.x, in.y, in.x+in.w, runewidth.Truncate(rv.title, in.w, "…"), a.th.primary.Bold(true))
	text := []rune(p.reviewText(rv))
	if len(text) == 0 {
		text = []rune("(It said nothing.)")
	}
	spans := wrapSpans(text, in.w-1)
	rv.height = max(1, in.h-4)
	rv.scroll = max(0, min(rv.scroll, len(spans)-rv.height))
	for j := 0; j < rv.height && rv.scroll+j < len(spans); j++ {
		sp := spans[rv.scroll+j]
		line := string(text[sp.from:sp.to])
		style := a.th.primary
		if t := strings.TrimSpace(line); strings.HasPrefix(t, "#") || strings.HasPrefix(t, "━━") || strings.HasPrefix(t, "── Agent") {
			style = a.th.accent.Bold(true)
		}
		a.put(in.x, in.y+2+j, in.x+in.w, line, style)
	}
	if len(spans) > rv.height {
		where := fmt.Sprintf(" %d–%d of %d lines ", rv.scroll+1, min(len(spans), rv.scroll+rv.height), len(spans))
		a.put(maxX-2-runewidth.StringWidth(where), box.y+box.h-1, maxX-1, where, border)
	}
	a.hits = append(a.hits, hit{area: rect{in.x, in.y + 2, in.w, rv.height}, wheel: func(d int) { rv.scroll = max(0, rv.scroll+d*3) }})

	x, y := in.x, in.y+in.h-1
	for _, c := range rv.choices {
		label := fmt.Sprintf(" [%c] %s ", c.key, c.label)
		w := runewidth.StringWidth(label)
		if x+w > in.x+in.w {
			break
		}
		style := a.th.accent
		if c.key == 'a' || c.key == 'c' {
			style = a.th.success.Bold(true)
		}
		a.put(x, y, x+w, label, style.Reverse(true))
		a.hits = append(a.hits, hit{area: rect{x, y, w, 1}, click: func(int, int, tcell.ModMask) { a.tabFocused = true; a.reviewChoose(c) }})
		x += w + 1
	}
	if hint := "  ↑↓ PgUp PgDn scroll  Esc later"; x+runewidth.StringWidth(hint) <= in.x+in.w {
		a.put(x, y, in.x+in.w, hint, a.th.muted)
	}
}

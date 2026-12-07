package usage

import (
	"cmp"
	"slices"
	"time"

	"github.com/Juan17la/lazycode/internal/agent"
)

// Range is how far back the numbers go.
type Range int

const (
	Today Range = iota
	Week
	Month
	All
)

// Names are how the ranges read.
var Names = []string{"Today", "7 days", "30 days", "All time"}

// Measure is what is ranked and charted.
type Measure int

const (
	Turns Measure = iota
	Tokens
	Cost
)

// Cell is what something used.
type Cell struct {
	Turns int
	Tok   agent.Tokens
	Cost  float64
	CostN int // The turns whose cost is known.
}

func (c *Cell) add(r Rec) {
	c.Turns += r.N
	c.Tok.Add(r.Tok)
	c.Cost += r.Cost
	c.CostN += r.CostN
}

// Value is the cell by a measure.
func (c Cell) Value(m Measure) float64 {
	switch m {
	case Tokens:
		return float64(c.Tok.Total())
	case Cost:
		return c.Cost
	}
	return float64(c.Turns)
}

// Row is one provider, model, folder or tool, and what it used.
type Row struct {
	Name  string
	Calls int // For a tool, how many times it was called.
	Cell
	Prov string // For a model, the tool it was mostly used in.
}

// Day is one day's use, and by whom.
type Day struct {
	Date   time.Time
	Total  Cell
	ByProv map[string]Cell
}

// Stats is the numbers for a range.
type Stats struct {
	From, To   time.Time // The first and last day, at midnight.
	Total      Cell
	Sessions   int
	Providers  []Row
	Models     []Row
	Projects   []Row
	Tools      []Row
	Days       []Day // Every day from From to To.
	Hours      [24]Cell
	Weekdays   [7]Cell // Monday first.
	ActiveDays int
	Streak     int // Days in a row, up to today (or yesterday, if today hasn't started).
	BestStreak int
	Empty      bool
}

// Start is the first day of a range, at midnight in loc, given today.
func (r Range) start(today time.Time) time.Time {
	switch r {
	case Today:
		return today
	case Week:
		return today.AddDate(0, 0, -6)
	case Month:
		return today.AddDate(0, 0, -29)
	}
	return time.Time{}
}

func midnight(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

// Stats adds up what was used in a range, counting from now.
func (d *Data) Stats(r Range, now time.Time) *Stats {
	loc := d.loc
	now = now.In(loc)
	today := midnight(now)
	from := r.start(today)
	st := &Stats{To: today}
	type key struct{ name, prov string }
	prov, model, proj := map[string]*Row{}, map[key]*Row{}, map[string]*Row{}
	tools := map[string]int{}
	sessions := map[string]bool{}
	byDay := map[time.Time]*Day{}
	active := map[time.Time]bool{}
	row := func(m map[string]*Row, name string) *Row {
		if m[name] == nil {
			m[name] = &Row{Name: name}
		}
		return m[name]
	}
	first := today
	for _, rec := range d.Recs {
		t := time.Unix(rec.T, 0).In(loc)
		day := midnight(t)
		if rec.N > 0 {
			active[day] = true
		}
		if day.After(today) || day.Before(from) {
			continue
		}
		if day.Before(first) {
			first = day
		}
		for _, tool := range rec.Tools {
			tools[tool]++
		}
		if rec.N == 0 {
			continue
		}
		st.Total.add(rec)
		row(prov, rec.Prov).add(rec)
		name := either(rec.Model, "unknown")
		k := key{name, rec.Prov}
		if model[k] == nil {
			model[k] = &Row{Name: name, Prov: rec.Prov}
		}
		model[k].add(rec)
		if rec.Project != "" {
			row(proj, rec.Project).add(rec)
		}
		if rec.Session != "" {
			sessions[rec.Prov+"|"+rec.Session] = true
		}
		dd := byDay[day]
		if dd == nil {
			dd = &Day{Date: day, ByProv: map[string]Cell{}}
			byDay[day] = dd
		}
		dd.Total.add(rec)
		c := dd.ByProv[rec.Prov]
		c.add(rec)
		dd.ByProv[rec.Prov] = c
		st.Weekdays[(int(t.Weekday())+6)%7].add(rec)
		if !rec.DayOnly { // LazyCode's own log has no hour.
			st.Hours[t.Hour()].add(rec)
		}
	}
	st.Empty = st.Total.Turns == 0
	if r == All {
		from = first
	}
	st.From = from
	for day := from; !day.After(today); day = day.AddDate(0, 0, 1) {
		if dd := byDay[day]; dd != nil {
			st.Days = append(st.Days, *dd)
		} else {
			st.Days = append(st.Days, Day{Date: day})
		}
		if byDay[day] != nil {
			st.ActiveDays++
		}
	}
	st.Sessions = len(sessions)
	for _, r := range prov {
		st.Providers = append(st.Providers, *r)
	}
	for _, r := range proj {
		st.Projects = append(st.Projects, *r)
	}
	for _, r := range model {
		st.Models = append(st.Models, *r)
	}
	for name, n := range tools {
		st.Tools = append(st.Tools, Row{Name: name, Calls: n})
	}
	for _, rows := range []*[]Row{&st.Providers, &st.Models, &st.Projects, &st.Tools} {
		*rows = Sorted(*rows, Turns) // Map order isn't an order.
	}
	st.Streak, st.BestStreak = streaks(active, today)
	return st
}

// streaks is the days in a row up to today, or to yesterday if today has no use yet, and the longest.
func streaks(active map[time.Time]bool, today time.Time) (current, best int) {
	days := make([]time.Time, 0, len(active))
	for d := range active {
		days = append(days, d)
	}
	slices.SortFunc(days, func(a, b time.Time) int { return a.Compare(b) })
	run := 0
	for i, d := range days {
		if i > 0 && days[i-1].AddDate(0, 0, 1).Equal(d) {
			run++
		} else {
			run = 1
		}
		best = max(best, run)
	}
	day := today
	if !active[day] {
		day = day.AddDate(0, 0, -1)
	}
	for active[day] {
		current++
		day = day.AddDate(0, 0, -1)
	}
	return current, best
}

// Sorted is rows, the biggest by the measure first (and by turns, then name, to settle a tie).
func Sorted(rows []Row, m Measure) []Row {
	out := slices.Clone(rows)
	slices.SortFunc(out, func(a, b Row) int {
		if a.Calls > 0 || b.Calls > 0 {
			return cmp.Or(cmp.Compare(b.Calls, a.Calls), cmp.Compare(a.Name, b.Name))
		}
		return cmp.Or(cmp.Compare(b.Value(m), a.Value(m)), cmp.Compare(b.Turns, a.Turns), cmp.Compare(a.Name, b.Name))
	})
	return out
}

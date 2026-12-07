package usage

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Juan17la/lazycode/internal/agent"
)

// readLazy is what LazyCode counted itself, in usage.json's daily part (by day, then "tool|model"),
// for the tools that aren't read from their own records. Where LazyCode ran one of those, its own
// count would be the same turns again.
func (s Source) readLazy() []Rec {
	if s.Lazy == "" {
		return nil
	}
	data, err := os.ReadFile(s.Lazy)
	if err != nil {
		return nil
	}
	var log struct {
		Daily map[string]map[string]struct {
			Turns  int          `json:"turns"`
			Tokens agent.Tokens `json:"tokens"`
			Cost   float64      `json:"cost"`
			Tools  int          `json:"tools"`
		} `json:"daily"`
	}
	if json.Unmarshal(data, &log) != nil {
		return nil
	}
	loc := s.Loc
	if loc == nil {
		loc = time.Local
	}
	var recs []Rec
	for day, m := range log.Daily {
		d, err := time.ParseInLocation(time.DateOnly, day, loc)
		if err != nil {
			continue
		}
		for key, u := range m {
			prov, model, _ := strings.Cut(key, "|")
			if slices.Contains([]string{Claude, Codex, OpenCode}, prov) || u.Turns == 0 {
				continue
			}
			r := Rec{T: d.Add(12 * time.Hour).Unix(), Model: model, Tok: u.Tokens, Cost: u.Cost, N: u.Turns, Prov: prov, DayOnly: true}
			if u.Cost > 0 {
				r.CostN = u.Turns
			}
			recs = append(recs, r)
		}
	}
	return recs
}

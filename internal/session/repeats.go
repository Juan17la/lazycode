package session

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
)

// Repeat is a prompt typed more than once in much the same words, so it could be saved and reused.
type Repeat struct {
	Text  string // Its latest wording.
	Count int
}

// Repeats groups prompts that share most of their words, and returns the groups asked at least min
// times, most asked first. prompts are oldest first, so each group keeps its latest wording. Short
// replies ("yes, go on") and slash commands are left out: they're answers, or already saved.
func Repeats(prompts []string, min int) []Repeat {
	type group struct {
		first, last map[string]bool // The words of its first and latest wordings, which a prompt is compared with.
		Repeat
	}
	var groups []*group
	for _, p := range prompts {
		p = strings.TrimSpace(p)
		words := wordSet(p)
		if len(words) < 4 || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "[Request interrupted") { // Claude Code's note.
			continue
		}
		i := slices.IndexFunc(groups, func(g *group) bool { return similar(words, g.first) || similar(words, g.last) })
		if i < 0 {
			groups = append(groups, &group{first: words})
			i = len(groups) - 1
		}
		groups[i].Count++
		groups[i].Text, groups[i].last = p, words
	}
	var out []Repeat
	for _, g := range groups {
		if g.Count >= min {
			out = append(out, g.Repeat)
		}
	}
	slices.SortStableFunc(out, func(l, r Repeat) int { return cmp.Compare(r.Count, l.Count) })
	return out
}

func wordSet(s string) map[string]bool {
	set := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		set[w] = true
	}
	return set
}

// similar is true when at least 60% of the two prompts' words are shared (Jaccard).
func similar(a, b map[string]bool) bool {
	shared := 0
	for w := range a {
		if b[w] {
			shared++
		}
	}
	return shared*10 >= (len(a)+len(b)-shared)*6
}

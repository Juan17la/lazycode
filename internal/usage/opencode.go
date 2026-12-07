package usage

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// loadOpenCode reads OpenCode's newest sessions through its command, as no database driver is wanted.
// A session is read once for each time it was updated. It reports whether anything was read.
func (s Source) loadOpenCode(ctx context.Context, cache, next map[string]*fileEntry, report func(Progress)) bool {
	type session struct {
		id, dir string
		updated int64
	}
	var all []session
	seen := map[string]bool{}
	for _, dir := range s.OpenCodeDirs {
		if seen[dir] {
			continue
		}
		seen[dir] = true
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			continue
		}
		data, err := s.run(ctx, dir, "session", "list", "--format", "json", "-n", fmt.Sprint(maxOpenCode))
		if err != nil {
			continue
		}
		var list []struct {
			ID        string `json:"id"`
			Updated   int64  `json:"updated"`
			Directory string `json:"directory"`
		}
		if json.Unmarshal(data, &list) != nil {
			continue
		}
		for _, x := range list {
			if !slices.ContainsFunc(all, func(o session) bool { return o.id == x.ID }) {
				all = append(all, session{x.ID, either(x.Directory, dir), x.Updated})
			}
		}
	}
	slices.SortFunc(all, func(a, b session) int { return int(b.updated - a.updated) })
	if len(all) > maxOpenCode {
		all = all[:maxOpenCode]
	}
	changed := false
	for i, x := range all {
		if ctx.Err() != nil {
			return changed
		}
		key := "opencode:" + x.id
		if e := cache[key]; e != nil && e.Size == x.updated {
			next[key] = e
			continue
		}
		report(Progress{int64(i), int64(len(all)), "OpenCode"})
		data, err := s.run(ctx, x.dir, "session", "export", x.id)
		if err != nil {
			continue
		}
		next[key] = &fileEntry{Size: x.updated, Prov: OpenCode, Recs: parseOpenCode(bytes.NewReader(data), x.id, x.dir)}
		changed = true
	}
	return changed
}

func (s Source) run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, either2(s.Command, 30*time.Second))
	defer cancel()
	cmd := exec.CommandContext(ctx, s.OpenCodeBin, args...)
	cmd.Dir = dir
	return cmd.Output()
}

func either2(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

type ocTokens struct {
	Input     int `json:"input"`
	Output    int `json:"output"`
	Reasoning int `json:"reasoning"`
	Cache     struct {
		Read  int `json:"read"`
		Write int `json:"write"`
	} `json:"cache"`
}

type ocModel struct {
	ID       string `json:"id"`
	Provider string `json:"providerID"`
}

// parseOpenCode reads `opencode session export`: each assistant message has its model, tokens, cost
// and, as content, its tool calls. An older export has the same in an info and parts.
func parseOpenCode(r io.Reader, id, dir string) []Rec {
	var export struct {
		Info struct {
			Location struct {
				Directory string `json:"directory"`
			} `json:"location"`
			Directory string `json:"directory"`
		} `json:"info"`
		Messages []struct {
			Type    string   `json:"type"`
			Model   *ocModel `json:"model"`
			Tokens  *ocTokens
			Cost    *float64
			Time    struct{ Created int64 } `json:"time"`
			Content []struct {
				Type string `json:"type"`
				Name string `json:"name"`
				Tool string `json:"tool"`
			} `json:"content"`
			// The older shape.
			Info *struct {
				Role       string `json:"role"`
				ModelID    string `json:"modelID"`
				ProviderID string `json:"providerID"`
				Tokens     *ocTokens
				Cost       *float64
				Time       struct{ Created int64 } `json:"time"`
			} `json:"info"`
			Parts []struct {
				Type string `json:"type"`
				Tool string `json:"tool"`
			} `json:"parts"`
		} `json:"messages"`
	}
	if json.NewDecoder(r).Decode(&export) != nil {
		return nil
	}
	dir = either(either(export.Info.Location.Directory, export.Info.Directory), dir)
	var recs []Rec
	for _, m := range export.Messages {
		var model string
		var tok *ocTokens
		var cost *float64
		var created int64
		var tools []string
		switch {
		case m.Type == "assistant" && m.Model != nil:
			model, tok, cost, created = m.Model.Provider+"/"+m.Model.ID, m.Tokens, m.Cost, m.Time.Created
			for _, c := range m.Content {
				if c.Type == "tool" && either(c.Name, c.Tool) != "" {
					tools = append(tools, either(c.Name, c.Tool))
				}
			}
		case m.Info != nil && m.Info.Role == "assistant":
			model, tok, cost, created = m.Info.ProviderID+"/"+m.Info.ModelID, m.Info.Tokens, m.Info.Cost, m.Info.Time.Created
			for _, p := range m.Parts {
				if p.Type == "tool" && p.Tool != "" {
					tools = append(tools, p.Tool)
				}
			}
		default:
			continue
		}
		if tok == nil || created == 0 { // It failed before any model answered.
			continue
		}
		model = strings.TrimPrefix(model, "/")
		rec := Rec{T: created / 1000, Model: model, Project: dir, Session: id, N: 1, Tools: tools}
		rec.Tok.In, rec.Tok.Out, rec.Tok.CacheRead, rec.Tok.CacheWrite = tok.Input, tok.Output+tok.Reasoning, tok.Cache.Read, tok.Cache.Write
		if cost != nil {
			rec.Cost, rec.CostN = *cost, 1
		}
		recs = append(recs, rec)
	}
	return recs
}

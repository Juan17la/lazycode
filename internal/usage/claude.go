package usage

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"time"
)

var (
	hasUsage = []byte(`"usage"`)
	hasTool  = []byte(`"tool_use"`)
)

type claudeLine struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Cwd       string `json:"cwd"`
	SessionID string `json:"sessionId"`
	RequestID string `json:"requestId"`
	UUID      string `json:"uuid"`
	Message   struct {
		ID      string          `json:"id"`
		Model   string          `json:"model"`
		Content json.RawMessage `json:"content"`
		Usage   *struct {
			In         int `json:"input_tokens"`
			Out        int `json:"output_tokens"`
			CacheRead  int `json:"cache_read_input_tokens"`
			CacheWrite int `json:"cache_creation_input_tokens"`
		} `json:"usage"`
	} `json:"message"`
}

// parseClaude reads a Claude Code file. One response is written as several lines, one for each of its
// content blocks, with the same message and request IDs and the same usage (the output grows as it's
// written): they are one record, with the most each gave.
func parseClaude(ctx context.Context, r io.Reader, path string) []Rec {
	var recs []Rec
	index := map[string]int{}
	tools := map[string]bool{} // A tool call written twice counts once.
	session := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	n := 0
	eachLine(r, func(line []byte) bool {
		if n++; n%2000 == 0 && ctx.Err() != nil {
			return false
		}
		if !bytes.Contains(line, hasUsage) {
			return true // Most lines are a prompt, a tool's output or the tool's bookkeeping.
		}
		var l claudeLine
		if json.Unmarshal(line, &l) != nil || l.Type != "assistant" || l.Message.Usage == nil {
			return true
		}
		u := l.Message.Usage
		if l.Message.Model == "" || strings.HasPrefix(l.Message.Model, "<") { // <synthetic>: the tool's own, not a model's.
			return true
		}
		t, err := time.Parse(time.RFC3339Nano, l.Timestamp)
		if err != nil {
			return true
		}
		key := "claude|" + l.Message.ID + "|" + l.RequestID
		if l.Message.ID == "" && l.RequestID == "" {
			key = "claude|u|" + l.UUID
		}
		i, ok := index[key]
		if !ok {
			i = len(recs)
			index[key] = i
			sid := l.SessionID
			if sid == "" {
				sid = session
			}
			recs = append(recs, Rec{Key: key, T: t.Unix(), Model: l.Message.Model, Project: l.Cwd, Session: sid, N: 1})
		}
		rec := &recs[i]
		rec.Tok.In, rec.Tok.Out = max(rec.Tok.In, u.In), max(rec.Tok.Out, u.Out)
		rec.Tok.CacheRead, rec.Tok.CacheWrite = max(rec.Tok.CacheRead, u.CacheRead), max(rec.Tok.CacheWrite, u.CacheWrite)
		if rec.Project == "" {
			rec.Project = l.Cwd
		}
		if bytes.Contains(line, hasTool) {
			var blocks []struct {
				Type string `json:"type"`
				Name string `json:"name"`
				ID   string `json:"id"`
			}
			if json.Unmarshal(l.Message.Content, &blocks) == nil {
				for _, b := range blocks {
					if b.Type == "tool_use" && b.Name != "" && !tools[b.ID+key] {
						tools[b.ID+key] = true
						rec.Tools = append(rec.Tools, b.Name)
					}
				}
			}
		}
		return true
	})
	return recs
}

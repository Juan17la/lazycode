package usage

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"
)

var codexWanted = [][]byte{[]byte("token_count"), []byte("turn_context"), []byte("session_meta"), []byte("function_call"), []byte("custom_tool_call"), []byte("local_shell_call")}

type codexUsage struct {
	In        int `json:"input_tokens"`
	Cached    int `json:"cached_input_tokens"`
	Out       int `json:"output_tokens"`
	Reasoning int `json:"reasoning_output_tokens"`
	Total     int `json:"total_tokens"`
}

// parseCodex reads a Codex file. Each token_count event carries the last response's usage and the
// running total; the same total is written again, and that is not a new response.
func parseCodex(ctx context.Context, r io.Reader, path string) []Rec {
	var recs []Rec
	var model, cwd, last string
	session := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	n := 0
	eachLine(r, func(line []byte) bool {
		if n++; n%2000 == 0 && ctx.Err() != nil {
			return false
		}
		if !slicesContain(line, codexWanted) {
			return true
		}
		var l struct {
			Timestamp string          `json:"timestamp"`
			Type      string          `json:"type"`
			Payload   json.RawMessage `json:"payload"`
		}
		if json.Unmarshal(line, &l) != nil {
			return true
		}
		var p struct {
			Type  string `json:"type"`
			ID    string `json:"id"`
			Cwd   string `json:"cwd"`
			Model string `json:"model"`
			Name  string `json:"name"`
			Info  *struct {
				Total codexUsage `json:"total_token_usage"`
				Last  codexUsage `json:"last_token_usage"`
			} `json:"info"`
		}
		if json.Unmarshal(l.Payload, &p) != nil {
			return true
		}
		t, err := time.Parse(time.RFC3339Nano, l.Timestamp)
		switch {
		case l.Type == "session_meta":
			session, cwd = either(p.ID, session), either(p.Cwd, cwd)
		case l.Type == "turn_context":
			model, cwd = either(p.Model, model), either(p.Cwd, cwd)
		case err != nil:
		case l.Type == "event_msg" && p.Type == "token_count" && p.Info != nil:
			total := fmt.Sprint(p.Info.Total)
			if total == last {
				return true
			}
			last = total
			u := p.Info.Last
			// Cached tokens are part of the input; reasoning is part of the output.
			rec := Rec{Key: "codex|" + l.Timestamp + "|" + total, T: t.Unix(), Model: model, Project: cwd, Session: session, N: 1}
			rec.Tok.In, rec.Tok.CacheRead, rec.Tok.Out = max(0, u.In-u.Cached), u.Cached, u.Out
			recs = append(recs, rec)
		case l.Type == "response_item" && (p.Type == "function_call" || p.Type == "custom_tool_call" || p.Type == "local_shell_call"):
			name := either(p.Name, "shell")
			recs = append(recs, Rec{T: t.Unix(), Model: model, Project: cwd, Session: session, Tools: []string{name}})
		}
		return true
	})
	return recs
}

func slicesContain(line []byte, words [][]byte) bool {
	for _, w := range words {
		if bytes.Contains(line, w) {
			return true
		}
	}
	return false
}

func either(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

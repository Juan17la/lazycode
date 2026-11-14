package app

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

// runFakeClaude plays `claude -p` with stream JSON, as far as the chat uses it: "approve" asks to run
// a tool first, and "slow" works until it's interrupted.
func runFakeClaude() {
	out := json.NewEncoder(os.Stdout)
	say := func(v string) { fmt.Println(v) }
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		var m struct {
			Type    string `json:"type"`
			Request struct {
				Subtype string `json:"subtype"`
			} `json:"request"`
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		}
		json.Unmarshal(in.Bytes(), &m) //nolint:errcheck // The test sends what it knows.
		switch {
		case m.Request.Subtype == "initialize":
			say(`{"type":"control_response","response":{"subtype":"success","request_id":"lc-1","response":{"models":[{"value":"default"},{"value":"opus"}]}}}`)
			say(`{"type":"system","subtype":"init","model":"fake-model","permissionMode":"default","slash_commands":["review","init"]}`)
		case m.Request.Subtype == "interrupt":
			say(`{"type":"user","message":{"role":"user","content":[{"type":"text","text":"[Request interrupted by user]"}]}}`)
			say(`{"type":"result","subtype":"error_during_execution","is_error":true}`)
		case m.Request.Subtype == "set_permission_mode":
			say(`{"type":"system","subtype":"status","permissionMode":"acceptEdits"}`)
		case m.Type == "control_response":
			say(`{"type":"user","message":{"role":"user","content":[{"tool_use_id":"t1","type":"tool_result","content":"ran it"}]}}`)
			say(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"approved done"}]}}`)
			say(`{"type":"result","subtype":"success","total_cost_usd":0.5}`)
		case m.Type == "user" && m.Message.Content == "approve":
			say(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"make test"}}]}}`)
			say(`{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"make test"}}}`)
		case m.Type == "user" && m.Message.Content == "slow":
			say(`{"type":"stream_event","event":{"delta":{"type":"text_delta","text":"thinking hard"}}}`)
		case m.Type == "user":
			out.Encode(map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "text", "text": "echo: " + m.Message.Content}},
				"usage": map[string]int{"input_tokens": 50000}}}) //nolint:errcheck // Stdout.
			say(`{"type":"result","subtype":"success","total_cost_usd":0.25,"modelUsage":{"fake-model":{"contextWindow":200000}}}`)
		}
	}
	os.Exit(0)
}

func TestNativeChat(t *testing.T) {
	u := withTool(t, "claude", nil)
	u.alt('a')
	u.press("n")
	u.wait("Start a session")
	u.press("Claude Code")
	u.key(tcell.KeyEnter)
	u.wait("fake-model · default")
	u.wait("Ask, @ for a file")

	u.sendLine("hello") // Into the composer, and the answer in the chat.
	u.wait("echo: hello")
	u.wait("25% of 200K context · $0.25")

	u.sendLine("approve")
	u.wait("Bash asks to run: make test")
	u.press("y")
	u.wait("approved done")
	u.wait("Allowed once")

	u.key(tcell.KeyBacktab)
	u.wait("fake-model · acceptEdits")

	u.press("/re") // The tool's commands.
	u.wait("/review")
	u.key(tcell.KeyTab)
	u.key(tcell.KeyCtrlU)

	u.sendLine("slow")
	u.wait("thinking hard")
	u.sendLine("later") // Queued while it works.
	u.wait("queued: later")
	u.key(tcell.KeyEsc)
	u.key(tcell.KeyEsc)
	u.wait("[Request interrupted by user]")
	u.wait("echo: later") // The queue goes once the turn has stopped.
	if strings.Contains(u.text(), "queued: later") {
		t.Fatal("still queued")
	}
}

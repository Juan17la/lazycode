package agent

import (
	"strings"
	"testing"
)

// The lines are cut down from a real `claude -p` stream (2.1.325), so a protocol change shows here.
const transcript = `{"type":"system","subtype":"hook_started","hook_id":"x"}
{"type":"control_response","response":{"subtype":"success","request_id":"lc-1","response":{"models":[{"value":"default"},{"value":"opus"}]}}}
{"type":"system","subtype":"init","model":"claude-haiku-5-5","permissionMode":"default","slash_commands":["init","review"]}
{"type":"stream_event","event":{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Do"}}}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"echo hi > out.txt","description":"Write"}}],"usage":{"input_tokens":2,"cache_creation_input_tokens":100,"cache_read_input_tokens":900}}}
{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"echo hi > out.txt"},"permission_suggestions":[{"type":"addRules"}]}}
{"type":"user","message":{"role":"user","content":[{"tool_use_id":"t1","type":"tool_result","content":"(Bash completed with no output)","is_error":false}]}}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Done."}]}}
{"type":"system","subtype":"status","status":null,"permissionMode":"plan"}
{"type":"user","message":{"role":"user","content":[{"type":"text","text":"[Request interrupted by user]"}]}}
{"type":"result","subtype":"error_during_execution","is_error":true,"total_cost_usd":0}
{"type":"result","subtype":"success","is_error":false,"total_cost_usd":0.25,"result":"ok","modelUsage":{"claude-sonnet-5-5":{"contextWindow":1000000}}}`

type sink struct{ strings.Builder }

func (sink) Close() error { return nil }

func TestParseClaude(t *testing.T) {
	var out sink
	c := &Claude{in: &out}
	var got []Event
	for _, l := range strings.Split(transcript, "\n") {
		got = append(got, c.parse([]byte(l))...)
	}
	kinds := []Kind{Init, Init, Delta, ToolCall, Usage, Approval, ToolResult, Text, Mode, UserEcho, Done, Done}
	if len(got) != len(kinds) {
		t.Fatalf("%d events: %+v", len(got), got)
	}
	for i, k := range kinds {
		if got[i].Kind != k {
			t.Fatalf("event %d is %v, want %v: %+v", i, got[i].Kind, k, got[i])
		}
	}
	if got[0].Models[1] != "opus" || got[1].Model != "claude-haiku-5-5" || got[1].Commands[1] != "review" {
		t.Fatalf("init: %+v %+v", got[0], got[1])
	}
	if got[3].Input != "echo hi > out.txt" || got[4].Context != 1002 || got[5].ID != "r1" || got[8].Mode != "plan" {
		t.Fatalf("%+v", got[3:9])
	}
	if got[10].IsError || got[11].Window != 1000000 || got[11].Cost != 0.25 {
		t.Fatal("an interrupt isn't an error, and the window and cost are read")
	}

	c.Answer("r1", true, true)
	if s := out.String(); !strings.Contains(s, `"behavior":"allow"`) || !strings.Contains(s, `"updatedInput":{"command":"echo hi`) || !strings.Contains(s, `"updatedPermissions":[{"type":"addRules"}]`) {
		t.Fatalf("answer: %s", s)
	}
}

func TestClaudeArgs(t *testing.T) {
	got := strings.Join(ClaudeArgs("claude", "id1", true, "plan", "opus", "high"), " ")
	if !strings.Contains(got, "--permission-prompt-tool stdio --permission-mode plan --resume id1 --model opus --effort high") {
		t.Fatal(got)
	}
}

// Claude Code 2.1.332 gives each window's use apart, and no utilization at the top: the fullest window
// is the plan's limit.
func TestRateLimitByWindow(t *testing.T) {
	c := &Claude{in: &sink{}}
	line := `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","resetsAt":1795737600,"rateLimitType":"five_hour","unifiedWindows":{"five_hour":{"utilization":0.42,"resetsAt":1795737600,"status":"allowed"},"seven_day":{"utilization":0.66,"resetsAt":1795849200,"status":"allowed"}}}}`
	got := c.parse([]byte(line))
	if len(got) != 1 || got[0].Limit == nil {
		t.Fatalf("%+v", got)
	}
	if l := got[0].Limit; l.Kind != "seven_day" || l.Used < 65.9 || l.Used > 66.1 || l.Resets != 1795849200 {
		t.Fatalf("%+v", *l)
	}
}

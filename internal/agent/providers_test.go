package agent

import (
	"slices"
	"testing"
)

func TestSpecLine(t *testing.T) {
	s := Spec{Command: "gemini", Args: []string{"{options}", "--output-format", "stream-json", "-p", "{prompt}"},
		ModelArgs: []string{"-m", "{model}"}, ResumeArgs: []string{"--resume", "{session}"}, PermArgs: []string{"--approval-mode", "yolo"}}
	got := s.line("hi", "gemini-pro", "", "abc")
	want := []string{"gemini", "--resume", "abc", "-m", "gemini-pro", "--approval-mode", "yolo", "--output-format", "stream-json", "-p", "hi"}
	if !slices.Equal(got, want) {
		t.Fatalf("%v", got)
	}
	// No model or session: their arguments go. No {options}: the rest go first.
	s.Args = []string{"--message={prompt}"}
	if got := s.line("hi", "", "", ""); !slices.Equal(got, []string{"gemini", "--approval-mode", "yolo", "--message=hi"}) {
		t.Fatalf("%v", got)
	}
}

func TestParseGemini(t *testing.T) {
	x := &Exec{}
	var events []Event
	for _, line := range []string{
		`{"type":"init","session_id":"s-1","model":"gemini-pro"}`,
		`{"type":"message","role":"user","content":"hi"}`,
		`{"type":"message","role":"assistant","content":"Let me ","delta":true}`,
		`{"type":"message","role":"assistant","content":"look.","delta":true}`,
		`{"type":"tool_use","tool_name":"run_shell_command","tool_id":"t1","parameters":{"command":"ls"}}`,
		`{"type":"tool_result","tool_id":"t1","status":"success","output":"a.go"}`,
		`{"type":"message","role":"assistant","content":"Done.","delta":true}`,
		`{"type":"result","status":"success","stats":{}}`,
	} {
		events = append(events, parseGemini([]byte(line), x)...)
	}
	events = append(events, flushText(x)...)
	kinds := []Kind{Session, Text, ToolCall, ToolResult, Text}
	if len(events) != len(kinds) {
		t.Fatalf("%+v", events)
	}
	for i, e := range events {
		if e.Kind != kinds[i] {
			t.Fatalf("event %d: %+v", i, e)
		}
	}
	if events[1].Text != "Let me look." || events[2].Tool != "Bash" || events[2].Input != "ls" || events[4].Text != "Done." || x.session != "s-1" {
		t.Fatalf("%+v", events)
	}
	if got := parseGemini([]byte(`{"type":"result","status":"error","error":{"message":"quota"}}`), x); len(got) != 1 || got[0].Kind != Done || !got[0].IsError {
		t.Fatalf("%+v", got)
	}
}

func TestParseText(t *testing.T) {
	x := &Exec{}
	parseText([]byte("first line\n"), x)
	parseText([]byte("second\n"), x)
	if got := flushText(x); len(got) != 1 || got[0].Text != "first line\nsecond" {
		t.Fatalf("%+v", got)
	}
	if got := flushText(x); got != nil {
		t.Fatal("flushed twice")
	}
}

func TestModelLabel(t *testing.T) {
	for _, c := range [][4]string{
		{"opus", "Opus", "Opus 5.5 · Most capable for complex work", "Opus 5.5 (opus)"},
		{"default", "Default (recommended)", "Opus 5.5 · Best for most tasks", "Opus 5.5 (default)"},
		{"sonnet", "Sonnet 5", "", "Sonnet 5 (sonnet)"},
		{"haiku", "Haiku", "Fast and light", "Haiku"},
		{"x", "", "", "x"},
	} {
		if got := ModelLabel(c[0], c[1], c[2]); got != c[3] {
			t.Errorf("%v: %q", c, got)
		}
	}
}

func TestOpenCodeModel(t *testing.T) {
	for _, c := range [][3]string{
		{"openai/gpt-5", "high", "openai/gpt-5#high"},
		{"openai/gpt-5#low", "high", "openai/gpt-5#low"}, // Given in the model: it wins.
		{"", "high", ""}, // A variant needs a model.
		{"openai/gpt-5", "", "openai/gpt-5"},
	} {
		if got := OpenCodeModel(c[0], c[1]); got != c[2] {
			t.Errorf("%v: %q", c, got)
		}
	}
}

func TestOpenCodeSession(t *testing.T) {
	x := StartOpenCode("opencode", "/tmp", "", nil, "", "", "", func(Event) {})
	if got := x.args("hi"); slices.Contains(got, "--session") {
		t.Fatalf("the first message names no session: %v", got)
	}
	line := []byte(`{"type":"text","sessionID":"ses_abc","part":{"text":"hello"}}`)
	evs := parseOpenCode(line, x)
	if len(evs) != 2 || evs[0].Kind != Session || evs[0].ID != "ses_abc" || evs[1].Kind != Text {
		t.Fatalf("%+v", evs)
	}
	// Told once: the same ID again, and another run's, change nothing.
	if evs := parseOpenCode(line, x); len(evs) != 1 || evs[0].Kind != Text {
		t.Fatalf("%+v", evs)
	}
	if evs := parseOpenCode([]byte(`{"type":"text","sessionID":"ses_other","part":{"text":"x"}}`), x); len(evs) != 1 || x.session != "ses_abc" {
		t.Fatalf("%+v %q", evs, x.session)
	}
	if got := x.args("hi"); !slices.Equal(got[:5], []string{"opencode", "run", "--format", "json", "--session"}) || got[5] != "ses_abc" {
		t.Fatalf("%v", got)
	}
	// After a restart, the saved ID is used from the first message and no event is made.
	y := StartOpenCode("opencode", "/tmp", "ses_saved", nil, "", "", "", func(Event) {})
	if got := y.args("hi"); !slices.Contains(got, "ses_saved") {
		t.Fatalf("%v", got)
	}
	if evs := parseOpenCode(line, y); len(evs) != 1 {
		t.Fatalf("%+v", evs)
	}
}

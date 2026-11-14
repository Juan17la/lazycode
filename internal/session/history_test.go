package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestClaudeHistory(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "-work", "abc.jsonl"),
		`{"type":"queue-operation"}`,
		`{"type":"user","cwd":"/work","isMeta":true,"message":{"role":"user","content":"<command-name>/init</command-name>"}}`,
		`{"type":"user","cwd":"/work","message":{"role":"user","content":"Fix the login\nplease"}}`,
		`{"type":"assistant","cwd":"/work","message":{"role":"assistant","content":[{"type":"thinking"},{"type":"text","text":"Done."},{"type":"tool_use","name":"Bash"}]}}`,
		`{"type":"user","cwd":"/work","message":{"role":"user","content":[{"type":"tool_result","content":"ok"}]}}`,
		`{"type":"custom-title","customTitle":"Login fix"}`)
	write(t, filepath.Join(root, "-work", "empty.jsonl"), `{"type":"queue-operation"}`)
	all := ClaudeHistory(root)
	if len(all) != 1 || all[0].ID != "abc" || all[0].Dir != "/work" || all[0].Title != "Login fix" {
		t.Fatalf("%+v", all)
	}
	turns, err := Read(all[0])
	if err != nil {
		t.Fatal(err)
	}
	want := []Turn{{"user", "Fix the login\nplease"}, {"assistant", "Done."}, {"tool", "Bash"}}
	if len(turns) != len(want) {
		t.Fatalf("%+v", turns)
	}
	for i := range want {
		if turns[i] != want[i] {
			t.Fatalf("%d: %+v", i, turns[i])
		}
	}
}

func TestCodexHistory(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "2026", "11", "14", "rollout-x.jsonl"),
		`{"type":"session_meta","payload":{"id":"c0dex","cwd":"/work"}}`,
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>x</environment_context>"}]}}`,
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Add search"}]}}`,
		`{"type":"response_item","payload":{"type":"function_call","name":"shell"}}`,
		`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Added."}]}}`)
	all := CodexHistory(root)
	if len(all) != 1 || all[0].ID != "c0dex" || all[0].Title != "Add search" || all[0].Dir != "/work" {
		t.Fatalf("%+v", all)
	}
	turns, _ := Read(all[0])
	if len(turns) != 3 || turns[1] != (Turn{"tool", "shell"}) || turns[2].Text != "Added." {
		t.Fatalf("%+v", turns)
	}
}

func TestOpenCodeExport(t *testing.T) {
	turns, err := parseOpenCode(strings.NewReader(`{"info":{},"messages":[{"type":"user","text":"Hi"},{"type":"assistant","content":[{"type":"text","text":"Hello"},{"type":"tool","tool":"read"}]},{"type":"idle"}]}`))
	if err != nil || len(turns) != 3 || turns[0] != (Turn{"user", "Hi"}) || turns[2] != (Turn{"tool", "read"}) {
		t.Fatalf("%+v %v", turns, err)
	}
}

package app

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Juan17la/lazycode/internal/agent"
	"github.com/Juan17la/lazycode/internal/session"
	"github.com/gdamore/tcell/v2"
)

// runFakeClaude plays `claude -p` with stream JSON, as far as the chat uses it: "approve" asks to run
// a tool first, and "slow" works until it's interrupted.
func runFakeClaude() {
	out := json.NewEncoder(os.Stdout)
	say := func(v string) { fmt.Println(v) }
	in := bufio.NewScanner(os.Stdin)
	edit := "" // The file an allowed edit writes.
	for in.Scan() {
		var m struct {
			Type    string `json:"type"`
			Request struct {
				Subtype string `json:"subtype"`
			} `json:"request"`
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			Response struct {
				Response struct {
					UpdatedInput struct {
						Answers map[string]string `json:"answers"`
					} `json:"updatedInput"`
				} `json:"response"`
			} `json:"response"`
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
		case m.Type == "control_response" && len(m.Response.Response.UpdatedInput.Answers) > 0:
			a := m.Response.Response.UpdatedInput.Answers
			out.Encode(map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "content": []any{ //nolint:errcheck // Stdout.
				map[string]any{"type": "text", "text": "got " + a["Which color?"] + " and " + a["Which sizes?"]}}}})
			say(`{"type":"result","subtype":"success"}`)
		case m.Type == "user" && m.Message.Content == "ask":
			say(`{"type":"control_request","request_id":"q1","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion","input":{"questions":[` +
				`{"question":"Which color?","header":"Color","multiSelect":false,"options":[{"label":"Red","description":"warm"},{"label":"Blue","description":"cool"}]},` +
				`{"question":"Which sizes?","header":"Size","multiSelect":true,"options":[{"label":"S"},{"label":"M"},{"label":"L"}]}]}}}`)
		case m.Type == "control_response" && edit != "":
			os.WriteFile(edit, []byte("one\nTWO\nthree\n"), 0o644) //nolint:errcheck // The test checks the file.
			edit = ""
			say(`{"type":"user","message":{"role":"user","content":[{"tool_use_id":"e1","type":"tool_result","content":"edited"}]}}`)
			say(`{"type":"result","subtype":"success"}`)
		case m.Type == "user" && strings.HasPrefix(m.Message.Content, "edit "):
			edit = strings.TrimPrefix(m.Message.Content, "edit ")
			out.Encode(map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "content": []any{ //nolint:errcheck // Stdout.
				map[string]any{"type": "tool_use", "id": "k1", "name": "TaskCreate", "input": map[string]string{"subject": "Fix the second line"}},
				map[string]any{"type": "tool_use", "id": "e1", "name": "Edit", "input": map[string]string{"file_path": edit}},
			}}})
			say(`{"type":"control_request","request_id":"r2","request":{"subtype":"can_use_tool","tool_name":"Edit","input":{}}}`)
		case m.Type == "control_response":
			say(`{"type":"user","message":{"role":"user","content":[{"tool_use_id":"t1","type":"tool_result","content":"ran it"}]}}`)
			say(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"approved done"}]}}`)
			say(`{"type":"result","subtype":"success","total_cost_usd":0.5}`)
		case m.Type == "user" && m.Message.Content == "approve":
			say(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"rm -rf build"}}]}}`)
			say(`{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"rm -rf build"}}}`)
		case m.Type == "user" && m.Message.Content == "slow":
			say(`{"type":"stream_event","event":{"delta":{"type":"text_delta","text":"thinking hard"}}}`)
		case m.Type == "user" && strings.HasPrefix(m.Message.Content, "You are implementation agent"): // Asks first, as a real one does.
			say(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"go build"}}]}}`)
			say(`{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"go build"}}}`)
		case m.Type == "user" && strings.HasPrefix(m.Message.Content, "You are test agent"):
			say(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"all checks ran\nVERDICT: PASS"}]}}`)
			say(`{"type":"result","subtype":"success"}`)
		case m.Type == "user":
			out.Encode(map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "text", "text": "echo: " + m.Message.Content}},
				"usage": map[string]int{"input_tokens": 50000}}}) //nolint:errcheck // Stdout.
			say(`{"type":"result","subtype":"success","total_cost_usd":0.25,"modelUsage":{"fake-model":{"contextWindow":200000}}}`)
		}
	}
	os.Exit(0)
}

// openChat opens a pipeline's agent as a Claude Code chat, the one thread that's shown as a chat.
func (u *ui) openChat(a *app) {
	u.t.Helper()
	done := make(chan bool)
	a.post(func() {
		h, _ := a.harness("Claude Code")
		id, _ := session.NewID()
		e := &sessionEntry{Session: session.Session{ID: id, Name: "Pipeline test", Harness: "Claude Code", Dir: u.dir, Created: time.Now(), Pipeline: "pipeline"}}
		if a.startThread(e, h) {
			a.sessions.entries = append(a.sessions.entries, e)
			a.selectEntry(e)
		}
		close(done)
	})
	<-done
	u.wait("Ask, @ for a file")
}

func TestNativeChat(t *testing.T) {
	u, a := withToolApp(t, "claude", nil)
	u.openChat(a)
	u.wait("fake-model · default effort") // The model and the effort, the default too.
	u.wait("Ask, @ for a file")

	u.sendLine("hello") // Into the composer, and the answer in the chat.
	u.wait("echo: hello")
	u.wait("25% context · $0.25 · 1 turn") // The usage bar, once there's a first message.
	u.sendLine("/stats")                   // Drops the usage down, and Esc puts it away.
	u.wait("Usage · Esc closes")
	u.wait("This thread · Claude Code")
	u.key(tcell.KeyEscape)

	u.sendLine("approve")
	u.wait("Bash asks to run: rm -rf build")
	u.press("y")
	u.wait("approved done")
	u.wait("Allowed once")

	u.key(tcell.KeyBacktab)
	u.wait("⏵⏵ accept edits · Shift+Tab") // On the composer's edge too.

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

func TestChatChanges(t *testing.T) {
	u, a := withToolApp(t, "claude", nil)
	file := t.TempDir() + "/notes.txt"
	if err := os.WriteFile(file, []byte("one\ntwo\nthree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	u.openChat(a)
	u.wait("Ask, @ for a file")

	u.sendLine("edit " + file)
	u.wait("Edit asks to run")
	u.press("y")
	u.wait("Changes (1)") // The sidebar lists the file and the agent's list.
	u.wait("○ Fix the second line")
	u.wait("1 to do")

	u.clickOn("M notes.txt") // The file in the sidebar shows its diff.
	u.wait("+TWO")
	u.wait("-two")
	for range 3 { // Down to the added line, and comment on it.
		u.key(tcell.KeyDown)
	}
	u.press("c")
	u.wait("Comment on")
	u.sendLine("why upper case?")
	u.wait("Sent.")
	u.key(tcell.KeyEsc) // Back to the chat, where the comment went with its line.
	u.wait(", line 2:") // The path before it wraps, wherever its length says.
	u.wait("+TWO")
	u.wait("echo: About")

	u.clickOn("◆") // Undo puts it back, once confirmed.
	u.clickOn("Undo Turn…")
	u.wait("Undo back to before")
	u.key(tcell.KeyEnter)
	u.wait("Put 1 file back")
	u.press("y")
	u.wait("Put back 1 file to before turn 1.")
	if data, _ := os.ReadFile(file); string(data) != "one\ntwo\nthree\n" {
		t.Fatalf("not put back: %q", data)
	}
	u.sendLine("next") // The tool is told with the next message.
	u.wait("echo: (I undid your edits from turn 1")
}

func TestParallelThreads(t *testing.T) {
	gitEnv(t)
	u := withTool(t, "plain", map[string]string{"a.txt": "a\n"})
	u.git("init", "-q")
	u.git("add", ".")
	u.git("commit", "-q", "-m", "first")
	u.alt('a')
	u.press("w") // A thread in its own worktree, on a new branch.
	u.wait("Start in a new worktree")
	u.press("Claude Code")
	u.key(tcell.KeyEnter)
	u.wait("Branch for the worktree:")
	u.key(tcell.KeyEnter)
	u.wait("⎇ lazycode/claude-code-1")
	u.wait("tool args: --session-id") // In Claude Code's own screen.
	wt := filepath.Join(filepath.Dir(u.dir), filepath.Base(u.dir)+".worktrees", "lazycode-claude-code-1")
	if _, err := os.Stat(filepath.Join(wt, "a.txt")); err != nil {
		t.Fatal("no worktree:", err)
	}

	u.clickOn("◆") // The thread's terminal, in its folder: Alt+T goes to the tool in its screen.
	u.clickOn("Thread Terminal")
	u.wait("Terminal · ")
	u.sendLine("pwd")
	u.wait(filepath.Base(wt))
	u.alt('t')
	u.waitGone("Terminal · ")

	if err := os.WriteFile(filepath.Join(wt, "b.txt"), []byte("b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	u.clickOn("◆")
	u.clickOn("Commit Thread…")
	u.wait("Commit everything changed in")
	u.sendLine("thread work")
	u.wait("Committed.")
	u.clickOn("◆")
	u.clickOn("Merge Thread Back")
	u.wait("Merge lazycode/claude-code-1 into")
	u.press("y")
	u.wait("Merged lazycode/claude-code-1")
	if _, err := os.Stat(filepath.Join(u.dir, "b.txt")); err != nil {
		t.Fatal("not merged back:", err)
	}
}

func TestChatQuestions(t *testing.T) {
	u, a := withToolApp(t, "claude", nil)
	u.openChat(a)
	u.wait("Ask, @ for a file")

	u.sendLine("ask")
	u.wait("◆ Color: (1 of 2) Which color?")
	u.wait("[2] Blue · cool")
	u.wait("A number answers, n declines")
	u.press("2")
	u.wait("◆ Size: (2 of 2) Which sizes?")
	u.press("1")
	u.press("3")
	u.wait("[3] ☑ L")
	u.key(tcell.KeyEnter)
	u.wait("got Blue and S, L")
	u.wait("Answered: Blue; S, L")
}

func TestChatScrolledUpHoldsStill(t *testing.T) {
	c := &chat{}
	if first := c.place(100, 20); first != 80 {
		t.Fatalf("following the end shows from %d", first)
	}
	if first := c.place(110, 20); first != 90 { // New text scrolls in.
		t.Fatalf("following the end shows from %d", first)
	}
	c.scroll = 30 // Scrolled up, reading from line 60.
	c.place(110, 20)
	if first := c.place(150, 20); first != 60 {
		t.Fatalf("40 new lines moved the view to %d", first)
	}
	c.scroll = 0
	if first := c.place(150, 20); first != 130 {
		t.Fatalf("back at the end, it shows from %d", first)
	}
}

func TestChatShadesMessagesAndCode(t *testing.T) {
	a := &app{th: themeFor("dark")}
	c := &chat{items: []*chatItem{
		{kind: ciUser, text: "make it faster"},
		{kind: ciText, text: "Here:\n```go\nfunc f() {}\n```\nDone."},
	}}
	lines := a.chatLines(&sessionEntry{}, c, "claude", 60)
	var mine, code int
	for _, l := range lines {
		if strings.Contains(l.text, "```") {
			t.Errorf("a fence shows: %q", l.text)
		}
		switch l.fill {
		case a.th.mine:
			mine++
		case a.th.code:
			code++
		}
	}
	if mine != 3 { // A line of room, the message, a line of room.
		t.Errorf("%d lines on the user's shade", mine)
	}
	if code != 3 { // The language, the code, the bottom.
		t.Errorf("%d lines on code's shade", code)
	}
	if a.th.mine == a.th.bg || a.th.code == a.th.bg || a.th.mine == a.th.code {
		t.Error("the shades don't stand apart")
	}
}

func TestThreadHeaderButtons(t *testing.T) {
	u, a := withToolApp(t, "claude", nil)
	u.screen.SetSize(170, 45)
	u.openChat(a)
	u.wait("fake-model")

	u.clickOn("× Close") // Asleep, and off the screen, but still on the list.
	u.wait("Closed ")
	u.wait("No thread open. Pick one from the list")

	u.clickOn("⛓ Pipeline ") // The header's button, not the sidebar's tab.
	u.wait("⛓ New pipeline")
	u.alt('q') // Alt+Q closes what's open here, as its × does.
	u.waitGone("⛓ New pipeline")

	u.screen.SetSize(80, 25) // Narrow: the buttons shrink to their icons, and still work.
	u.post(tcell.NewEventResize(80, 25))
	u.waitGone("✚ New thread")
	u.clickOn("⛓  ") // The header's, not the sidebar's tab.
	u.wait("◇ Plan")
}

// An agent the pipeline no longer needs has its tool stopped, for its memory, and keeps its chat. What's
// sent to it starts the tool again on the same conversation.
func TestParkedChatKeepsItsChatAndStartsAgain(t *testing.T) {
	u, a := withToolApp(t, "claude", nil)
	u.openChat(a)
	u.sendLine("hello")
	u.wait("echo: hello")
	var drv agent.Driver
	u.onUI(a, func() {
		e := a.sessions.cur
		drv = e.chat.drv
		e.parkChat()
		if e.chat.drv != nil || e.status != session.Sleeping {
			t.Errorf("still running: %v %v", e.chat.drv, e.status)
		}
	})
	u.waitGone("stopped.") // The stopped tool's exit isn't shown as a crash.
	u.sendLine("again")
	u.wait("echo: again")
	u.wait("echo: hello") // The same chat.
	u.onUI(a, func() {
		if d := a.sessions.cur.chat.drv; d == nil || d == drv {
			t.Error("not started again")
		}
	})
}

func TestToolOutputIsClipped(t *testing.T) {
	big := strings.Repeat("é", maxResult)
	got := clip(big)
	if len(got) > maxResult+64 || !strings.HasSuffix(got, "KB more, not kept") || !utf8.ValidString(got) {
		t.Fatalf("clipped to %d bytes: %q", len(got), got[len(got)-40:])
	}
	if clip("short") != "short" {
		t.Fatal("clipped a short one")
	}
}

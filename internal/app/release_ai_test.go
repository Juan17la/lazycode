package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Juan17la/lazycode/internal/session"
	"github.com/gdamore/tcell/v2"
)

// Release checks, part four: AI threads and bots, with the fake tool standing in for a real one.

// withForkingTool is withTool, with a tool that can fork a thread.
func withForkingTool(t *testing.T, past []session.Past) *ui {
	t.Helper()
	tool, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if past != nil {
		old := readHistory
		t.Cleanup(func() { readHistory = old })
		readHistory = func(dirs []string) []session.Past {
			out := make([]session.Past, len(past))
			for i, p := range past {
				p.Dir = dirs[0]
				out[i] = p
			}
			return out
		}
	}
	t.Setenv("LAZYCODE_TEST_TOOL", "stay")
	dir := workDir(t, map[string]string{"a.txt": "x\n"})
	root := filepath.Dir(dir)
	t.Setenv("LocalAppData", filepath.Join(root, "cache"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(root, "cache"))
	return preparedTweaked(t, dir, map[string]string{"config.toml": fmt.Sprintf(`
[[harness]]
name = "Fake"
command = %q
start_args = ["--session-id", "{id}"]
resume_args = ["--resume", "{id}"]
fork_args = ["--fork", "{from}", "--session-id", "{id}"]
`, tool)}, func(*app) {})
}

// A thread starts, forks into a second with its history, and / finds either by name.
func TestThreadForkAndSearch(t *testing.T) {
	u := withForkingTool(t, nil)
	u.startFake()
	u.key(tcell.KeyCtrlBackslash) // To the sidebar, on the new thread.
	u.press("f")
	u.wait("tool args: --fork ")
	u.wait("Fork of")

	u.key(tcell.KeyCtrlBackslash)
	u.press("/")
	u.wait("Find a thread")
	u.press("Fork of")
	u.key(tcell.KeyEnter)
	u.waitGone("Find a thread")
	u.wait("--fork ")
}

// History: / finds a past session, shows its chat read-only, and f forks it.
func TestPastSessionSearchAndFork(t *testing.T) {
	file := filepath.Join(t.TempDir(), "past-7.jsonl")
	if err := os.WriteFile(file, []byte(`{"type":"user","message":{"role":"user","content":"Speed up the import"}}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Batch the inserts."}]}}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	u := withForkingTool(t, []session.Past{{Harness: "Fake", ID: "past-7", Title: "Speed up the import", Path: file, Updated: time.Now()}})
	u.alt('a')
	u.wait("History (1)")
	u.press("/")
	u.wait("Find a thread")
	u.press("speed")
	u.key(tcell.KeyEnter)
	u.wait("Batch the inserts.")
	u.wait("Read only")
	u.press("f")
	u.wait("tool args: --fork past-7 --session-id")
}

// / with nothing to find says so, rather than an empty list.
func TestThreadSearchWithNothing(t *testing.T) {
	u := withForkingTool(t, nil)
	u.alt('a')
	u.wait("No threads yet")
	u.press("/")
	u.wait("No threads or history yet.")
}

// Several threads run at once and each keeps its own screen.
func TestSeveralThreadsKeepTheirOwnScreens(t *testing.T) {
	u := withForkingTool(t, nil)
	u.screen.SetSize(120, 40)
	u.startFake()
	u.until(func() bool { return u.threadArgs() != "" })
	first := u.threadArgs()
	u.startFake()
	u.until(func() bool { return u.threadArgs() != "" && u.threadArgs() != first })
	second := u.threadArgs()
	u.wait("Threads 2")
	u.key(tcell.KeyCtrlBackslash) // To the list, on the second.
	u.clickInList("Fake 1")       // The first, numbered once there are two.
	u.until(func() bool { return u.threadArgs() == first })
	u.clickInList("Fake 2") // Its row, not the title above the open thread.
	u.until(func() bool { return u.threadArgs() == second })
}

// Bots: e makes an override file of a built-in bot, d copies all of it, x deletes either, and the
// gallery reads them back each time.
func TestBotEditDuplicateAndReset(t *testing.T) {
	u := start(t, map[string]string{"a.txt": "x\n"})
	u.screen.SetSize(120, 40)
	bot := filepath.Join(u.dir, ".lazycode", "bots", "architect.md")

	u.run("bots")
	u.wait("10 teammates")
	u.key(tcell.KeyHome) // Architect.
	u.press("x")
	u.wait("is the built-in one already")

	u.press("e")
	u.wait(`extends = "architect"`) // Open in the editor.
	data, err := os.ReadFile(bot)
	if err != nil || !strings.Contains(string(data), `extends = "architect"`) {
		t.Fatalf("override file: %q, %v", data, err)
	}
	u.shortcut("ctrl+end")
	u.press("Always draw the diagram first.")
	u.shortcut("ctrl+s")
	u.wait("Saved architect.md")

	u.shortcut("alt+b")
	u.wait("10 teammates") // Still ten: it changed Architect, it didn't add one.
	u.key(tcell.KeyHome)
	u.press("x")
	u.wait("Delete ")
	u.press("y")
	// Not the message: the open tab's "changed on disk" notice can replace it.
	u.until(func() bool { _, err := os.Stat(bot); return os.IsNotExist(err) })

	u.press("d")
	u.wait("now replaces Architect")
	data, err = os.ReadFile(bot)
	if err != nil || strings.Contains(string(data), "extends") || len(data) < 200 {
		t.Fatalf("duplicate should hold the whole bot: %q, %v", data, err)
	}
	u.shortcut("alt+b")
	u.wait("10 teammates")
	u.key(tcell.KeyHome)
	u.press("x")
	u.press("y")
	u.wait("Deleted architect.md.")
}

// A bot file with mistakes is reported, and the rest of the gallery still loads.
func TestBrokenBotFileDoesNotHideTheOthers(t *testing.T) {
	u := start(t, map[string]string{"a.txt": "x\n"})
	u.screen.SetSize(120, 40)
	dir := filepath.Join(u.dir, ".lazycode", "bots")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "broken.md"), []byte("+++\nname = \n+++\nrole"), 0o644); err != nil {
		t.Fatal(err)
	}
	u.run("bots")
	u.wait("teammates")
	u.wait("Architect")
	u.wait("broken.md")
}

// clickInList clicks text where it's listed under the sidebar's heading, the last place it shows.
func (u *ui) clickInList(text string) {
	u.t.Helper()
	u.wait(text)
	lines := strings.Split(u.text(), "\n")
	for y := len(lines) - 1; y >= 0; y-- {
		if i := strings.Index(lines[y], text); i >= 0 {
			u.click(len([]rune(lines[y][:i])), y)
			return
		}
	}
}

// threadArgs is what the open thread's tool was started with, from its screen. The rest of that screen
// line is the sidebar, which changes as rows are selected.
func (u *ui) threadArgs() string {
	_, args, _ := strings.Cut(u.lineWith("tool args: --session-id"), "tool args:")
	args = strings.TrimSpace(args)
	// The tool's output can arrive in pieces, so a session ID shorter than a UUID isn't all there yet.
	if f := strings.Fields(args); len(f) == 0 || len(f[len(f)-1]) != 36 {
		return ""
	}
	return args
}

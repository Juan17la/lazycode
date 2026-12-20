package app

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

// usageFixtures writes a few days of Claude Code and Codex records under the test's home.
func usageFixtures(t *testing.T, u *ui) {
	t.Helper()
	home := filepath.Dir(u.dir)
	claude := filepath.Join(home, ".claude", "projects", "-work")
	codex := filepath.Join(home, ".codex", "sessions", "2026", "11", "20")
	for _, d := range []string{claude, codex} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var b strings.Builder
	for day := range 12 {
		n := time.Now().AddDate(0, 0, -day) // Noon, so that no day's hour is another day.
		at := time.Date(n.Year(), n.Month(), n.Day(), 12, 0, 0, 0, time.Local)
		for i := range 3 {
			ts := at.Add(time.Duration(i) * time.Minute).UTC().Format(time.RFC3339Nano)
			model := []string{"claude-opus-5-5", "claude-sonnet-4-5-20250929"}[i%2]
			fmt.Fprintf(&b, `{"type":"assistant","timestamp":%q,"cwd":"/work/app","sessionId":"s%d","requestId":"r%d-%d","message":{"id":"m%d-%d","model":%q,"content":[{"type":"tool_use","id":"t%d-%d","name":"Bash"}],"usage":{"input_tokens":10,"output_tokens":%d,"cache_read_input_tokens":1000,"cache_creation_input_tokens":50}}}`+"\n",
				ts, day, day, i, day, i, model, day, i, 100+i*10*day)
		}
	}
	os.WriteFile(filepath.Join(claude, "s1.jsonl"), []byte(b.String()), 0o644) //nolint:errcheck // Checked by the page.
	var c strings.Builder
	n := time.Now()
	ts := time.Date(n.Year(), n.Month(), n.Day(), 12, 0, 0, 0, time.Local).UTC().Format(time.RFC3339Nano)
	fmt.Fprintf(&c, `{"timestamp":%q,"type":"turn_context","payload":{"model":"gpt-5","cwd":"/work/other"}}`+"\n", ts)
	for i := range 4 {
		fmt.Fprintf(&c, `{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":%d},"last_token_usage":{"input_tokens":500,"cached_input_tokens":200,"output_tokens":50,"total_tokens":550}}}}`+"\n", ts, 550*(i+1))
	}
	os.WriteFile(filepath.Join(codex, "rollout-a.jsonl"), []byte(c.String()), 0o644) //nolint:errcheck
}

// usageUI starts the app with fixtures under its home, and opens the page at a size.
func usageUI(t *testing.T, w, h int, fixtures bool) *ui {
	t.Helper()
	u := start(t, map[string]string{"a.txt": "x\n"})
	if fixtures {
		usageFixtures(t, u)
	}
	u.screen.SetSize(w, h)
	u.run("usage")
	u.wait("Rank by")
	return u
}

func (u *ui) lineWith(text string) string {
	for _, l := range strings.Split(u.text(), "\n") {
		if strings.Contains(l, text) {
			return l
		}
	}
	return ""
}

func TestUsagePageAt80x24(t *testing.T) {
	u := usageUI(t, 80, 24, true)
	u.wait("Providers")
	for _, want := range []string{"Claude Code", "Codex", "USAGE", "Today", "30 days", "All time", "turns", "tokens", "streak"} {
		u.wait(want)
	}
	if strings.Contains(u.text(), "Activity per day") {
		t.Error("the chart is below the first screen at 80x24")
	}
	// It scrolls: down to the end, and back.
	u.key(tcell.KeyEnd)
	u.wait("Where this comes from")
	u.wait("end")
	u.key(tcell.KeyHome)
	u.waitGone("Where this comes from")
	u.key(tcell.KeyPgDn)
	u.wait("Activity per day")
	u.key(tcell.KeyHome)
	u.wheel(10, 10, tcell.WheelDown)
	u.waitGone("Providers · by turns") // Three rows down.
	// Esc closes it, and Alt+U opens it again.
	u.key(tcell.KeyEsc)
	u.waitGone("Rank by")
	u.alt('u')
	u.wait("Rank by")
	u.alt('u')
	u.waitGone("Rank by")
}

func TestUsagePageAt140x40(t *testing.T) {
	u := usageUI(t, 140, 40, true)
	for _, want := range []string{"Activity per day", "Hours of the day", "Days of the week", "Folders", "Tools used most", "Where this comes from", "Bash", "claude-sonnet-4-5", "gpt-5", "Nov"[:0] + "Calendar"} {
		if want == "Calendar" {
			continue // Not for a week.
		}
		u.wait(want)
	}
	if l := u.lineWith("Providers"); !strings.Contains(l, "Models") {
		t.Errorf("two columns: Providers and Models share a line:\n%s", u.text())
	}
	u.press("3")
	u.wait("Calendar")
	u.wait("Mon")
	// What colour doesn't carry is in the text: the legend names each tool.
	if !strings.Contains(u.text(), "█ Claude Code") {
		t.Errorf("no legend:\n%s", u.text())
	}
}

func TestUsageRangesByKeyAndClick(t *testing.T) {
	u := usageUI(t, 100, 40, true)
	u.wait("21 turns") // 7 days: three a day for Claude Code.
	u.press("1")
	u.wait("3 turns")
	u.wait("4 turns") // Codex, today.
	u.key(tcell.KeyRight)
	u.wait("21 turns")
	u.press("3")
	u.wait("36 turns")
	u.key(tcell.KeyLeft)
	u.wait("21 turns")
	u.key(tcell.KeyLeft)
	u.wait("3 turns") // Today again: it wraps.
	u.key(tcell.KeyLeft)
	u.wait("36 turns") // All time.
	u.clickOn("7 days")
	u.wait("21 turns")
	u.clickOn(" Today ")
	u.wait("4 turns")
	u.clickOn("30 days")
	u.wait("36 turns")
	// What ranks: key and click.
	u.wait("by turns")
	u.press("m")
	u.wait("by tokens")
	u.wait("tokens")
	u.clickOn(" Cost ")
	u.wait("by cost")
	u.wait("no cost")
	u.clickOn(" Turns ")
	u.wait("by turns")
}

func TestUsagePageEmpty(t *testing.T) {
	u := usageUI(t, 80, 24, false)
	u.wait("Nothing used")
	u.wait("Try a longer range")
	u.press("4")
	u.wait("yet")
}

func TestUsagePageReadsWhileShowing(t *testing.T) {
	u := start(t, map[string]string{"a.txt": "x\n"})
	u.screen.SetSize(90, 30)
	u.run("usage")
	u.wait("Nothing used")
	// It reads again on r, and picks up what was written meanwhile.
	usageFixtures(t, u)
	u.press("r")
	u.wait("Providers")
	u.wait("Claude Code")
}

func TestUsagePageExports(t *testing.T) {
	u := usageUI(t, 100, 30, true)
	u.wait("Claude Code")
	u.press("e")
	u.wait("Wrote ")
	data, err := os.ReadFile(u.lineCSV(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"section,name,turns", "provider,Claude Code,21,", "model,gpt-5,4,", "folder,/work/app,21,"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("no %q in\n%s", want, data)
		}
	}
}

// lineCSV is the export's path. The message is cut at the screen's edge when the path is long, as
// Windows temp folders are, so the file is looked for under what shows.
func (u *ui) lineCSV(t *testing.T) string {
	t.Helper()
	_, shown, _ := strings.Cut(u.lineWith("Wrote "), "Wrote ")
	found := ""
	filepath.WalkDir(filepath.Dir(strings.TrimSpace(shown)), func(p string, d fs.DirEntry, err error) error { //nolint:errcheck // Not found fails below.
		if err == nil && d.Name() == "usage-export.csv" {
			found = p
			return fs.SkipAll
		}
		return nil
	})
	if found == "" {
		t.Fatalf("no usage-export.csv under %q", shown)
	}
	return found
}

func TestUsageShadesTellToolsApart(t *testing.T) {
	p := &usagePage{provs: []string{"Claude Code", "Codex", "OpenCode", "Gemini"}}
	seen := map[string]bool{}
	for _, prov := range p.provs {
		seen[p.shade(prov)] = true
	}
	if len(seen) != 4 {
		t.Errorf("shades %v", seen)
	}
}

func TestUsageIsInTheMenusAndKeys(t *testing.T) {
	u := start(t, map[string]string{"a.txt": "x\n"})
	u.clickOn("◆")
	u.wait("Usage…")
	u.clickOn("Usage…")
	u.wait("Rank by")
	u.key(tcell.KeyEsc)
	u.waitGone("Rank by")
	u.alt('m')
	u.wait("Orchestrator")
	u.clickOn("Orchestrator")
	u.wait("Threads")
	u.wait("▤")
	u.clickOn("▤")
	u.wait("Rank by")
}

package app

import (
	"time"

	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestPipeline(t *testing.T) {
	u := withTool(t, "claude", nil)
	u.screen.SetSize(170, 45)
	u.alt('a')
	u.clickOn("◆")
	u.clickOn("  Pipeline") // The menu's, not the ⛓ Pipeline button in the header.
	u.wait("Setting up in")
	u.key(tcell.KeyEnter)
	u.wait("The prompt, for Plan:")
	u.sendLine("count calls")
	u.key(tcell.KeyRight)
	u.press("+") // Two implementation agents, the second at its own effort and on its own task.
	u.press("e")
	u.wait("Effort")
	u.press("high")
	u.key(tcell.KeyEnter)
	u.wait("default · high")
	u.key(tcell.KeyEnter)
	u.wait("task (optional)")
	u.sendLine("the counter")
	u.press("a") // A second Test column after Implement.
	u.wait("Add a column after Implement")
	u.press("Test")
	u.key(tcell.KeyEnter)
	u.wait("Test 2")
	u.press("r")
	u.wait("The plan is ready")
	u.wait("echo: You are the planning agent")
	u.wait("- Part 2: the counter")
	u.press("a")
	u.wait("Needs you: Implement") // Each implementer asks to run a command, answered from the pipeline.
	u.wait("Bash asks to run: go build")
	u.press("y")
	u.waitCount("✓ done", 2)
	u.press("y")
	u.wait("Approve it for the report?") // Both implemented, both tests passed, the docs were written.
	u.waitCount("✓ pass", 2)
	u.press("a")
	u.wait("Done")
	u.wait("echo: You are the reporting agent")
	for range 4 { // Every agent is a thread of its own: Enter on one opens it.
		u.key(tcell.KeyLeft)
	}
	u.key(tcell.KeyDown)
	u.key(tcell.KeyEnter)
	u.wait("Pipeline Implement #2")
}

func TestVerdictAndJunctions(t *testing.T) {
	for reply, want := range map[string]bool{"ok\nVERDICT: PASS": true, "**VERDICT: pass**": true, "VERDICT: FAIL": false, "say VERDICT: PASS or FAIL": false, "": false} {
		if passed(reply) != want {
			t.Errorf("passed(%q) = %v", reply, !want)
		}
	}
	if junction(true, true, true, true) != '┼' || junction(false, true, false, true) != '┌' || junction(true, false, true, false) != '┘' {
		t.Error("wrong junction")
	}
}

func TestPeriod(t *testing.T) {
	now := time.Date(2026, 11, 18, 10, 0, 0, 0, time.Local)
	for _, c := range []struct {
		t    time.Time
		want int
	}{{now.Add(-time.Hour), 0}, {now.Add(-12 * time.Hour), 1}, {now.AddDate(0, 0, -5), 2}, {now.AddDate(0, 0, -20), 3}, {now.AddDate(-1, 0, 0), 4}} {
		if got := period(c.t, now); got != c.want {
			t.Errorf("period(%v) = %s, want %s", c.t, periods[got], periods[c.want])
		}
	}
}

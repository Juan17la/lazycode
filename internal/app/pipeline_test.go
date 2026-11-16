package app

import (
	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestPipeline(t *testing.T) {
	u := withTool(t, "claude", nil)
	u.alt('a')
	u.clickOn("◆")
	u.clickOn("Pipeline")
	u.wait("Setting up in")
	u.key(tcell.KeyEnter)
	u.wait("The prompt, for Plan:")
	u.sendLine("count calls")
	u.key(tcell.KeyRight)
	u.press("+") // Two implementation agents.
	u.waitCount("○ w…", 6)
	u.press("r")
	u.wait("The plan is ready")
	u.wait("echo: You are the planning agent")
	u.press("a")
	u.wait("Approve it for the report?") // Both implemented, the test passed, the docs were written.
	u.wait("✓ p…│") // The test agent passed.
	u.press("a")
	u.wait("Done")
	u.wait("echo: You are the reporting agent")
	for range 3 { // Every agent is a thread of its own: Enter on one opens it.
		u.key(tcell.KeyLeft)
	}
	u.key(tcell.KeyDown)
	u.key(tcell.KeyEnter)
	u.wait("Pipeline Implement 2")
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

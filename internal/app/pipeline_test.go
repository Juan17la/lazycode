package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

func TestPipeline(t *testing.T) {
	u, state := withToolApp(t, "claude", nil)
	u.screen.SetSize(170, 48)
	skill := filepath.Join(u.dir, ".claude", "skills", "demo")
	if err := os.MkdirAll(skill, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: demo\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	u.alt('a')
	u.clickOn("◆")
	u.clickOn("  Pipeline") // The menu's, not the ⛓ Pipeline button in the header.
	u.wait("⛓ New pipeline")
	u.wait("+ Add skill") // The skills panel, under the flow.
	u.key(tcell.KeyEnter) // Writes the prompt in place, under the flow.
	u.press("count calls")
	u.key(tcell.KeyEnter) // A new line, not saving.
	u.press("and log them")
	u.key(tcell.KeyEsc)
	u.wait("⛓ count calls")
	u.key(tcell.KeyRight)
	u.press("+") // Two implementation agents, the second at its own effort. Plan gives them their tasks.
	u.wait("Agents [−] 2 [+]")
	u.wait("Agent 2 of 2")
	u.press("eee")
	u.wait("high ▾")
	u.wait("task from the plan")
	u.press("a") // An Optimize step after Implement.
	u.wait("Add a step after Implement")
	u.press("Optimize")
	u.key(tcell.KeyEnter)
	u.wait("↯ Optimize")
	u.key(tcell.KeyTab) // Settings, then Skills: Optimize uses the demo skill.
	u.key(tcell.KeyTab)
	u.press(" ") // + Add skill lists what Claude Code has.
	u.wait("/demo")
	u.key(tcell.KeyEnter)
	u.wait("/demo") // Now the agent's.
	u.key(tcell.KeyEsc)
	u.key(tcell.KeyRight)
	u.key(tcell.KeyRight) // Document, which goes.
	u.press("x")
	u.wait("Remove the Document step and its agents?")
	u.press("y")
	u.waitGone("✎ Document")
	u.key(tcell.KeyTab) // A pipeline asks before commands by default, so its approvals can be seen.
	u.key(tcell.KeyUp)
	u.wait("Ask for commands")
	u.key(tcell.KeyEsc)
	for range 4 { // To Plan.
		u.key(tcell.KeyLeft)
	}
	u.wait("The planner is told this pipeline") // Plan's brief has the pipeline's shape, before it runs.
	u.wait("Agent 2: Claude Code, default model, high effort, Part 2")
	u.press("r")
	u.wait("The plan is ready") // Shown whole over the flow, to approve.
	// Plan is done, so its tool is stopped, for its memory. Its chat stays.
	u.onUI(state, func() {
		if e := state.pipe.stages[0].agents[0].e; e.chat == nil || e.chat.drv != nil {
			t.Error("Plan's tool still runs, or its chat is gone")
		}
	})
	u.wait("Review · Plan")
	u.wait("[a] Approve")
	u.wait("[e] Edit")
	u.wait("● your call") // Plan waits for the user, and says so on its step.
	u.press("a")
	u.wait("Needs you: Implement") // Each implementer asks to run a command, answered from the pipeline.
	u.wait("Bash asks to run: go build")
	u.wait("● Implement #2   needs you") // The sidebar has both, so each y has a request to answer.
	u.press("y")
	u.wait("Needs you: Implement #2")
	u.press("y")
	u.wait("Implement is done") // Implement is reviewed before the next step, by default.
	u.wait("── Agent 2 of 2 ──")
	u.press("a")
	u.wait("Approve it for the report?") // Both implemented, it was optimized, and the test passed.
	u.wait("━━ Optimize ━━")             // What every step did, to review.
	u.press("l")                         // Later, to look around first: Optimize was told to use its skill.
	u.waitCount("✓ pass", 1)
	u.key(tcell.KeyLeft)
	u.wait("Use these skills where they help: /demo.")
	u.press("d")
	u.wait("Approve it for the report?")
	u.press("a")
	u.wait("✓ Done")

	u.key(tcell.KeyTab) // Talking to Report in its chat: its question answered with words of my own.
	u.sendLine("ask")
	u.wait("Which color?")
	u.sendLine("Green")
	u.wait("Which sizes?")
	u.press("2")
	u.key(tcell.KeyEnter)
	u.wait("got Green and M")
	u.key(tcell.KeyEsc)

	for range 3 { // Every agent is a thread of its own: Enter on one opens it.
		u.key(tcell.KeyLeft)
	}
	u.key(tcell.KeyDown)
	u.key(tcell.KeyEnter)
	u.wait("Pipeline Implement #2")
}

// A paused pipeline is kept when LazyCode closes, and goes on from there when it's resumed. Its
// agents' routine commands run without asking.
func TestPipelinePausesAndResumesAfterRestart(t *testing.T) {
	u := withTool(t, "claude", nil)
	u.screen.SetSize(170, 48)
	u.alt('a')
	u.clickOn("◆")
	u.clickOn("  Pipeline")
	u.wait("⛓ New pipeline")
	u.key(tcell.KeyEnter)
	u.press("count calls")
	u.key(tcell.KeyEsc)
	u.key(tcell.KeyTab) // Only critical calls ask: building runs without asking.
	u.key(tcell.KeyUp)
	u.key(tcell.KeyRight)
	u.wait("Only critical")
	u.key(tcell.KeyEsc)
	u.press("r")
	u.wait("The plan is ready")
	u.press("p") // Pause, from the decision.
	u.wait("⏸ Paused at a decision after Plan")
	u.wait("▶ Resume")
	u.key(tcell.KeyEsc)
	u.run("q")
	u.quit()

	later := launch(t, u.dir)
	later.screen.SetSize(170, 48)
	later.post(tcell.NewEventResize(170, 48))
	later.alt('a')
	later.wait("⏸ Paused at a decision") // Shown from the start, as its agents aren't threads to go back to.
	later.wait("▶ Resume")
	later.wait("⛓ Pipelines 1") // In the sidebar's tab.
	later.key(tcell.KeyTab)     // The pipeline has the keys.
	later.wait("⛓ count calls")
	later.press("p")
	later.wait("The plan is ready") // Asked again, where it paused.
	later.press("a")
	later.wait("Implement is done")
	later.press("a")
	later.wait("Approve it for the report?") // go build ran without asking: it isn't critical.
	later.press("l")
	later.key(tcell.KeyLeft)
	later.key(tcell.KeyLeft)
	later.wait("Allowed: build, test and lint")
}

// A field takes several lines, with Enter, and moves its cursor. The text box over everything saves
// with Ctrl+S, and clears when saved empty.
func TestTextField(t *testing.T) {
	f := newField("ab")
	key := func(k tcell.Key, r rune, mods tcell.ModMask) { f.edit(tcell.NewEventKey(k, r, mods)) }
	key(tcell.KeyEnter, 0, 0)
	key(tcell.KeyRune, 'c', 0)
	f.lines = wrapSpans(f.text, 40)
	key(tcell.KeyUp, 0, 0) // The same column on the line above: between a and b.
	key(tcell.KeyRune, 'X', 0)
	if f.String() != "aXb\nc" {
		t.Fatalf("got %q", f.String())
	}

	a := &app{}
	saved := "old"
	a.askText("Title", "", "something", func(text string) { saved = text })
	a.handleBoxKey(tcell.NewEventKey(tcell.KeyEnter, 0, 0)) // A new line, not saving.
	if a.box == nil {
		t.Fatal("Enter saved")
	}
	a.handleBoxKey(tcell.NewEventKey(tcell.KeyCtrlU, 0, tcell.ModCtrl))
	a.handleBoxKey(tcell.NewEventKey(tcell.KeyCtrlS, 0, tcell.ModCtrl))
	if saved != "" || a.box != nil {
		t.Fatalf("not cleared: %q", saved)
	}
	if got := wrapSpans([]rune("one two three"), 8); !slices.Equal(got, []span{{0, 8}, {8, 13}}) {
		t.Errorf("wrapped %v", got)
	}
	if got := wrapSpans([]rune("a\n"), 8); !slices.Equal(got, []span{{0, 1}, {2, 2}}) {
		t.Errorf("wrapped %v", got)
	}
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

// A step takes more than five agents, from Other in its Agents menu, and its column scrolls when
// they don't fit, saying how many are hidden above and below. The Permission row has four choices,
// and Personalize sets each kind of call.
func TestPipelineManyAgentsAndPermission(t *testing.T) {
	u := withTool(t, "claude", nil)
	u.screen.SetSize(170, 40)
	u.alt('a')
	u.clickOn("◆")
	u.clickOn("  Pipeline")
	u.wait("⛓ New pipeline")
	u.key(tcell.KeyRight) // Implement.
	u.key(tcell.KeyTab)
	for range 3 { // Provider, Model, Effort, then Agents.
		u.key(tcell.KeyDown)
	}
	u.key(tcell.KeyEnter)
	u.wait("5 agents")
	u.clickOn("Other…")
	u.wait("How many agents")
	u.press("2")
	u.key(tcell.KeyCtrlS)
	u.wait("Agents [−] 12 [+]")
	u.wait("▼")
	u.wait("more")
	u.key(tcell.KeyEsc)
	for range 11 { // Down to the last: the column follows.
		u.key(tcell.KeyDown)
	}
	u.wait("Agent 12 of 12")
	u.wait("▲")

	u.key(tcell.KeyTab)
	u.key(tcell.KeyDown) // From Agents to Review, then Permission.
	u.key(tcell.KeyDown)
	u.key(tcell.KeyEnter)
	u.wait("Only critical")
	u.wait("Allow everything")
	u.clickOn("Personalize…")
	u.wait("Databases and migrations")
	u.clickOn("Databases and migrations")
	u.wait("✗ deny") // Ask, then deny.
	u.key(tcell.KeyEsc)
	u.wait("Personalized")
}

// Report can be taken away: the pipeline ends once the work is approved. The plan can be edited
// before it's approved.
func TestPipelineWithoutReport(t *testing.T) {
	u := withTool(t, "claude", nil)
	u.screen.SetSize(170, 48)
	u.alt('a')
	u.clickOn("◆")
	u.clickOn("  Pipeline")
	u.wait("⛓ New pipeline")
	u.key(tcell.KeyEnter)
	u.press("count calls")
	u.key(tcell.KeyEsc)
	for range 4 {
		u.key(tcell.KeyRight)
	}
	u.wait("≡ Report")
	u.press("x")
	u.wait("Remove the Report step and its agents?")
	u.press("y")
	u.waitGone("≡ Report")
	u.key(tcell.KeyTab) // All in: nothing asks.
	u.key(tcell.KeyUp)
	u.key(tcell.KeyRight)
	u.key(tcell.KeyRight)
	u.wait("Allow everything")
	u.key(tcell.KeyEsc)
	u.press("r")
	u.wait("Review · Plan")
	u.press("e")
	u.wait("Edit the plan")
	u.key(tcell.KeyCtrlU)
	u.press("## Step 2: Implement")
	u.key(tcell.KeyEnter)
	u.press("Write count.go")
	u.key(tcell.KeyCtrlS)
	u.wait("Write count.go") // The edited plan, shown again to approve.
	u.press("a")
	u.wait("Implement is done")
	u.press("a")
	u.wait("Approve it to finish?")
	u.press("a")
	u.wait("✓ Done")
}

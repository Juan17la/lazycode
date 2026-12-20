package bots

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestBuiltin(t *testing.T) {
	s := Load()
	if len(s.Errs) > 0 {
		t.Fatal(s.Errs)
	}
	var ids []string
	for _, b := range s.Bots {
		ids = append(ids, b.ID)
		if b.Name == "" || len(b.Badge) != 2 || b.Summary == "" || len(b.Starters) == 0 || !strings.HasPrefix(b.Prompt, "# Your role") {
			t.Errorf("%s is incomplete: %+v", b.ID, b)
		}
	}
	if !slices.Equal(ids, order) {
		t.Errorf("order %v, want %v", ids, order)
	}
	if !strings.Contains(s.Team, "{branch}") || strings.Contains(s.Team, "+++") {
		t.Errorf("team rules not read: %q", s.Team[:min(80, len(s.Team))])
	}
}

func TestOverrides(t *testing.T) {
	user, project := t.TempDir(), t.TempDir()
	write(t, user, "qa.md", "+++\nextends = \"qa\"\ntool = \"Codex\"\nworktree = false\n+++\n")
	write(t, project, "qa.md", "+++\nextends = \"qa\"\nmodel = \"m1\"\n+++\nUse Vitest.\n")
	write(t, project, "mobile.md", "+++\nname = \"Mobile\"\n+++\n# Your role: Mobile\n")
	write(t, project, "team.md", "House rules for {project}.")
	write(t, project, "bad.md", "+++\nname = \n+++\n")
	write(t, project, "lost.md", "+++\nextends = \"nobody\"\n+++\n")
	write(t, project, "mode.md", "+++\nmode = \"yolo\"\n+++\n")

	s := Load(user, project)
	if len(s.Errs) != 3 {
		t.Errorf("want 3 errors (bad header, unknown extends, bad mode), got %v", s.Errs)
	}
	qa := s.Find("qa")
	if qa.Tool != "Codex" || qa.Model != "m1" || qa.Worktree || qa.Name != "QA engineer" {
		t.Errorf("qa merged wrong: %+v", qa)
	}
	if !strings.HasPrefix(qa.Prompt, "# Your role: QA engineer") || !strings.HasSuffix(qa.Prompt, "# Also\n\nUse Vitest.") {
		t.Errorf("qa prompt: …%s", qa.Prompt[len(qa.Prompt)-60:])
	}
	if qa.Path != filepath.Join(project, "qa.md") {
		t.Errorf("path %q", qa.Path)
	}
	m := s.Find("mobile")
	if m == nil || m.Badge != "MO" || m.Mode != "edit" || s.Bots[len(s.Bots)-1].ID != "mobile" {
		t.Errorf("new bot: %+v", m)
	}
	if s.Find("bad") != nil || s.Find("lost") != nil || s.Find("mode") != nil {
		t.Error("a broken file was kept")
	}
	got := s.Prompt(m, Vars{Project: "shop", Task: "Add login"})
	if got != "House rules for shop.\n\n# Your role: Mobile\n\n# The task\n\nAdd login" {
		t.Errorf("prompt %q", got)
	}
}

func TestVarsAndArgs(t *testing.T) {
	v := Vars{Project: "p", Branch: "bots/x", Task: "t"}
	if got := v.Expand("{project} {branch} {base} {task}"); got != "p bots/x (none) t" {
		t.Errorf("expand %q", got)
	}
	b := &Bot{Mode: "plan", Model: "opus", Args: []string{"--x"}}
	args, ok := b.CommandArgs("Mine", "/usr/bin/claude", "-go")
	if !ok || !slices.Equal(args, []string{"--model", "opus", "--permission-mode", "plan", "--x", "--", "-go"}) {
		t.Errorf("claude %v", args)
	}
	b.Mode = "ask"
	if args, _ := b.CommandArgs("Claude Code", "/opt/wrap.sh", "p"); slices.Contains(args, "--permission-mode") {
		t.Errorf("ask mode should leave the tool's default: %v", args)
	}
	if args, ok := b.CommandArgs("OpenCode", "opencode", "p"); !ok || !slices.Equal(args, []string{"--x", "--prompt", "p"}) {
		t.Errorf("opencode %v", args)
	}
	if args, ok := b.CommandArgs("Aider", "aider", "p"); ok || !slices.Equal(args, []string{"--x"}) {
		t.Errorf("unknown tool %v %v", args, ok)
	}
}

func TestFileRoundTrip(t *testing.T) {
	dir := t.TempDir()
	all := Load()
	qa := all.Find("qa")
	write(t, dir, "qa2.md", File(qa))
	again := Load(dir)
	got := again.Find("qa2")
	if got == nil || got.Name != qa.Name || got.Prompt != qa.Prompt || got.Worktree != qa.Worktree || !slices.Equal(got.Starters, qa.Starters) {
		t.Fatalf("round trip: %+v", got)
	}
}

// TestEdgeFiles covers the files a user is likely to get slightly wrong.
func TestEdgeFiles(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "empty-head.md", "+++\n+++\n# Your role: Empty head\n")
	write(t, dir, "bom.md", "\ufeff+++\nname = \"Bom\"\n+++\nBody")
	write(t, dir, "crlf.md", "+++\r\nname = \"Crlf\"\r\n+++\r\nLine one\r\nLine two\r\n")
	write(t, dir, "ñandú.md", "+++\nsummary = \"x\"\n+++\nBody")
	write(t, dir, "a-strict.md", "+++\nextends = \"z-base\"\n+++\nStricter.") // Extends a bot later in the same folder.
	write(t, dir, "z-base.md", "+++\nname = \"Base\"\nmode = \"plan\"\n+++\nBase body.")
	write(t, dir, "loop1.md", "+++\nextends = \"loop2\"\n+++\n")
	write(t, dir, "loop2.md", "+++\nextends = \"loop1\"\n+++\n")
	write(t, dir, "typo.md", "+++\nworktee = true\n+++\n")
	write(t, dir, "open.md", "+++\nname = \"Open\"\nBody without a closing line")
	write(t, dir, ".md", "+++\nname = \"No id\"\n+++\n")

	s := Load(dir)
	if b := s.Find("empty-head"); b == nil || b.Prompt != "# Your role: Empty head" {
		t.Errorf("an empty header should be fine: %+v", b)
	}
	if b := s.Find("bom"); b == nil || b.Name != "Bom" || b.Prompt != "Body" {
		t.Errorf("a byte order mark should be skipped: %+v", b)
	}
	if b := s.Find("crlf"); b == nil || b.Name != "Crlf" || b.Prompt != "Line one\nLine two" {
		t.Errorf("CRLF: %+v", b)
	}
	if b := s.Find("ñandú"); b == nil || b.Badge != "ÑA" {
		t.Errorf("badge from a non-ASCII name: %+v", b)
	}
	if b := s.Find("a-strict"); b == nil || b.Name != "Base" || b.Mode != "plan" || b.Prompt != "Base body.\n\n# Also\n\nStricter." {
		t.Errorf("extends a later file: %+v", b)
	}
	for _, id := range []string{"loop1", "loop2", "typo", "open", ""} {
		if s.Find(id) != nil {
			t.Errorf("%q should have been left out", id)
		}
	}
	joined := fmt.Sprint(s.Errs)
	for _, want := range []string{"loop1", "loop2", "worktee", "closing", "no name"} {
		if !strings.Contains(joined, want) {
			t.Errorf("no error mentions %q: %s", want, joined)
		}
	}
}

// TestPromptVars checks a task is never expanded twice or dropped, and blank parts don't leave gaps.
func TestPromptVars(t *testing.T) {
	s := Set{Team: "Branch {branch}.", Bots: []Bot{{ID: "x", Prompt: "On {project}."}}}
	got := s.Prompt(&s.Bots[0], Vars{Project: "p", Task: "Use {branch} literally"})
	if got != "Branch (none).\n\nOn p.\n\n# The task\n\nUse {branch} literally" {
		t.Errorf("prompt %q", got)
	}
	s.Team = "  \n"
	if got := s.Prompt(&s.Bots[0], Vars{Task: "t"}); strings.HasPrefix(got, "\n") || !strings.HasPrefix(got, "On .") {
		t.Errorf("blank team rules left a gap: %q", got)
	}
}

// TestArgsEveryTool checks every known tool gets the prompt as one argument, last, even one that
// starts with a dash, and that a wrapper script is recognised by its harness name.
func TestArgsEveryTool(t *testing.T) {
	b := &Bot{Mode: "edit", Model: "m"}
	for name, want := range map[string][]string{
		"Claude Code": {"--model", "m", "--permission-mode", "acceptEdits", "--", "-p"},
		"Codex":       {"--model", "m", "--sandbox", "workspace-write", "--", "-p"},
		"OpenCode":    {"--prompt", "-p"},
		"Gemini CLI":  {"--model", "m", "--prompt-interactive", "-p"},
		"Qwen Code":   {"--model", "m", "--prompt-interactive", "-p"},
	} {
		if got, ok := b.CommandArgs(name, "/x/wrapper.sh", "-p"); !ok || !slices.Equal(got, want) {
			t.Errorf("%s: %v", name, got)
		}
	}
	if got, ok := b.CommandArgs("Mine", "/opt/bin/codex.exe", "p"); !ok || got[len(got)-2] != "--" {
		t.Errorf("codex.exe: %v %v", got, ok)
	}
	b.Args = []string{"--a"}
	got, _ := b.CommandArgs("Aider", "aider", "p")
	got[0] = "changed"
	if b.Args[0] != "--a" {
		t.Error("CommandArgs handed out the bot's own slice")
	}
}

func TestSectionsStepsAndRules(t *testing.T) {
	s := Load()
	qa := s.Find("qa")
	parts := Sections(qa.Prompt)
	if len(parts) != 3 || parts[0].Title != "" || parts[1].Title != "How you work" || parts[2].Title != "Rules" {
		t.Fatalf("sections: %+v", parts)
	}
	if !strings.HasPrefix(parts[0].Text, "You find out whether") {
		t.Errorf("the role's text: %q", parts[0].Text)
	}
	steps := Steps(qa.Prompt)
	if len(steps) != 6 || steps[0] != "Learn the behavior." || steps[5] != "Report bugs, don't hide them." {
		t.Errorf("steps: %q", steps)
	}
	rules := Rules(qa.Prompt)
	if len(rules) != 4 || !strings.HasPrefix(rules[1], "Never weaken") {
		t.Errorf("rules: %q", rules)
	}
	for _, b := range s.Bots { // Every built-in bot has a method and rules to show.
		if len(Steps(b.Prompt)) < 3 || len(Rules(b.Prompt)) == 0 || len(Sections(b.Prompt)) < 3 {
			t.Errorf("%s: %d steps, %d rules, %d sections", b.ID, len(Steps(b.Prompt)), len(Rules(b.Prompt)), len(Sections(b.Prompt)))
		}
	}
	if got := Sections("just text"); len(got) != 1 || got[0].Text != "just text" {
		t.Errorf("no headings: %+v", got)
	}
	if got := Sections("# Only a heading\n## Part\nbody"); len(got) != 1 || got[0].Title != "Part" {
		t.Errorf("heading with no role text: %+v", got)
	}
}

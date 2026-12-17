package bots

import (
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

func TestTemplateLoads(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "mine.md", Template("mine"))
	s := Load(dir)
	if len(s.Errs) > 0 || s.Find("mine") == nil || s.Find("mine").Name != "mine" {
		t.Fatalf("template: %v", s.Errs)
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

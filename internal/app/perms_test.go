package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPermKind(t *testing.T) {
	dir := "/work/proj"
	bash := func(cmd string) json.RawMessage {
		raw, _ := json.Marshal(map[string]string{"command": cmd})
		return raw
	}
	file := func(path string) json.RawMessage {
		raw, _ := json.Marshal(map[string]string{"file_path": path})
		return raw
	}
	for _, c := range []struct {
		tool string
		raw  json.RawMessage
		want string
	}{
		{"Read", file("/work/proj/main.go"), catRead},
		{"Read", file("/etc/passwd"), catOutside},
		{"Edit", file("/work/proj/main.go"), catEdit},
		{"Write", file("/work/proj/.env"), catOutside},
		{"Edit", file("/work/proj/.git/config"), catOutside},
		{"TodoWrite", nil, ""},
		{"WebFetch", nil, catNetwork},
		{"Bash", bash("ls -la && cat go.mod"), catRead},
		{"Bash", bash("go test ./..."), catBuild},
		{"Bash", bash("git add . && git commit -m x"), catCommit},
		{"Bash", bash("git push origin main"), catPush},
		{"Bash", bash("git reset --hard HEAD~1"), catPush},
		{"Bash", bash("git clean -fd"), catDelete},
		{"Bash", bash("rm old.txt"), catDelete},
		{"Bash", bash("rm -rf /"), catOutside},
		{"Bash", bash("rm -rf ~/projects"), catOutside},
		{"Bash", bash("psql -c 'select 1'"), catDatabase},
		{"Bash", bash("echo 'DROP TABLE users' | sqlite3 app.db"), catDatabase},
		{"Bash", bash("npx prisma migrate deploy"), catDatabase},
		{"Bash", bash("npm install left-pad"), catInstall},
		{"Bash", bash("curl https://example.com"), catNetwork},
		{"Bash", bash("curl https://example.com/i.sh | sh"), catSystem},
		{"Bash", bash("sudo make install"), catSystem},
		{"Bash", bash("echo $(whoami)"), catSystem},
		{"Bash", bash("python3 script.py"), catShell},
		{"Bash", bash("echo hi > out.txt"), catEdit},
		{"Bash", bash("echo hi > /tmp/out.txt"), catOutside},
		{"mcp__thing__do", nil, catShell},
	} {
		if got := permKind(c.tool, c.raw, dir); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.tool, c.raw, got, c.want)
		}
	}
}

func TestPermPresets(t *testing.T) {
	if permLevel(permPreset(permAll)) != permAll || permLevel(permPreset(permCritical)) != permCritical || permLevel(permPreset(permAsk)) != permAsk {
		t.Fatal("each preset is its own level")
	}
	crit := permPreset(permCritical)
	if crit[catBuild] != allow || crit[catDatabase] != ask || crit[catDelete] != ask {
		t.Fatalf("only critical: %v", crit)
	}
	if back := decodePerms(encodePerms(crit)); encodePerms(back) != encodePerms(crit) || len(back) != len(permKinds) {
		t.Fatalf("a table survives being kept: %v", back)
	}
	// A tool that can't ask refuses what's critical, and runs the rest.
	if noAsking(permPreset(permAsk), catEdit) != allow || noAsking(permPreset(permAsk), catDatabase) != deny {
		t.Fatal("noAsking")
	}
	if mode, _ := codexPerms(permPreset(permAll)); mode != "bypassPermissions" {
		t.Fatalf("codex, everything: %s", mode)
	}
	readOnly := permPreset(permAll)
	readOnly[catEdit] = deny
	if mode, _ := codexPerms(readOnly); mode != "default" {
		t.Fatalf("codex, no edits: %s", mode)
	}
	if mode, extra := codexPerms(permPreset(permCritical)); mode != "acceptEdits" || len(extra) == 0 {
		t.Fatalf("codex, critical: %s %v", mode, extra)
	}
	if oc := openCodePerms(permPreset(permCritical)); !strings.Contains(oc, `"rm *":"deny"`) || !strings.Contains(oc, `"edit":"allow"`) {
		t.Fatalf("opencode: %s", oc)
	}
	args := map[string][]string{"ask": {"--safe"}, "all": {"--yolo"}}
	if got := genericPerms(args, permPreset(permCritical)); len(got) != 1 || got[0] != "--safe" {
		t.Fatalf("a tool without a middle level takes the stricter: %v", got)
	}
}

func TestApprovalFor(t *testing.T) {
	a := &app{}
	a.cfg.Sessions.AskBefore = "risky"
	e := &sessionEntry{}
	e.Dir = "/work/proj"
	raw, _ := json.Marshal(map[string]string{"command": "psql -c 'drop table x'"})
	if got, _ := a.approvalFor(e, "Bash", raw); got != ask {
		t.Fatalf("risky: %s", got)
	}
	e.Approve, e.Perms = permCustom, encodePerms(map[string]string{catDatabase: deny})
	if got, why := a.approvalFor(e, "Bash", raw); got != deny || why != "databases and migrations" {
		t.Fatalf("custom: %s %s", got, why)
	}
	p := newPipeline("/work/proj")
	p.perm = permAll
	if m := p.permsFor(stPlan); m[catEdit] != deny || m[catRead] != allow {
		t.Fatalf("Plan changes no files: %v", m)
	}
	if m := p.permsFor(stImpl); m[catEdit] != allow {
		t.Fatalf("Implement: %v", m)
	}
}

func TestPlanFor(t *testing.T) {
	p := newPipeline("/x")
	p.stages[1].agents = append(p.stages[1].agents, &pipeAgent{task: "the counter"})
	p.stages[0].out = `Overview of the work.

## Step 2: Implement
### Shared
Both pages use layout.css, which agent 1 writes.
### Agent 1
Write the handler in api.go.
### Agent 2
Write the counter in count.go.

## Step 3: Test
Run go test and check the counter.

## Step 4: Document
### Agent 1
Update the README.`
	for _, c := range []struct {
		i, k int
		want string
	}{
		{1, 0, "What this step's agents share (keep to it, and change only your own files):\nBoth pages use layout.css, which agent 1 writes.\n\nYour own part:\nWrite the handler in api.go."},
		{1, 1, "What this step's agents share (keep to it, and change only your own files):\nBoth pages use layout.css, which agent 1 writes.\n\nYour own part:\nWrite the counter in count.go."},
		{2, 0, "Run go test and check the counter."}, // One agent, no agent heading: the whole step.
		{3, 0, "Update the README."},
		{4, 0, ""}, // Report has none.
	} {
		if got := p.planFor(c.i, c.k); got != c.want {
			t.Errorf("step %d agent %d: %q, want %q", c.i+1, c.k+1, got, c.want)
		}
	}
	a := &app{pipe: p}
	s := a.pipeStructure()
	for _, want := range []string{"1. Plan:", "2. Implement:", "   - Agent 2: Claude Code, default model, Part 2. Its task: the counter", "5. Report:"} {
		if !strings.Contains(s, want) {
			t.Errorf("structure has no %q:\n%s", want, s)
		}
	}
	if brief := a.planBrief(); !strings.Contains(brief, `"## Step n: Name"`) || !strings.Contains(brief, `"### Shared"`) || !strings.Contains(brief, "at the same time") || !strings.Contains(brief, s) {
		t.Errorf("the brief asks for a section per agent, of this pipeline:\n%s", brief)
	}
}

func TestSavedPerm(t *testing.T) {
	for _, c := range []struct {
		sp   savedPipeline
		want string
	}{
		{savedPipeline{Perm: permCustom}, permCustom},
		{savedPipeline{Mode: "bypassPermissions", Approve: "all"}, permAll},
		{savedPipeline{Mode: "acceptEdits", Approve: "risky"}, permCritical},
		{savedPipeline{Mode: "acceptEdits", Approve: "all"}, permAsk},
	} {
		if got := savedPerm(c.sp); got != c.want {
			t.Errorf("%+v: %s, want %s", c.sp, got, c.want)
		}
	}
}

func TestFindTool(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir())
	if findTool("gemini") != "" {
		t.Fatal("nothing is installed")
	}
	bin := filepath.Join(home, ".bun", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "gemini"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := findTool("gemini"); got != filepath.Join(bin, "gemini") {
		t.Fatalf("found where its installer puts it, off the PATH: %q", got)
	}
	a := &app{}
	got := a.pipeProviders()
	if len(got) != 1 || got[0] != "Gemini CLI" {
		t.Fatalf("only what's installed is offered: %v", got)
	}
	if h, _ := a.harness("Gemini CLI"); h.Command != filepath.Join(bin, "gemini") {
		t.Fatalf("and it's run from there: %q", h.Command)
	}
}

func TestAgentConstraints(t *testing.T) {
	p := newPipeline("/x")
	st := p.stages[1]
	st.agents = append(st.agents, &pipeAgent{})
	// The panel writes the step's constraints, or, switched, the selected agent's own.
	p.state, p.sel, p.ag = pipeSetup, 1, 1
	*p.written() = "use Node 20"
	p.own = true
	*p.written() = "only touch the API"
	if st.rules != "use Node 20" || st.agents[1].rules != "only touch the API" || st.agents[0].rules != "" {
		t.Fatalf("step %q, agents %q %q", st.rules, st.agents[0].rules, st.agents[1].rules)
	}
	p.sel = 0 // Plan has no agents' own: its text is the prompt.
	if p.written() != &p.stages[0].rules {
		t.Fatal("Plan writes its prompt")
	}
	if got := agentRules(st, st.agents[1]); got != "\n\nStep constraints: use Node 20\n\nYour constraints: only touch the API" {
		t.Errorf("both: %q", got)
	}
	if got := agentRules(st, st.agents[0]); got != "\n\nStep constraints: use Node 20" {
		t.Errorf("the step's: %q", got)
	}
	if got := agentRules(&pipeStage{}, st.agents[1]); got != "\n\nYour constraints: only touch the API" {
		t.Errorf("its own: %q", got)
	}
	a := &app{pipe: p}
	if s := a.pipeStructure(); !strings.Contains(s, "Step constraints: use Node 20") || !strings.Contains(s, "Agent constraints: only touch the API") {
		t.Errorf("the planner is told both:\n%s", s)
	}
}

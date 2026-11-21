# Orchestrator

**Status:** Built. The questions at the end were answered as proposed on 2026-11-14 (D-47). O1 to O5 are built. O3 covers Claude Code only: Codex and OpenCode threads still open in their own screens. Approvals come over Claude's own pipe (`--permission-prompt-tool stdio`), so no MCP server was needed. O4's changes are seen from Claude's edit tools (Edit, Write, MultiEdit, NotebookEdit), which LazyCode snapshots before they run, not from what a command changes, and are kept in memory while the chat runs; undo uses those snapshots, as print mode has no way to Claude's own checkpoints. O5's worktrees go next to the repository, in `<repo>.worktrees/<branch>`, and are never removed by LazyCode; Open Pull Request is only tested as far as gh, as it needs a GitHub remote. Claude's questions (AskUserQuestion) show in the chat with their options, and the answers go back in the tool's input. Not covered yet: images. Codex's resume and fork flags (`codex resume`, `codex fork`) are untested, as it isn't installed here, and OpenCode has no fork.

## What it is

LazyCode gets two workspaces, picked from the left of the menu bar: **Code** and **Orchestrator**.

Switching changes the whole window, not one panel. Both modes have the same shape: one big main area and one sidebar, on the side Files is on today.

```text
Code                                       Orchestrator
┌─────────────────────────────┬─────────┐  ┌─────────────────────────────┬─────────┐
│                             │ sidebar │  │                             │ sidebar │
│            code             │ files   │  │        AI chat / tool       │ options │
│                             │ search  │  │                             │ history │
│                             │ git     │  │                             │ changes │
│                             │         │  │                             │ todos   │
├─────────────────────────────┤         │  ├─────────────────────────────┤         │
│ dock: shells, run output    │         │  │ composer                    │         │
└─────────────────────────────┴─────────┘  └─────────────────────────────┴─────────┘
```

- **Code** is the editor: code tabs, the sidebar with Files, Search and Git, and the dock for shells and run output. **No AI in it**: the sidebar's AI view, the AI tabs in the dock and AI mode (D-46) all move to Orchestrator.
- **Orchestrator** gives the whole window to AI, in the style of T3 Code and the Code tab of Claude desktop, drawn in the terminal. The main area is the open thread: its chat, or the tool's own TUI. The sidebar holds everything around it.

Each mode keeps its own state, so switching back and forth puts you where you were: the same file and cursor in Code, the same thread and scroll in Orchestrator.

```text
┌ ◆ Orchestrator ▾  File  Thread  View ────────────────────────────────┬───────────────────┐
│ Fix login redirect · Claude Code · worktree fix/login                │ ▾ THREADS     / n │
│                                                                      │ lazycode          │
│ you  The redirect loops after sign-in. Find out why.                 │   ● Fix login     │
│                                                                      │   ◐ Add search    │
│ ▸ Read auth.go, session.go                              (2 tools)    │ api               │
│ ▸ Ran go test ./auth                                    ✓ 1.2 s      │   ○ Rate limits   │
│ claude  The cookie is set after the redirect, so…                    │ ▸ HISTORY (412)   │
│ ┌ Edit auth.go ───────────────────────────────────────────┐          │ ▾ OPTIONS         │
│ │ - redirect(w, r)              + setCookie(w, s)         │          │   model  opus     │
│ └ Allow once   Always   Deny ─────────────────────────────┘          │   mode   plan     │
│                                                                      │   perms  ask      │
│                                                                      │ ▾ CHANGES 3       │
│                                                                      │   M auth.go  +12  │
│                                                                      │   A redirect.go   │
├──────────────────────────────────────────────────────────────────────┤ ▾ TODO            │
│ > ask, @file, /command                                    41% ctx    │   ✓ Find cause    │
│                                                                      │   ◐ Fix order     │
└──────────────────────────────────────────────────────────────────────┴───────────────────┘
```

The sidebar is sections that fold, like Files today: **Threads** (this project's, by folder), **History** (every tool's past sessions), **Options** (tool, model, effort, permission mode, worktree), **Changes** (files the thread changed; Enter opens the diff in the main area), **Todo** (the agent's plan). A section can be moved to the second panel, like Code's views (P-31).

## How it will be done

The hard choice is how LazyCode talks to the tools. Today it runs each tool's own TUI in a terminal tab (Q-33), and that can't become a native chat: the screen is pixels of text, not messages.

**Proposed: talk to each tool through its own structured protocol**, the same way T3 Code does, and keep the terminal as a fallback.

| Tool | Protocol | Gives |
|---|---|---|
| Claude Code | `claude -p --input-format stream-json --output-format stream-json --verbose`, with `--session-id`, `--resume`, `--model`, `--permission-mode` | Messages, tool calls, results, usage, as JSON lines. Approvals need `--permission-prompt-tool`, an MCP tool LazyCode serves over stdio |
| Codex | `codex app-server`, JSON-RPC over stdio | Threads, turns, items, approvals and diffs built in. It's what T3 Code uses |
| OpenCode | `opencode serve`, HTTP plus events over SSE | Sessions, messages, permissions, file diffs, models |
| Any other tool | None | Opens in the terminal, as today |

Every thread can still be opened as the tool's own TUI (**Open in terminal**), on the same session ID, for anything the native view doesn't show. That keeps Q-33's promise for what we don't cover, and means nothing is lost if a protocol changes.

LazyCode still implements no AI and holds no API keys: the tools keep their own logins, models and billing.

### Code shape

One new package, kept to what the three drivers share:

- `internal/agent`: a `Driver` per tool (claude, codex, opencode) that turns its protocol into one small event list: `Message`, `ToolCall`, `ToolResult`, `Approval`, `Diff`, `Todo`, `Usage`, `Status`, `Error`. And back: `Send`, `Interrupt`, `Answer(approval)`, `SetModel`.
- `internal/agent/history`: reads past sessions from each tool. Claude's `~/.claude/projects/*/*.jsonl` and Codex's `~/.codex/sessions/**/*.jsonl` are JSON lines, read with the standard library. OpenCode keeps an SQLite file (`~/.local/share/opencode/opencode.db`), so it's read through `opencode` itself (its `session list` and export commands, or `serve`), not a new SQLite dependency.
- `internal/app/orch*.go`: the workspace: the main area (conversation or tool TUI, composer) and the sidebar's sections. `a.aiMode` picks which one `draw` and the keys go to. AI tabs live in each folder's `ai` pane, which only Orchestrator shows, and Code's focus is kept apart from it. It reuses the menu bar, modals, the switcher, themes, the diff view from Git, and `term` for the fallback.
- `internal/session` stays the saved list. A `Session` gains `Worktree` and `Source` (started here, or found in history).

## Features, in order

Chosen from what T3 Code, Claude desktop's Code tab, Conductor and OpenCode's app are used and asked for most. Each stage is its own branch from `feat/orchestrator`.

### O1: The workspace and the switch

1. **Code / Orchestrator switch** at the left of the menu bar (just `◆` under 110 columns, to leave room for where we are), plus a key (Alt+A takes it over from AI mode, and AI mode goes). It swaps the whole window, and each mode keeps its own state.
2. **The Orchestrator sidebar** with the Threads section, grouped by project then folder, with status: working `◐`, needs you `●`, done, asleep `○`, and unread. Options, Changes and Todo come with O3 and O4.
3. **The main area shows the thread's tool TUI** for now, so O1 is usable on day one with no protocol work.
4. **Code loses its AI parts**: the sidebar's AI view and AI tabs in the dock. Starting a tool from Code switches to Orchestrator with the new thread open.

### O2: History of every tool

5. **All past sessions** of Claude Code, Codex and OpenCode, for every project, not only ones started here. This reverses Q-32.
6. **Read a past session** as a conversation, **resume** it, or **fork** it into a new thread.
7. **Search** across all threads and history, by title, text and folder.
8. **Rename, archive, pin.** Archive only hides (Q-60 stands: never delete a tool's data).

### O3: Native chat

9. **Conversation view**: Markdown with code highlighting (the existing tree-sitter), tool calls folded into one line each and opened with Enter, thinking folded.
10. **Composer**: many lines, `@` for files from the project, `/` for the tool's commands, history with Up, and **queue a message** while the agent works.
11. **Interrupt** (Esc twice) and **retry**.
12. **Approvals inline**: allow once, always, deny, shown in the thread and in the list as `●`.
13. **Model, effort and permission mode** in the composer's line: plan, ask, auto, full access.
14. **Context and cost meter**: tokens used, context left, cost if the tool reports it.

### O4: Changes and review

15. **Changes section**: every file the thread changed, per turn and in total. Enter opens its diff in the main area, reusing the Git diff view, and Esc goes back to the chat.
16. **Todo section**: the agent's plan and todo list, live.
17. **Undo a turn**: put files back to before a turn, from the tool's own checkpoint where it has one, or from git.
18. **Comment on a diff line** and send it to the agent as the next message.

### O5: Parallel agents

19. **Worktree per thread**, optional: a new branch and folder, so several agents work on one repository at once. The thread shows its branch.
20. **Commit, merge back, or open a PR** from the thread, through the existing Git code and `gh`.
21. **Terminal per thread** in a drawer above the composer, in the thread's folder, for servers and tests.
22. **Notifications** when a thread finishes or needs you (exists already, moves over).

### Pipelines

23. **A pipeline of agents** (◆ › Pipeline), shown in the main area when no thread is open, as columns of agent boxes joined by wires, each column with its constraints in a card under it:

```text
◇ Plan             ⚒ Implement ×3     ⚗ Test ×2          ✎ Document         ≡ Report    [+ column]
               ╭─ Implement #1 ─╮
             ┌▶│ ◐ working      │─┐  ╭─ Test #1 ──────╮
             │ │ opus · high    │ ├─▶│ ○ waiting      │─┐
╭─ Plan ───╮ │ ╰────────────────╯ │  │ sonnet         │ │  ╭─ Document ─╮   ╭─ Report ─╮
│ ✓ done   │─┼▶╭─ Implement #2 ─╮ │  ╰────────────────╯ ├─▶│ ○ waiting  │──▶│ ○ waiting│
│ opus     │ │ │ ● needs you    │─┤  ╭─ Test #2 ──────╮ │  ╰────────────╯   ╰──────────╯
╰──────────╯ │ ╰────────────────╯ ├─▶│ ○ waiting      │─┘
             └▶╭─ Implement #3 ─╮ │  │ haiku · low    │
               │ ◐ working      │─┘  ╰────────────────╯
               ╰────────────────╯
╭─ Prompt ─╮   ╭─ Constraints ──╮    ╭─ Constraints ──╮    ...
│ Add a…   │   │ Use node 20    │    │ 100 users/s    │
╰──────────╯   ╰────────────────╯    ╰────────────────╯
```

   Set up: ←→ picks a column, ↑↓ an agent. Every agent has its own **model** (m), **effort** (e) and **task** (Enter: an implementer's part, a tester's checks, a writer's part), so three implementers can each take a part at their own effort, or two testers each a kind of check. Enter on Plan writes the prompt. c writes a column's constraints, which every agent of it follows. + adds an agent to the column (with the selected one's model and effort) and - removes the selected one, 1 to 5 each. a (or [+ column]) adds an Implement, Test or Document column after the selected one, and Delete removes it; Plan and Report are always there, and one Implement column is needed. p sets the agents' permission mode (acceptEdits by default), r runs it.

   Run: the columns run left to right. Plan writes a plan split into one part per implementation agent, across every Implement column, naming the parts the user gave a task, and you approve it, re-roll it, or re-roll it with a note. The implementation agents of a column each take their part, at the same time, in the same folder. Test agents with a task make those checks; the others share the column's constraints, and all end with `VERDICT: PASS` or `VERDICT: FAIL`. If any fails you choose Correct (their reports go back to the Implement column before it, and the columns after run again) or Stop. Each column is told what the columns before it said. After the last column you approve the work or re-roll it with a note, which goes back to the first Implement column. Report writes the final report. Esc on a decision leaves it for later: d asks again.

   Every agent is an ordinary Claude Code thread, started with its model and effort, so approvals, changes and undo work as in any thread, and Enter on its box opens it. An agent's approval also shows under the flow, where y allows it once, a always and n denies it, without opening the thread; the pipeline's header and the sidebar name the agent waiting. A question (AskUserQuestion) is answered in its thread. The sidebar has New, Pipeline and Close under its title, and the pipeline's state on a line of its own that opens it. A pipeline isn't saved; its threads are. n after it ends sets up a new one with the same columns and settings. The agents of a column share a folder; a worktree each is the upgrade if they get in each other's way.

### Not planned

- Running models or holding API keys. The tools do that.
- Images in the composer. Most terminals can't show them well; a pasted file path works.
- Cloud or remote agents, and sharing threads.
- Voice.

## Risks

- **The protocols aren't stable.** Claude's stream JSON and Codex's app-server change between versions. Each driver gets a recorded-transcript test, like `M0-08`, and Open in terminal is always there.
- **Claude's approvals** need LazyCode to serve an MCP tool. If that's too much for O3, Claude threads start in a chosen permission mode and approvals open the terminal view.
- **Memory.** A native thread runs the tool headless, which is lighter than its TUI, but OpenCode's `serve` is one server per project. Sleeping (Q-58, Q-77) applies the same way.
- **History size.** Claude's folder can hold thousands of files. The list reads names and first lines only, and loads a conversation when opened.

## Questions for the owner

All answered as proposed (D-47).

| # | Question | Decided |
|---|---|---|
| Q-81 | Native chat over each tool's protocol, with Open in terminal as a fallback? Or keep only the tools' own TUIs and add the list, history, changes and worktrees around them? | Native, with fallback |
| Q-82 | History of every tool, including sessions not started from LazyCode (reverses Q-32)? | Yes |
| Q-83 | Which key switches Code and Orchestrator? | Alt+A, taking over AI mode |
| Q-84 | Every AI thing moves to Orchestrator, including AI tabs in Code's dock? | Yes, Code has no AI. Its notifications still show there |
| Q-85 | Worktrees on by default for new threads, or opt-in? | Opt-in |
| Q-86 | First tool to build the native driver for? | Claude Code, it's the one installed and tested here |
| Q-87 | The branch name is `Orchester` and the menu says Orchestrator. Keep both, or rename the branch to `feat/orchestrator` like the others? | Rename |

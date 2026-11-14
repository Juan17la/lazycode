# Orchestrator

**Status:** Plan only, on branch `Orchester`. Everything here is **Proposed** until the owner answers the questions at the end.

## What it is

LazyCode gets two workspaces, picked from the left of the menu bar: **Code** and **Orchestrator**.

- **Code** is the editor as it is today. Its AI part shrinks to the basics: start a tool in the dock, see its tab, see the lines it changed. The panel's AI view and AI mode (D-46) leave Code.
- **Orchestrator** is a full-screen place made for working with AI, in the style of T3 Code and the Code tab of Claude desktop, drawn in the terminal. Threads on the left, the conversation in the middle, the changes on the right, and a composer at the bottom.

```text
┌ ◆ Orchestrator ▾  File  Thread  View ───────────────────────────────────────────────┐
│ THREADS          │ Fix login redirect · Claude Code · opus · worktree fix/login    │ CHANGES 3     │
│ ▾ lazycode       │                                                                 │ M auth.go +12 │
│   ● Fix login    │ you  The redirect loops after sign-in. Find out why.            │ M auth_test   │
│   ◐ Add search   │                                                                 │ A redirect.go │
│   ○ Readme tour  │ ▸ Read auth.go, session.go                       (2 tools)      │               │
│ ▾ api            │ ▸ Ran go test ./auth                             ✓ 1.2 s        │ TODO          │
│   ○ Rate limits  │ claude  The cookie is set after the redirect, so…               │ ✓ Find cause  │
│ ▸ History (412)  │ ┌ Edit auth.go ─────────────────────────────────────┐           │ ◐ Fix order   │
│                  │ │ - redirect(w, r)        + setCookie(w, s)         │           │ ○ Add test    │
│                  │ └ Allow once  Always  Deny ─────────────────────────┘           │               │
│                  ├─────────────────────────────────────────────────────────────────┤               │
│ n new  / search  │ > ask, @file, /command                    plan · auto · 41% ctx │               │
└──────────────────────────────────────────────────────────────────────────────────────────────────┘
```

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
- `internal/app/orch*.go`: the workspace: thread list, conversation view, composer, changes pane. It reuses the menu bar, modals, the switcher, themes, the diff view from Git, and `term` for the fallback.
- `internal/session` stays the saved list. A `Session` gains `Worktree` and `Source` (started here, or found in history).

## Features, in order

Chosen from what T3 Code, Claude desktop's Code tab, Conductor and OpenCode's app are used and asked for most. Each stage is its own branch from `Orchester`.

### O1: The workspace and the switch

1. **Code / Orchestrator switch** at the left of the menu bar, plus a key (Alt+A takes it over from AI mode, and AI mode goes).
2. **Thread list** grouped by project then folder, with status: working `◐`, needs you `●`, done, asleep `○`, and unread.
3. **Each thread keeps its tool's TUI** on the right for now, so O1 is usable on day one with no protocol work.
4. **Code's panel loses the AI view**; the dock keeps starting and showing tools.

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

15. **Changes pane**: every file the thread changed, with its diff, per turn and in total. Reuses the Git diff view.
16. **Plan and todo pane**: the agent's plan and todo list, live.
17. **Undo a turn**: put files back to before a turn, from the tool's own checkpoint where it has one, or from git.
18. **Comment on a diff line** and send it to the agent as the next message.

### O5: Parallel agents

19. **Worktree per thread**, optional: a new branch and folder, so several agents work on one repository at once. The thread shows its branch.
20. **Commit, merge back, or open a PR** from the thread, through the existing Git code and `gh`.
21. **Terminal per thread** in a drawer under the chat, in the thread's folder, for servers and tests.
22. **Notifications** when a thread finishes or needs you (exists already, moves over).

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

| # | Question | Proposed |
|---|---|---|
| Q-81 | Native chat over each tool's protocol, with Open in terminal as a fallback? Or keep only the tools' own TUIs and add the list, history, changes and worktrees around them? | Native, with fallback |
| Q-82 | History of every tool, including sessions not started from LazyCode (reverses Q-32)? | Yes |
| Q-83 | Which key switches Code and Orchestrator? | Alt+A, taking over AI mode |
| Q-84 | Does Code keep AI tools in the dock, or does every AI thing move to Orchestrator? | Dock stays, panel's AI view goes |
| Q-85 | Worktrees on by default for new threads, or opt-in? | Opt-in |
| Q-86 | First tool to build the native driver for? | Claude Code, it's the one installed and tested here |
| Q-87 | The branch name is `Orchester` and the menu says Orchestrator. Keep both, or rename the branch to `feat/orchestrator` like the others? | Rename |

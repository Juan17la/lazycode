# Orchestrator

**Status:** Built. The questions at the end were answered as proposed on 2026-11-14 (D-47). O1 to O5 are built. O3 is the native chat for a pipeline's agents only, whichever tool runs them. Threads, Claude Code's included, open in the tool's own screen, and Open in terminal is gone (2026-11-23), so Changes, Todo, Undo Turn and the usage bar show for pipeline agents only. Approvals come over Claude's own pipe (`--permission-prompt-tool stdio`), so no MCP server was needed. O4's changes are seen from Claude's edit tools (Edit, Write, MultiEdit, NotebookEdit), which LazyCode snapshots before they run, not from what a command changes, and are kept in memory while the chat runs; undo uses those snapshots, as print mode has no way to Claude's own checkpoints. O5's worktrees go next to the repository, in `<repo>.worktrees/<branch>`, and are never removed by LazyCode; Open Pull Request is only tested as far as gh, as it needs a GitHub remote. Claude's questions (AskUserQuestion) show in the chat with their options, and the answers go back in the tool's input. Not covered yet: images. Codex's resume and fork flags (`codex resume`, `codex fork`) are untested, as it isn't installed here, and OpenCode has no fork.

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

The sidebar has two tabs, **Threads** and **Pipelines**, switched with `[` and `]` or a click. The Threads tab holds sections that fold, like Files today: **Threads** (this project's, by folder), **History** (every tool's past sessions), **Options** (tool, model, effort, permission mode, worktree), **Changes** (files a pipeline agent's chat changed; Enter opens the diff in the main area), **Todo** (the agent's plan, for the same). Pipelines is the pipeline, with its steps and agents, the paused pipelines and the earlier ones, grouped by run. A pipeline's agents are threads, but they stay out of Threads unless `t` shows one there. A section can be moved to the second panel, like Code's views (P-31).

## How it will be done

The hard choice is how LazyCode talks to the tools. Today it runs each tool's own TUI in a terminal tab (Q-33), and that can't become a native chat: the screen is pixels of text, not messages.

**Proposed: talk to each tool through its own structured protocol**, the same way T3 Code does, and keep the terminal as a fallback.

| Tool | Protocol | Gives |
|---|---|---|
| Claude Code | `claude -p --input-format stream-json --output-format stream-json --verbose`, with `--session-id`, `--resume`, `--model`, `--permission-mode` | Messages, tool calls, results, usage, as JSON lines. Approvals need `--permission-prompt-tool`, an MCP tool LazyCode serves over stdio |
| Codex | `codex app-server`, JSON-RPC over stdio | Threads, turns, items, approvals and diffs built in. It's what T3 Code uses |
| OpenCode | `opencode serve`, HTTP plus events over SSE | Sessions, messages, permissions, file diffs, models |
| Any other tool | None | Opens in the terminal, as today |

Threads don't use the chat: each one is the tool's own TUI in a tab, on the same session ID, so anything the native view doesn't show is there. That keeps Q-33's promise for what we don't cover. The native chat is for a pipeline's agents, which the pipeline drives. **Open in terminal** is gone.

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

9. **Conversation view**: Markdown with code highlighting (the existing tree-sitter), tool calls folded into one line each and opened with Enter, thinking folded. Each kind of text looks different, so it can be told apart at a glance, in the chat and in a pipeline's chat panel: **bold**, *italics* and ~~struck~~ text as they are, `inline code` in orange on code's shade, links underlined in blue, headings in the accent colour, lists with bullets (•, ◦, ▪, ☐/☑) and a hanging indent, quotes behind a ▎ bar, `---` as a rule, and tables lined up in columns with a bold header. A fenced block has its language over it; a shell block (bash, sh, console…) says "commands" and puts a green `$` before each command. A tool call that runs a command reads `$ command` on code's shade; the others show their name in their kind's colour (reading blue, changing files yellow, the web purple, agents cyan) and what they work on, a failed one in red. Opened, a tool's output sits under an "output" (or "error") label, with a diff's lines in green and red. Text still arriving is drawn the same way. Where bold and italics are turned off (Text style: plain), colour stands in for them.
10. **Composer**: many lines, `@` for files from the project, `/` for the tool's commands, history with Up, and **queue a message** while the agent works. Its lines wrap between words, and the cursor, Up and Down (between its lines, before history), Home and End (the line's, then the message's) follow them. A click puts the cursor there, a drag selects, two clicks select a word and three everything; Shift and the arrows select too. Ctrl+C copies the selection, Ctrl+X cuts it, and typing replaces it. Enter on a suggestion already typed in full sends it.
11. **Interrupt** (Esc twice) and **retry**.
12. **Approvals inline**: allow once, always, deny, shown in the thread and in the list as `●`.
13. **Model, effort and permission mode** in the composer's line: plan, ask, auto, full access. `/model` and `/effort` typed in the chat are LazyCode's own, as `claude -p` doesn't take them: alone they open a list to pick from, and with a name or level they set it (`/model opus 5.5`, `/model sonnet`, `/effort high`, `/effort default`). The chat says what changed. A model applies from the next message; an effort restarts the tool on the same conversation, so it waits for the turn working to end. The line under the composer always shows the model and the effort, the defaults too, and a click on either changes it; a pipeline's chat panel names them in its title.
14. **Usage bar and stats**: once a pipeline agent's chat has a first message, a bar over its composer shows a meter of the plan's limit where the tool reports it (Claude Code's `rate_limit_event`), or else of the context, then the thread's tokens, cost and turns, as many as fit. A click on it, or `/stats` (or `/usage`), drops the stats down: this thread (turns, tokens in and out, cache reads and their share of the input, cost and cost a turn, time working, context, tool calls, the plan's limit and when it resets), today, the last 7 days (with active days and the streak), all time (threads, tokens, cost, per active day), then each provider's and model's share of the turns with their tokens and cost, and the tools used most. The wheel scrolls it, and Esc or a click elsewhere closes it. Every thread's usage is kept in `usage.json` next to the saved threads. Claude Code reports running totals, so each turn counts what grew since the last; the other tools report each turn's own (OpenCode's and Codex's tokens, and Gemini's where its result has them). Time is the tool's own count, or else from sending to the turn's end.

### O4: Changes and review

15. **Changes section**: every file the thread changed, per turn and in total. Enter opens its diff in the main area, reusing the Git diff view, and Esc goes back to the chat.
16. **Todo section**: the agent's plan and todo list, live.
17. **Undo a turn**: put files back to before a turn, from the tool's own checkpoint where it has one, or from git.
18. **Comment on a diff line** and send it to the agent as the next message.

### O5: Parallel agents

19. **Worktree per thread**, optional: a new branch and folder, so several agents work on one repository at once. The thread shows its branch.
20. **Commit, merge back, or open a PR** from the thread, through the existing Git code and `gh`.
21. **Terminal per thread** in a drawer under the thread, in the thread's folder, for servers and tests.
22. **Notifications** when a thread finishes or needs you (exists already, moves over).

### Pipelines

23. **A pipeline of agents** (◆ › Pipeline), shown in the main area when no thread is open: a header with its name and + New step, + New pipeline and Close; the flow, steps of agent boxes joined by wires; and three panels for the selected agent.

```text
⛓ Add a hello endpoint…  ● Needs you: Implement #2            + New pipeline   × Close
─────────────────────────────────────────────────────────────────────────────────────
✓ done            ● needs you  ×3     ○ waiting           ○ waiting
◇ Plan            ⚒ Implement         ⚗ Test              ≡ Report
                  ╭─ Agent 1 of 3 ─╮
               ┌─▶│ ◐ working      │─┐
╭─ Plan ─────╮ │  ╰────────────────╯ │  ╭─ Test ─────╮    ╭─ Report ───╮
│ ✓ done     │─┼─▶╭─ Agent 2 of 3 ─╮─┼─▶│ ○ waiting  │───▶│ ○ waiting  │
╰────────────╯ │  │ ▸ ● needs you  │ │  ╰────────────╯    ╰────────────╯
               └─▶╭─ Agent 3 of 3 ─╮─┘
                  │ ✓ done         │
                  ╰────────────────╯
y allow  a always  n deny (Implement #2)   Tab answer in its chat   x stop
╭─ Settings ────────────╮ ╭─ Skills and plugins ─╮ ╭─ Answers / Questions / chat ──────╮
│ Implement · agent 2   │ │ Skills               │ │ ◆ Bash asks to run: go build      │
│ Provider Claude Code  │ │  • /impeccable       │ │ [y] Allow once [a] Always [n] Deny│
│ Model    Opus 5.5     │ │ Plugins              │ │                                   │
│ Effort   high         │ │  • ponytail          │ │ ❯ y allow · a always · n deny     │
╰───────────────────────╯ ╰──────────────────────╯ ╰───────────────────────────────────╯
```

   Set up: ←→ picks a step and ↑↓ an agent in the flow; Tab goes to the panels in turn, and Esc back to the flow. **Settings** has the agent's **provider**, **model**, **effort** and the step's number of **agents**, and the pipeline's **Permission**, each changed in place with ←→ (m, e, + and - do the same from the flow), or from its menu with Enter. Provider lists only the tools installed on this machine (see Providers, below); a new pipeline's agents are Claude Code, or the first tool installed if it isn't. Model names Claude's by version: Opus 5.5, Opus 5, Sonnet 5.5, Sonnet 5, Haiku 5.5 and Fable 5.2, passed to `--model` by their full IDs (`claude-opus-5-5`), then the aliases a running Claude Code reports, with the version each stands for ("Opus 5.5 (opus)"), and Other for any name. Effort for OpenCode is the model's variant (minimal, low, medium, high, max), sent as `--model provider/model#high` once a model is picked; OpenCode can't list a model's own variants, so one it lacks is refused when the agent runs, with OpenCode's error in its chat. The Agents menu lists 1 to 5 and Other, which takes any number up to 50. **Skills and plugins** lists Claude Code's skills (~/.claude/skills and the project's .claude/skills) and installed plugins; Space ticks one for the agent, and its brief names them. The last panel is where the words are written, in place: Plan's **Prompt** (Enter on Plan), or a step's **Constraints**. Its first line picks which are written: **Step constraints**, for the whole step, or **Agent constraints**, for the selected agent (a click, or Ctrl+T, switches; ✓ marks the other one when it has text). Each keeps its own text, and an agent follows both, the step's then its own. Plan is told both. Agents aren't given tasks by hand: the user sets up the pipeline's shape, and Plan gives every agent its task from it. Until there's a plan a box says "task from the plan", and once there is, the first line of its task. **Review** (in Settings) says whether the user checks a step's work before the next one starts: always for Plan, on by default for Implement, off for the others. Enter is a new line there, as Alt+Enter doesn't reach LazyCode in every terminal. Over each step, the selected one shows Agents [−] n [+], and the others how many they have. A step with more agents than fit in the flow scrolls: its column shows the boxes that fit between `▲ n more` and `▼ n more`, which add up the hidden agents' states once it runs (`▼ 5 more  ○4 ●1`); ↑↓ keeps the selected one in sight, and the wheel or a click on a marker scrolls it. + New step (or a) adds an Implement, Test, Optimize or Document step after the selected one, or Report at the end when it was taken away, and the × by a step's name (or x, or Delete) takes it away; Plan is always there, and one Implement step is needed. Without Report, the pipeline ends when the finished work is approved. r runs it.

   Run: the steps run left to right. Plan is told the whole pipeline (every step in order, what it's for, its constraints, and each agent's tool, model, effort and part, shown under the Prompt before it runs) and writes a plan with a `## Step n: Name` for every step and a `### Agent k` under it for each agent: its instructions, keeping to the user's tasks and constraints. The agents of a step run at the same time, so the plan splits each step into pieces that can be done side by side (one page each of a two-page website, or the API and the screen that uses it), and a step of several agents gets a `### Shared` section first: the files each one owns, and the names, routes, data shapes and styles they share, with which agent makes anything shared. Every agent of the step is given the Shared section with its own. Only where the work can't be split without clashing does the plan say so, and give one agent what the others depend on. The implementation is split into one part per implementation agent, across every Implement step. Each agent's brief then has its own section of the plan, with the whole plan for context; an agent the plan has no section for takes its part or share as before. You approve the plan, re-roll it, or re-roll it with a note. The implementation agents of a step each take their part, at the same time, in the same folder. Optimize agents make what was built faster and simpler without changing what it does. Test agents make the checks the plan gave them, and end with `VERDICT: PASS` or `VERDICT: FAIL`. Each step is told what the steps before it said. Report writes the final report.

   **Checkpoints**: every time the pipeline waits for the user, what the step did is shown over the flow, whole and scrollable (↑↓, PgUp, PgDn, the wheel), under the steps' states, with its choices as buttons and keys:

   | After | Shows | Choices |
   |---|---|---|
   | Plan | The plan | Approve (a), Edit (e: the plan in a text box, Ctrl+S saves it and shows it again), Re-roll (r), Re-roll with a note (n) |
   | A step with Review on | Each of its agents' answers | Approve (a) goes on, Redo with a note (n) runs the step again |
   | Failed tests | The test agents' reports | Correct (c): the reports go back to the Implement step before it, and the steps after run again; Go on anyway (g) |
   | The last step that works | What every step did | Approve (a): the report, or the end without one; Re-roll (r) and Re-roll with a note (n) go back to the first Implement step |

   Each also has Pause (p) and Stop (s). Esc puts the decision off, and d opens it again.

   Every step, agent box and wire shows its state as it changes, each in its colour, and a box is filled with it: waiting ○, working ◐ (turning, blue), needs you ● (yellow), done or pass ✓ (green), failed ✗ or stopped ■ (red). A step that runs again after a re-roll or a correction goes back to waiting. While it runs, the last panel is the selected agent's chat: Tab goes to it, a number answers its question or a typed answer of your own does (Other), y, a or n answers an approval, and anything else typed is a message to it. A re-roll's note is written in a box over the flow, where Enter is a new line and Ctrl+S sends it.

   **Pause**: ⏸ Pause in the header (or p) lets the step working finish and pauses before the next; pressed again it pauses at once, interrupting the agents working. A decision has its own Pause choice. ▶ Resume (or p) goes on where it stopped, telling interrupted agents to go on rather than giving them their brief again. A paused pipeline is saved per folder in `pipelines.json`, next to the saved threads, with its settings, what each step said and its agents' thread IDs, so it can be resumed after LazyCode closes; quitting while one runs or waits on a decision pauses it. x stops it for good.

   **Approvals**: with `ask_before = "risky"` (the default, in `[sessions]`, and Settings › AI threads), a thread's routine tool calls are allowed without asking: reading inside its folder, edits inside it (not `.git`), and shell lines whose every command is a known reader or checker (ls, cat, grep, sed -n, find without -exec or -delete, go build/test/vet, cargo, npm test or run, pytest, make test, read-only git, git add and commit) with no `$(…)`, variables, or paths and redirections leaving the folder. Anything else asks, as before.

   **Permission** (pipelines only; threads keep `ask_before`): one row in Settings with four choices, which every agent's thread keeps.

   | Choice | What runs without asking |
   |---|---|
   | Ask for commands (the default) | Reading the project. Everything else asks, as in Claude Code itself |
   | Only critical | Everything but what's hard to undo: deleting files, databases and migrations (`psql`, `sqlite3`, `prisma migrate`, SQL that drops or deletes…), git push and history rewrites, `sudo` and the system, anything outside the folder, `.git` or secrets (`.env`, keys), and lines that can't be read with certainty (`$(…)`, `curl … \| sh`) |
   | Allow everything | Everything |
   | Personalize… | Each kind of call set to allow, ask or deny, in a menu: reading, editing, building and testing, git commits, other shell commands, network, installing, deleting, outside the project, git push, databases, the system |

   A shell line is the most critical of its commands. Plan and Report change no files whatever the choice. Claude Code asks LazyCode before each call, so the table answers it, and a denied call says why in the chat. The tools that can't ask while they run get the nearest arguments: Codex runs read-only, sandboxed in the folder (with the network if it's allowed), or with no sandbox; OpenCode gets the table as its `permission` settings (`OPENCODE_CONFIG_CONTENT`); Gemini CLI and Qwen Code an `--approval-mode`; any other tool its harness's `perm_args`. What one of them would ask about that's critical is refused rather than done unasked. A paused pipeline saved before this keeps the nearest choice: bypassing permissions is Allow everything, `risky` is Only critical, the rest Ask.

   **Providers**: a pipeline's agent can be any tool installed on this machine that runs once per message without its screen. A tool is found on the PATH, or where installers put it when LazyCode's PATH doesn't say (~/.local/bin, ~/.claude/local, ~/.opencode/bin, ~/.bun/bin, ~/.npm-global/bin, nvm's Node folders, Homebrew and the like), and is run from there. Only what's found is offered, in Provider and in Start a session. Built in: Claude Code, Codex and OpenCode, with their own drivers, and a catalog: Gemini CLI and Qwen Code (stream-json, read as tool calls and text), and Cursor Agent, Copilot CLI, Aider, Amp, Goose and Crush (what they print is the answer). The catalog's flags come from each tool's documentation and weren't run here, as none of them is installed. Any other tool is added with a `[[harness]]` that has a `format` and `headless_args` (see the config guide), with no new release; a tool without them still opens in its own screen.

   Every agent is a thread of its own, started with its model and effort, and Enter on its box opens it as a chat, with its approvals, changes and undo. An agent's approval can be answered from the flow too, where y allows it once, a always and n denies it; the pipeline's header and the sidebar name the agent waiting. The sidebar's Pipelines tab has the pipeline's state on a line of its own that opens it. A paused pipeline is saved per folder in `pipelines.json`, and quitting pauses a running one. n after it ends sets up a new one with the same steps and settings. The agents of a step share a folder; a worktree each is the upgrade if they get in each other's way.

### Not planned

- Running models or holding API keys. The tools do that.
- Images in the composer. Most terminals can't show them well; a pasted file path works.
- Cloud or remote agents, and sharing threads.
- Voice.

## Risks

- **The protocols aren't stable.** Claude's stream JSON and Codex's app-server change between versions. Each driver gets a recorded-transcript test, like `M0-08`. Threads stay in the tools' own screens, so the protocols matter for pipeline agents only.
- **Claude's approvals** need LazyCode to serve an MCP tool. If that's too much for O3, Claude agents start in a chosen permission mode and their approvals are answered in the pipeline's chat.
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

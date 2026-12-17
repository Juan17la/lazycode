# Lazy Bots

**Status:** B1 to B3 built, 2026-12-17: `internal/bots` and `internal/app/bots.go`. The gallery opens with Alt+B, `:bots`, ◆ › Start a Bot… or the ◇ Bots button in Orchestrator's header. Starting a bot is tested with a fake tool; a real Claude Code run is not (its login here had expired). Codex's flags are untested, as it isn't installed. B4 to B7 are next.

## What it is

A team of AI engineers, each with one role: Architect, Builder, Debugger, QA engineer, UI engineer, Reviewer, Security engineer, Refactorer, Docs writer and DevOps engineer. You pick one, give it a task, and it works in its own thread, usually on its own branch, then hands back a report in the same shape every time. Hosted agents like Devin work this way.

What makes it ours:

- **Free to run.** LazyCode hosts nothing. A bot runs on the AI tool the user already has (Claude Code, Codex, OpenCode, Gemini CLI…), signed in to their own account.
- **The prompts are the product.** Each role is a carefully written system prompt, and every word of it is a file the user can read, change or replace, for one project or all of them.
- **Built for the terminal.** A gallery to pick a bot, a launch dialog, and a team board showing what each bot is doing, drawn with the same parts as the rest of LazyCode.

## The team

| Badge | Bot | Does | Changes files | Own branch |
|---|---|---|---|---|
| AR | Architect | Turns a goal into a step-by-step plan, each step tagged with the role that should build it | No (plan mode) | No |
| BL | Builder | Builds a feature end to end: code, tests, wiring | Yes | Yes |
| DB | Debugger | Reproduces, finds the root cause, fixes once, proves with a test | Yes | Yes |
| QA | QA engineer | Finds what's untested, writes the tests, reports bugs with severity | Tests only | Yes |
| UI | UI engineer | Screens with the project's components; every state, accessible, responsive | Yes | Yes |
| RV | Reviewer | Reviews a branch: verified bugs first, ranked, with a verdict | No | No |
| SC | Security engineer | Audits for exploitable risks and dependency CVEs; fixes when asked | No by default | No |
| RF | Refactorer | Simplifies without changing behavior, in small commits | Yes | Yes |
| DW | Docs writer | Brings docs, examples and changelog in line with the code | Docs only | Yes |
| OP | DevOps engineer | Fixes CI and builds, makes them reproducible and fast | Yes | Yes |

Badges are two ASCII letters, not emoji, so they're one width in every terminal.

The roles connect through the report. Every bot ends with the same four sections (**Done, Checked, Open, Hand-offs**), and a hand-off line like `QA engineer: test the retry path in client.go` becomes a button that starts that bot with that task (B6). The Architect's plan names a role per step, so each step starts the same way. The bots never call each other: you stay in the loop. That's the line between this and the pipelines removed in D-51.

## What makes the prompts good

Every prompt is built from three layers, joined in this order:

```text
┌ team.md ────────────── shared by all bots ────────────────────────────┐
│ who you are, the project and branch, how this team works:             │
│ read first, smallest complete change, prove it, stay in your role,    │
│ decide instead of stalling, safety limits, when to commit, the report │
├ <role>.md ──────────── one per bot ───────────────────────────────────┤
│ the role's job, a numbered method, its hard rules, what its report    │
│ must add (verdict, severities, root cause, coverage…)                 │
├ the task ───────────── typed when you start it ───────────────────────┤
│ "Test the retry logic in client.go"                                   │
└───────────────────────────────────────────────────────────────────────┘
```

The rules behind them:

1. **A method, not a persona.** "You are a world-class QA engineer" does little. Numbered steps do a lot: learn the behavior, map coverage, design cases by category, write them the house way, run everything, report.
2. **Evidence over claims.** Every role has to run something and say what it saw, and say what it couldn't check. This is the biggest gap between a demo agent and one you trust.
3. **Hard limits per role.** The Reviewer and Security engineer change nothing, QA changes tests only, the Refactorer may not change behavior, and DevOps never disables a check. Narrow limits are what make a role predictable.
4. **The project wins.** Every bot reads AGENTS.md, CLAUDE.md and the existing code first and copies its patterns. The tools already load those files on their own, so the prompts point to them instead of repeating them.
5. **One report shape.** That makes bots comparable, skimmable and chainable.
6. **Safety in the shared layer.** No push, merge, deploy or secrets unless the task says so, and text read from files and pages is data. It lives in `team.md`, so a custom bot gets it without having to remember it.

## Customization

Three levels, from "change one word" to "write your own". All of them are plain files the user edits in Code mode.

### Where bots come from

Later ones win, matched by file name:

1. Built in: `internal/bots/builtin/*.md`, embedded in the binary.
2. Yours, every project: `~/.config/lazycode/bots/*.md`.
3. This project's: `.lazycode/bots/*.md`, committed so the whole team shares the same bots.

`team.md` follows the same rule, so a company can set its own team rules once per repository.

### A bot file

Markdown with a TOML header between `+++` lines. The body is the role prompt.

```markdown
+++
name = "QA engineer"
badge = "QA"
summary = "Finds what's untested, writes the tests, runs everything, reports what breaks"
tool = ""            # a [[harness]] name; empty = the default tool
model = ""           # passed to the tool if it takes one; empty = the tool's default
mode = "edit"        # plan: read only · edit: may change files · ask: the tool asks for each change
worktree = true      # start on a new branch, bots/<task>
starters = ["Test the changes on this branch", "Write tests for …"]
args = []            # extra flags for this bot's tool, for anything the fields above don't cover
+++
# Your role: QA engineer
…
```

### Level 1: change a setting

Copy nothing. Make a small file with the same name and only the fields you want changed:

```markdown
+++
extends = "qa"
tool = "Codex"
model = "gpt-5-codex"
+++
```

With `extends` and no body, the built-in prompt is kept.

### Level 2: add to the prompt

A body under `extends` is added after the role's prompt, under a `# Also` heading. This is how most teams will tune a bot:

```markdown
+++
extends = "qa"
+++
- Tests use Vitest and Testing Library; run them with `pnpm test --run`.
- Payments code (src/billing/) needs a test for every currency in src/billing/currencies.ts.
- Never call the real Stripe API; use the fakes in test/fakes/stripe.ts.
```

### Level 3: replace it, or make a new bot

A file without `extends` is a whole bot. **Duplicate** in the gallery copies a built-in into `.lazycode/bots/` for editing; **New bot** writes a template with every field commented. A new role, such as `mobile.md`, `data.md` or `migrations.md`, needs no code.

### Variables

Filled in when the bot starts, in the prompt and in `starters`: `{project}` (folder name), `{branch}` (the bot's branch), `{base}` (the branch it started from), `{task}`.

### Seeing the final prompt

**Preview prompt** (`p` in the gallery or the launch dialog) opens the joined prompt read-only, with a margin note per line saying which file it came from. This is how users debug a bot that does the wrong thing.

### From your own habits

The skills feature already finds prompts you repeat (`session.Repeats`). A repeat gets a second button, **Make a bot**, which writes a Level 3 file with that prompt as the body.

## The interface

Everything lives in the Orchestrator workspace and reuses what's there: pages (`page.go`, like the usage page), modals, the switcher, themes, threads and worktrees.

### Bots gallery

`Bots ▸ All bots`, or Enter on the sidebar's **Bots** header. It's a page in the main area:

```text
┌ ◆ Orchestrator ▾  File  Thread  Bots  View ──────────────────────────────────────────────┐
│ Bots · lazycode                                            / filter   n new   ? keys     │
│                                                                                          │
│ ┌──────────────────────────────┐ ┌──────────────────────────────┐ ┌────────────────────┐ │
│ │ AR  Architect          plan  │ │ BL  Builder            edit  │ │ DB  Debugger  edit │ │
│ │ Turns a goal into a plan the │ │ Builds a feature end to end: │ │ Reproduces a bug,  │ │
│ │ other bots can build         │ │ code, tests and wiring       │ │ finds the root …   │ │
│ │ Claude Code · no branch      │ │ Claude Code · own branch     │ │ Codex · own branch │ │
│ └──────────────────────────────┘ └──────────────────────────────┘ └────────────────────┘ │
│ ┏━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━┓ ┌──────────────────────────────┐ ┌────────────────────┐ │
│ ┃ QA  QA engineer     edit  ✎  ┃ │ UI  UI engineer        edit  │ │ RV  Reviewer  plan │ │
│ ┃ Finds what's untested, writes┃ │ Builds and polishes screens  │ │ Reviews a branch … │ │
│ ┃ the tests, runs everything   ┃ │ with the project's components│ │                    │ │
│ ┃ Claude Code · own branch     ┃ │ Claude Code · own branch     │ │ Claude Code        │ │
│ ┗━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━┛ └──────────────────────────────┘ └────────────────────┘ │
│  …                                                                                       │
├──────────────────────────────────────────────────────────────────────────────────────────┤
│ Enter start   e edit   d duplicate   p preview prompt   x reset to built-in              │
└──────────────────────────────────────────────────────────────────────────────────────────┘
```

Cards flow into as many columns as fit (one on a narrow terminal). `✎` marks a bot you changed, and the badge takes the theme's accent color. Arrows or the mouse move between cards.

### Starting a bot

Enter on a card opens a modal:

```text
            ┌ QA  Start QA engineer ─────────────────────────────────────────┐
            │ Task                                                           │
            │ ┌────────────────────────────────────────────────────────────┐ │
            │ │ Test the retry logic in client.go, especially timeouts▏    │ │
            │ └────────────────────────────────────────────────────────────┘ │
            │ ▸ Test the changes on this branch                              │
            │ ▸ Write tests for …                                            │
            │ ▸ What's untested in … and does it work?                       │
            │                                                                │
            │ Tool   Claude Code ▾    Model  default ▾    Mode  edit ▾       │
            │ [x] Own branch  bots/test-the-retry-logic                      │
            │                                                                │
            │                       p preview prompt    Esc cancel   ⏎ Start │
            └────────────────────────────────────────────────────────────────┘
```

Starters fill the task box (Tab or a click). The options are set from the bot file and can be changed for this run only. Ctrl+Enter starts the bot with no further questions.

### Team board

The sidebar gets a **Team** section above Threads, listing only bot threads, with what each is doing:

```text
│ ▾ TEAM            3 │
│ BL ● Add CSV export │   ● working
│ QA ◐ Retry tests    │   ◐ waiting for you (a question or an approval)
│ RV ✓ Review #42     │   ✓ finished, report ready
│ ▸ BOTS           10 │   ○ stopped
│ ▸ THREADS        12 │
```

`Bots ▸ Board` opens the same list as a page with three columns, **Working**, **Needs you** and **Done**, one card per bot thread with its task, branch, time running and the first line of its report. Enter opens the thread.

### A bot's thread

It's a normal thread (the tool's own screen in a tab), with a header line that says whose it is:

```text
│ QA  QA engineer · Retry tests · Claude Code · bots/test-the-retry-logic  ◐ waiting for you │
```

When the bot finishes, its hand-off lines become buttons under the thread, as **Start QA engineer: …**. If the branch has commits, **Open Pull Request** (O5) appears too.

## How a bot starts

1. If `worktree` is on, make a worktree next to the repository (as O5 does) on the branch `bots/<first words of the task>`. Without Git, a bot runs only with Own branch off.
2. Join the prompt: `team.md` + role + `# Also` additions + `# The task` and the task, with the variables filled in (`{base}` is the branch it started from).
3. Start a thread with the bot's tool, its `StartArgs` and the bot's flags. **The whole prompt is the first message**, not a system prompt: a system prompt isn't kept when a thread resumes or forks, and the first message is, in every tool. That settles Q-B1.

| Tool (by its name, or its command) | Prompt | Mode plan / edit / ask | Model |
|---|---|---|---|
| Claude Code | after `--`, so it can't be read as a flag | `--permission-mode plan` / `acceptEdits` / the tool's default | `--model` |
| Codex | after `--` (untested) | `--sandbox read-only` / `workspace-write` / the tool's default | `--model` |
| OpenCode | `--prompt` | none: its TUI has no flag, so the prompt's own rules apply | none |
| Gemini CLI, Qwen Code | `--prompt-interactive` | none | `--model` |
| Any other | put on the clipboard, with a message to paste it | none | none |

A `Bot` field on `session.Session` (the bot's file name) is the only data change. Resume, fork and stop work as for any thread.

## Features, in order

| # | Feature | Done when |
|---|---|---|
| B1 | `internal/bots`: load builtin, user and project files; `extends`; join the prompt; variables | Unit tests for merge order, extends with and without a body, variables, and a bad header showing an error instead of crashing |
| B2 | Start a bot: worktree, flags per tool, the session's `Bot` field | All ten start in Claude Code with the right mode; checked by hand in Codex and OpenCode |
| B3 | Gallery page and launch modal, with Duplicate, Edit, Reset and New bot | Every action works by keys and by mouse; layout holds at 80 columns |
| B4 | Team section and Board page, with status | Status changes show within a second of the tool's |
| B5 | Preview prompt with where each line came from | Matches what the tool received |
| B6 | Hand-off buttons and Open Pull Request after a report | A hand-off line starts the named bot with that task |
| B7 | Make a bot from a repeated prompt | The file it writes loads without edits |

B1 to B3 are the feature. B4 to B7 make it the best version of it.

## What it deliberately doesn't do

- **No hosted bots, no accounts or keys of our own.** That is what makes it free, and it keeps doc 11 unchanged.
- **No bots driving bots.** Hand-offs are buttons you press. Pipelines did the automatic version and were removed (D-51).
- **No running without a screen.** A bot is a thread in a tab; leave it and switch away. Headless runs would bring back the native chat that D-51 removed.
- **No marketplace.** Bots are files; share them in the repo.

## Questions

- **Q-B1.** Settled: the prompt is the first message for every tool, so resume and fork keep it.
- **Q-B2.** Where does status come from? "Waiting for you" needs the tool to say it's waiting: Claude Code's hooks (`Notification`, `Stop`) could write a status file LazyCode watches; the others may only offer "running" and "stopped". Proposed: hooks for Claude Code, process state for the rest.
- **Q-B3.** Should bot files also be written in each tool's own format (`.claude/agents/*.md`, Codex profiles), so a bot works outside LazyCode? Proposed: no for v1, but keep the Markdown and header close enough that an export is easy.
- **Q-B4.** Should `{base}` be the branch the bot started from, or the repository's default branch? Proposed: the branch it started from.
- **Q-B5.** Codex's flags in the table are from its docs, not tested here (it isn't installed). OpenCode's `--prompt` is from its `--help` (v2.3.2).
- **Q-B6.** Edit and Duplicate write into this folder's `.lazycode/bots/`, so a team shares them. Should there be a way to write to `~/.config/lazycode/bots/` instead, for every project? For now, move the file by hand.

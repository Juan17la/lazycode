# UX audit: what's repeated, unclear, or could be simpler

Made on 2026-12-06 from the `feat/pipeline-settings` branch, by running the real binary with an empty
config in a 160×45 terminal and opening every menu, view and panel, then checking the code behind them.

The short version: **LazyCode does everything VS Code's layout does, but each thing has 4 to 10
doors, under different names.** The fix is less about adding things and more about deleting doors
until each action has one obvious place, one palette entry and one key.

---

## 1. The "too many paths" problem, measured

How many ways each common action can be reached today:

| Action | Ways in | List |
|---|---|---|
| Find and run a command | **5 lists** | F10/Alt+M menus · F1/Alt+K *Shortcuts* · Help › *All Commands…* · `:` / Alt+X / Esc-then-`:` command bar · top bar buttons |
| Start an AI session | **10** | Alt+Shift+A · ◆ › New Thread… · Terminal › New AI Session… · `:session` · `:term claude` · dock `✻+` · Orchestrator sidebar `✚ New` · Orchestrator header `✚ New thread` · `n` in the sidebar · W / ◆ › New Thread in a Worktree… |
| Open a terminal | **7** | Alt+Shift+T · Terminal › New Terminal · `:term` · dock `❯+` · status bar `❯ Terminal` · Alt+T (shows dock with a shell) · Orchestrator's *Thread Terminal* (also Alt+T) |
| Run the project | **8** | Alt+R · `▶ Run` top bar · Terminal › Run This Folder / Restart / Stop · `:play`, `:p`, `:play all`, `:play stop`, `:play restart` · Terminal › Running Here… |
| Settings | **7** | Alt+S · ⚙ · File › Settings… · View › Appearance… · View › Themes… · `:config` (opens TOML) · Settings › Open config.toml |
| Close a tab | **7** | Ctrl+W · Alt+Q · × · middle click · `:close` · File › Close Tab · ◆ › Close Thread |
| Find in folder | **5** | Alt+F · sidebar `⌕ Search` · Edit › Find in Folder · View › Search · `:search` |

Four or five ways is normal (key + menu + palette + click). Seven to ten is what makes it feel like
"4 paths to do the same thing": the doors don't just repeat, they lead to **different things** that
look alike (see §3).

### The worst one: four lists of commands

| List | Shows | Enter does |
|---|---|---|
| Menus (F10) | ~90 items in 9 menus | runs it |
| Shortcuts (F1) | every action + its key | **changes the key** |
| All Commands (Help menu) | every `:command` | runs it |
| Command bar (`:`, Alt+X) | an empty `:` line, no list | runs what you type |

Same actions, four UIs, and Enter means different things in two of them. In VS Code, **F1 is the
command palette**: one fuzzy list that shows each command's key and runs it. Rebinding lives
somewhere else (Keyboard Shortcuts editor).

**Proposal:** one palette on F1 (and keep Alt+X, Ctrl+Shift+P if the terminal can tell it apart).
Each row: label · key · `:alias`. Enter runs. A second key (e.g. Ctrl+K on the row) rebinds.
Typing `:` at the start keeps the Vim-style text commands working, with completion. Delete
*All Commands* and the bare command bar. Shortcuts becomes "Keyboard Shortcuts…" in Settings.

---

## 2. First launch: too much at once

What a new user sees, in order:

1. **Welcome modal** doing five jobs: theme, auto-save, four language servers to install, a paragraph
   on key families ("Alt+letter goes or shows, Alt+Shift+letter makes, Ctrl+Space goes in and out of
   a tab…"), and an update-check privacy notice.
2. **Main window** with hints in four places at once:
   - status bar: `Enter open · Tab go to editor · : commands · F10 menu · Alt+P projects · Alt+D folders · Alt+T terminal · F1 keys` (8 hints)
   - empty editor: `Enter open the selected file · Alt+T terminal · Alt+Shift+A AI session · F10 menus`
   - top bar right: `▶ Run ⚙ ?`
   - status bar right: `❯ Terminal`
3. A menu bar with **9 menus** (◆ Code, File, Project, Edit, View, Go, Terminal, Git, Help), the
   first of which is mostly AI-thread actions even in Code mode.

**Proposals**

- Welcome: keep it to the theme only, or drop the modal and open a *Welcome* tab (like VS Code) that
  can be closed and reopened from Help.
- Language servers: offer each one the first time you open a file of that language, as a one-line
  message ("Go files work better with gopls. Install? [y/n]"). That's what VS Code does with
  recommended extensions.
- Key families: move to the Welcome tab / Tips. Nobody learns a grammar from a dialog.
- Update notice: one line in the Welcome tab, or in Settings next to the toggle.
- Status bar: **state, not hints**, like VS Code: branch, errors, what's running, Ln/Col, language,
  wrap. At most one hint: `F1 commands`.
- Empty editor: three lines max (`Ctrl+P open file · F1 commands · Alt+Shift+A AI`).

---

## 3. Things that look the same but aren't

These are the real source of confusion, more than the extra keys.

### Terminals live in four places

| Kind | Where | Started by |
|---|---|---|
| Dock terminal | bottom dock | Alt+Shift+T, `❯+` |
| Terminal tab in the editor area | editor splits | Alt+V moves a dock terminal there |
| Run service | the Run page, **outside the panes** (`runs.go`: "a terminal of its own, outside the panes") | Alt+R, `:play` |
| Thread terminal | drawer above the composer in Orchestrator | Alt+T *in Orchestrator* |

And AI sessions can be either an Orchestrator thread or a raw terminal tab (`:term claude`).
*Terminal › Running Here…* exists only because there's no single place that shows all of them.

**Proposal:** one bottom panel, like VS Code's. Its tabs are shells, run services and (optionally)
AI tool terminals. Run services become tabs there named after the service (`▶ api`, `▶ web`), so
"what's running" is always visible in one strip. Then *Running Here…* can go.

### Alt+T means two things

Alt+T toggles the dock in Code, and opens the thread's terminal drawer in Orchestrator. Same key,
different panel, depending on a mode you might not notice.

### Two modes for one window

Code and Orchestrator swap the whole window (sidebar, main area, status bar label, Alt+T meaning).
The ◆ mode menu then mixes "switch mode" with 13 thread actions (Model…, Effort…, Interrupt, Undo
Turn…, Commit Thread…) that are **shown even with no thread open**. `menuItem` has no `enabled`
field (`internal/app/menubar.go:23`), so nothing can be greyed out.

VS Code's answer to the same problem is: the chat is a **view** (in the secondary sidebar, or as an
editor tab), and the thread list is an activity bar entry. You can maximise it, but it's not a mode.

**Proposal:** make AI an activity bar view (threads, pipelines, history) whose chat opens as an
editor tab or in the right sidebar. Keep Alt+A as "focus/maximise AI" instead of a mode switch.
Thread actions move to the thread's own header/context menu, where they only appear when a thread
exists. This is the biggest change in this list, so it's worth deciding on its own.

### Same item in two menus

- *All Folders in Files* is in Project **and** View.
- *Open Folder…* is in the project list's items **and** the folder list's items **and** Project menu.
- *Find in Folder* (Edit) and *Search* (View) are the same action.
- *Show or Hide Dock* (Terminal) and *Terminal Dock* (View) are the same action.
- *Themes…* and *Appearance…* are in View **and** inside Settings.

---

## 4. Run, specifically

What it is today (Alt+R or `▶ Run`):

```
 Current folder › lazycode        ▶ Start all a   ■ Stop all X   + Add command n   ⊞ Grid g   ⌕ Filter /   ⌫ Clear c
 ≡ All logs                       │ Found in lazycode
 lazycode  what to run?           │ Enter runs what's ticked, and remembers it for next time. Space ticks, e edits, n adds.
 ☐ keytest  go run ./cmd/keytest  │
 ☐ lazycode go run ./cmd/lazycode │ Enter runs:
 ☐ storecheck go run ./cmd/store… │ Not ticked, and selected: ☐ keytest …
```

Problems:

1. **It takes over the whole window.** You can't see code and logs together, which is the whole
   point of running while editing. VS Code shows run output in the bottom panel.
2. **Tick-then-Enter** is a new idea to learn ("Enter runs what's ticked"). VS Code's model is: pick
   one, press F5. Run several = a compound config.
3. **Button labels with key letters glued on** read like words: "Start all a", "Stop all X",
   "Clear c". Elsewhere keys are shown on the right or as `[a]`.
4. **Five names for one idea:** Run, play (`:play`, `:p`), environment ("Run this folder's
   environment"), services, "What's Running" / "Running Here".
5. Run services aren't in the dock, so a running server isn't visible from the code view except
   through the top bar button's colour.
6. Upper-case `X` for stop-all is the only capital-letter key in the app.

**Proposal (VS Code-shaped):**

| | VS Code | LazyCode, proposed |
|---|---|---|
| Where commands are listed | Run and Debug view / tasks | A **Run** view in the activity bar: services found + saved, each row with ▶ / ■ / ⟳ |
| Where output goes | Terminal panel tab per task | A **bottom panel tab per service** (`▶ api`), next to shells |
| Start the default | F5 | **F5** (or Alt+R) starts the folder's default, asks once which if there's no default |
| Stop / restart | Shift+F5 / Ctrl+Shift+F5 | **Shift+F5** / **Ctrl+F5** |
| Run one-off | Terminal › Run Task… | Palette: "Run: api", "Run: web", "Run: all" |
| Menu | Run menu | A **Run** menu replacing those three items in Terminal |
| Command | — | `:run`, `:run stop`, `:run all` (keep `:play` as an alias for a while) |

"Ticked" becomes "default": a ★ on the rows that F5 starts. No checkbox step on first run: F5 with
nothing set opens the list and Enter on a row both starts it and makes it the default.

Grid view (⊞) and All logs stay as panel options (split the panel, or an "All" tab).

---

## 5. Layout: going to the VS Code shape

Today:

```
 ◆ Code  File Project Edit View Go Terminal Git Help        ✻ Current folder › lazycode  ⎇ branch │ ▶ Run ⚙ ?
 ▤ Files  ⎇ Git  ⌕ Search      ┃  Editor   • app.go ×                                       ◫ ⊟
 ▸ cmd                         ┃   1 package app
 ...                           ┃
 FILES  Enter open  Tab go to editor  : commands  F10 menu  Alt+P projects  Alt+D folders  Alt+T terminal  F1 keys   ❯ Terminal
```

Proposed:

```
 File Edit Selection View Go Run Terminal Help              shop › shop-api                    ⎇ main
┌──┬────────────────┬─────────────────────────────────────────────────┬───────────────┐
│▤ │ EXPLORER       │ orders.go ×  store.go                       ◫ ⊟ │ (right side:  │
│⌕ │ ▸ cmd          │  1 package main                                 │  AI chat when │
│⎇ │ ▸ internal     │                                                 │  open, Ctrl+B │
│▶ │   main.go      │                                                 │  style toggle)│
│✻ │                ├─────────────────────────────────────────────────┤               │
│  │                │ TERMINAL  ▶ api ●  ▶ web ●  bash             ▾ ×│               │
│⚙ │                │ $ go run .                                      │               │
└──┴────────────────┴─────────────────────────────────────────────────┴───────────────┘
 ⎇ main ↑1   ▶ 2 running   ✻ 1 thread working          Ln 12, Col 4   Go   Spaces: 4   NoWrap
```

What changes, piece by piece:

| Today | Proposed | Why |
|---|---|---|
| `Files · Git · Search` tab strip at the top of the sidebar | A 3-column **activity bar** on the left: ▤ Files, ⌕ Search, ⎇ Git, ▶ Run, ✻ AI, ⚙ at the bottom | One place for every view, same as VS Code; the strip gets cramped at 34 columns |
| `Editor` label before the tabs | Remove | Takes 10 columns and says nothing |
| Run is a full-window page | Run view in the sidebar + output in the bottom panel | §4 |
| Orchestrator is a window mode | AI view in the sidebar + chat in an editor tab or right sidebar | §3 |
| ◆ mode menu first in the bar | Remove; thread actions go to the AI view/thread header | It's the first thing on screen and mostly AI |
| Project menu | Merge into **File** (Open Folder…, Add Folder to Project…, Switch Project…, Close Project) | VS Code puts workspace folders in File |
| Git menu | Remove; actions live in the Git view and the palette | VS Code has no Git menu |
| Edit menu with 25 items | Split into **Edit** (undo/clipboard/find/comment) and **Selection** (cursors, lines, select) | Same split as VS Code |
| *Format File*, *Rename Symbol* in Edit | Move to a right-click / Go menu | They're language actions |
| Terminal menu with Run items | Add a **Run** menu; Terminal keeps only terminals | |
| Top bar `▶ Run ⚙ ?` | Remove; Run and ⚙ are in the activity bar, ? is F1 | Duplicates |
| Status bar hints | State only (branch, running services, threads, position, language) | §2 |

### Keyboard: keep it, make it predictable

The Alt+letter families are good and should stay, because many VS Code keys can't reach a terminal
app (Ctrl+Shift+letter and Ctrl+` often arrive as something else). Changes worth making:

| Today | Proposed | Note |
|---|---|---|
| F1 = Shortcuts | **F1 = command palette** | Same as VS Code |
| Alt+K = Shortcuts | Keep for Keyboard Shortcuts (rebinding) | |
| Ctrl+R = replace | Also bind **Ctrl+H** | VS Code key; Ctrl+R stays |
| Alt+R = Run page | **F5** = run default, Shift+F5 stop, Alt+R = Run view | VS Code keys work in terminals |
| Alt+Q and Ctrl+W both close; menu shows Alt+Q, README says Ctrl+W | Show **Ctrl+W** in menus; Alt+Q only as the from-inside-a-terminal fallback | |
| Alt+T doesn't work inside a terminal (dock stays open) | Add Alt+T to the keys that leave a terminal | VS Code's Ctrl+` toggles from inside the terminal; verified it doesn't here |
| Ctrl+P typed into bash while the dock had focus | Consider letting Ctrl+P, F1 and F10 through, like VS Code's `commandsToSkipShell` | Verified: Ctrl+P went to the shell |
| Alt+T means dock in Code, drawer in Orchestrator | One meaning | §3 |

---

## 6. Names: one word per thing

| Thing | Words used today | Pick one |
|---|---|---|
| A folder in a project | folder, directory (`directory.switch`, `:dir`, "Switch Folder") | **folder** in the UI; keep `:dir` as an alias |
| The bottom area | dock, Terminal Dock, bottom panel, "the other area" | **panel** (VS Code) or **dock**, but one |
| Right/left extra panel | Second Panel, other panel | **secondary sidebar** or **right panel** |
| An AI conversation | AI session, thread, session, sessions | **thread** (the newest word) |
| The AI window | Orchestrator, AI mode (`:ai`), AI (status bar), Code or Orchestrator | **AI** if it becomes a view |
| Running the project | Run, play, environment, services, What's Running, Running Here | **Run** and **service** |
| Project-wide search | Search, Find in Folder, Find in this folder, search this directory | **Search** |
| The command list | commands, command bar, All Commands, Shortcuts, keys | **command palette** and **keyboard shortcuts** |

Status bar mode labels (`FILES`, `EDIT`, `TERM`, `RUN`, `AI`, `GIT`, `SEARCH`) read like Vim modes.
LazyCode isn't modal, so they can go once focus is shown by the border colour (which it already is).

---

## 7. Small bugs found along the way

| What | Where seen | Detail |
|---|---|---|
| Dock header overwritten by the empty-editor text | Alt+T with no tabs open | Header reads `Terminal n ⏵ bash × ted file` — "ted file" is left from "open the selected file" |
| Git panel truncates its own text at the default width | Alt+G at 160 cols | "no up", "⑂ Bran", "Message (Enter to commit on", footer "c write message, p l f push pul"; the footer also repeats the status bar |
| AI actions shown with no thread | ◆ menu in Code mode | Model…, Effort…, Interrupt, Undo Turn…, Commit Thread… etc. No way to disable (`menuItem` has no `enabled`) |
| Shortcuts list's Enter rebinds instead of running | F1 | Surprising if you came to *do* the thing |
| Dock buttons are bare glyphs | `❯+ ✻+ ▾ ⇱` | No labels; the hint `n` is glued to "Terminal" |
| Stale guide | `docs/guide/coming-from-vscode.md` | "Not there yet" lists comment toggle, go to line, move line — all exist now (Edit and Go menus). Its table says plugins are planned; they exist |

---

## 8. Suggested order

Each step stands on its own and makes the next one smaller.

1. **One command palette on F1** (§1). Deletes three UIs. Biggest win for "too many paths".
2. **Trim first launch and the status bar** (§2). Small, very visible.
3. **Fix the small bugs and the stale guide** (§7) and rename to one word per thing (§6).
4. **Run into the sidebar + bottom panel, with F5** (§4). Also merges terminals into one panel (§3).
5. **Activity bar + menu reshuffle** (§5). Mostly layout code, few behaviour changes.
6. **Decide on Orchestrator as a mode vs a view** (§3). Largest change; the pipeline designs in
   `docs/images/` would live inside the AI view either way.

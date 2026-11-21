# Changelog

All notable changes are listed here, in the [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) format. Versions follow [Semantic Versioning](https://semver.org/). Before 1.0, anything may change, except that your own files (config, keys, projects) keep migrating.

## [Unreleased]

### Fixed

- A message set by a click, such as "Deleted a.txt. Ctrl+Z brings it back.", stays on the status line. The button's release used to wipe it at once.
- In Orchestrator's chat, scrolling up holds still while new text arrives, Page Up and Down move a screen at a time, and a ↓ pill says how much is below and jumps back to it.
- A pipeline no longer stalls without a word when an agent asks to run a command: its box said "needs you" while the text under the flow said "Working…". The request now shows there, y, a or n answers it from the pipeline, and the pipeline's header and the sidebar say which agent is waiting.
- Orchestrator's header buttons stay in sight when a thread's name or folder is long. They used to be pushed off, leaving no way back to the pipeline from an agent's thread but the ◆ menu.
- Deleting or renaming a file that's open in a tab now works: the tab closes first (a renamed file reopens under its new name), and unsaved changes are asked about. Before, it only said to close the tabs, and clicking a file opens it, so it nearly always refused.

### Added

- Orchestrator's sidebar has New, Pipeline and Close under its title, and while there's a pipeline, a line with what it's doing (or which agent needs you) that opens it.
- A pipeline's decisions (approve the plan, correct failed tests, approve the work) show over the agent's text in the pipeline, not only in the status line.
- Orchestrator's header has buttons to start a new thread, open the pipeline, and close what's open (the pipeline asks first if it's running). Narrow windows show them as icons. The ◆ menu has New Thread and Close Thread too, and Alt+Q closes a thread or the pipeline as it closes a tab in Code.
- Orchestrator's chat shows your messages on a tinted shade with room around them, and code and command output on a block of their own, with the language named instead of the raw fence.
- **Orchestrator** (Alt+A, or ◆ at the left of the menu bar): the whole window switches between Code, the editor with no AI in it, and Orchestrator, for AI threads. Each mode keeps where you were.
- **History**: the past sessions of Claude Code, Codex and OpenCode, from every project. Read one, resume it, fork it (F), pin it (P), rename it (F2), archive it (Delete) or search everything (/). The tools' own files are never written. It's grouped by Today, Yesterday, This week, This month and Earlier, the last two folded, and shows each session's folder when the sidebar is wide enough.
- **Native chat** for Claude Code threads: highlighted answers, folded tool calls, approvals and Claude's questions in the chat, a composer with @ files, / commands, history and a queue, Esc twice to interrupt, model, effort and permission mode (a coloured badge on the composer's edge when edits aren't asked for, like plan mode or accept edits), and the context and cost. The chat sits in a column with margins, no wider than 110 columns. Open in Terminal shows the same chat in the tool's own screen.
- **Changes and review**: the files a chat's edits changed and the agent's todo list in the sidebar, each file's diff in the main area by turn, comments on a diff line sent to the agent, and Undo Turn.
- **Pipelines** (◆ › Pipeline): one prompt goes through Claude Code agents drawn as a flow: Plan, then columns of agents, then Report. Add Implement, Test or Document columns, give a column as many agents as you need (up to 5) and its constraints, and give each agent its own model, effort and task, so three implementers can work at different efforts on different parts, or testers on different checks. You approve or re-roll the plan (with a note if you like), failed tests ask whether to send their reports back to Implement or stop, and the finished work is approved or re-rolled before the report. Every agent is a thread of its own: Enter on its box opens it.
- **Parallel agents**: threads in their own worktree and branch (W), commit, merge back and open a pull request from the ◆ menu, and a terminal per thread in a drawer (Alt+T).

- **Start window**: LazyCode's app icon (search for it in your system's apps) opens the default terminal on a window that waits for you to choose a folder: one of your projects', or any other with Open a folder…. `lazycode --pick` does the same from a terminal. The development install script now creates the icon too.

### Changed

- AI tabs and the AI view moved from Code to Orchestrator. Alt+A switches modes instead of AI mode.
- A rule sets the menu bar and the status line apart from the panels, and border lines now join where they meet (┬ ├ ┼ ┴).
- The menu bar shows the mode as a coloured label, spaces its menus out on wide windows, and keeps the project, folder and branch together on the right. Heavy rules frame both bars.
- Orchestrator's sidebar counts the threads, shows when each started and when each past session was last used, colours its sections, and keeps the folder and today's date at its foot. A thread's title line shows its folder and when it started.
- Terminal and Help open plain menus like the others. The terminals running here are under Terminal › Running Here…, and the tips under Help › Tips….
- Picking a folder (Open Folder, Add Folder to Project) is a tree you open and close in place with → and ←, with its buttons in a row above it: Open or Add (S), Parent (U), Path… (P), Hidden (H) and Cancel (Esc).
- Chats read as turns: your messages sit on their own shade with ❯, answers start with ●, tool calls stay together with their ✓ on the right, and past sessions are drawn the same way. The line under the composer shows the model as a label, the permission mode in its colour, and a context meter.

## [0.1.0] - 2026-11-13

The first release. LazyCode is a code editor that runs in your terminal, made for writing code next to AI tools. Install it with one command:

- Linux and macOS: `curl -fsSL https://raw.githubusercontent.com/Juan17la/lazycode/main/install.sh | sh`
- Windows: `curl.exe -fsSL https://raw.githubusercontent.com/Juan17la/lazycode/main/install.ps1 | powershell -NoProfile -Command -`

### What's included

| Area | In this release |
|---|---|
| Editor | Tabs, splits, two panels, a file tree, ordinary keys (no modes), multiple cursors, find and replace, undo, word wrap, mouse and drag, safe saves and crash recovery |
| Projects | Projects made of several folders, switched with Alt+P and Alt+D |
| AI tools | Claude Code, OpenCode and Codex out of the box, and any command-line tool. Sessions per project and folder that sleep and resume, AI mode (Alt+A), and live updates of files a tool changes, with the changed lines marked |
| Terminals | Terminal tabs and a dock under the code, and `:play` to run a project |
| Git | Status, stage, commit, branches, merge, diffs and history. GitHub through `gh` |
| Languages | Syntax colours for ten languages, and go to definition, rename and format through language servers |
| Look and feel | A menu bar, right-click menus, twelve themes, and every key listed and changeable (F1) |
| Extending | Lua plugins, and a store of reviewed plugins and language packs |
| Platforms | Linux (any 64-bit distro), macOS 12 or newer, and Windows 10 and 11, on Intel, AMD and ARM |

### Not yet

These are known gaps, and the next things to work on:

- **AI development features.** Today you follow an AI tool through marked lines in open files and the Git view. Next: a list of every file a session changed, with its diff, so a whole task can be reviewed at once, and better ways to hand work between sessions and tools.
- **Full compatibility with every terminal.** LazyCode is tested in Kitty, Windows Terminal and macOS Terminal. Some terminals and programs keep keys for themselves: macOS uses Ctrl+K in place of Alt, tmux and screen can take Alt and Ctrl+B, and some desktops take Alt+F2. The goal is every key working in every terminal. Until then, every action also has a `:` command and can be given another key in `keys.toml`.
- **Autocomplete and diagnostics** from language servers, and more languages through the store.
- **Signed releases.** Releases are checked by SHA-256 but not signed, so macOS and Windows warn the first time they run.

### Added

- Installs everywhere with curl: one static Linux program for any 64-bit distro (Alpine and old glibc too), macOS 12 or newer on Intel and Apple silicon, and Windows 10 and 11 on Intel, AMD or ARM through `curl.exe ... | powershell -Command -`.
- AI mode: Alt+A, even from inside a tool, swaps the editor for every session grouped by project and folder, beside the tool you used last. Alt+A again goes back. Alt+, and Alt+. go through the sessions. The panel's AI view groups them the same way, and is `:sessions`.
- Switching is a key away from anywhere. Ctrl+Space goes out of a tab and back in (Ctrl+\\ still leaves), and Alt+P, Alt+D, Alt+W and Alt+V work inside terminal and AI tabs. The project and folder lists open on the previous one, so Alt+P then Enter goes back, 1–9 pick, the same key again moves down, and Esc closes in one press.
- A Project menu in the menu bar, and F2 to rename a file in Files or a session in AI. N in Files makes a file. `:move` moves a terminal between the editor area and the dock.
- Alt+Tab moves focus between areas. Projects and AI sessions can be deleted, and panel tabs show their names.
- The Git view has two sections, shows changes as a tree in groups, and has quick stage, icons and scrolling.
- The shortcuts list is grouped by task: Move around, Show, Make and run, This file, Lines and cursors, Language, App.
- GUI-style windows in the terminal: a menu bar (File, Edit, View, Go, Terminal, Git, Help), right-click menus, close buttons on tabs, buttons on tab bars, and a clickable status line.
- A dock under the code holds terminal and AI tabs, which look different from file tabs. It can be hidden while its tools keep running.
- Menus for settings, appearance, themes (with live preview), plugins and shortcuts, and forms for a new project, a new directory and a new file. Each has a command as well.
- Mouse dragging: select text, move tabs, resize panels, the dock and splits, and drag a scroll bar. Double and triple clicks select a word and a line. Dragging in a terminal tab copies what's selected.
- Word wrap (Alt+Z or `:wrap`), and `ui.text_style`.
- A right-click menu in the file tree: new file, new folder, rename and delete.
- VS Code style editing: closing pairs, surrounding a selection, adding cursors with Alt+Up and Alt+Down or Alt+click, moving, copying and deleting lines, commenting, and deleting by word.
- Delete in the file tree removes a file or folder without asking, and Ctrl+Z brings it back until you quit.
- Dragged sizes are remembered after quitting, and tabs can be dragged between splits.
- A folder browser (File > Open Folder or `:dir open`) that reaches any folder on the device. The project and directory switchers offer new projects and other folders, and are also a key away (Alt+P, Alt+D).
- The project and folder names in the top bar, and Terminal and Help in the menu bar, open windows that list what's there, with × to remove a folder or close a terminal or AI session.
- Clearer layout: the area with focus gets a thick border and a solid title bar, code and dock areas show their name, panels have a rule under the title and an inset, and windows have padding, section rules and gaps between options when they fit.
- Big pastes are quick and keep their line breaks. A paste with nowhere to go says so.
- Easier to start with: one word for each thing (Files, Folder), hints that fit where you are and are never cut off, a clearer empty screen, `:messages` for what the status line said, shortcuts you can look up by key, forms a stray click can't close, and a real dialog before deleting.
- Alt+Q closes a tab, even from inside a terminal. The status line of a terminal has Close and Leave buttons.
- Tools that ask for the mouse now get the whole drag, so they can select text themselves.
- More colour throughout: coloured borders that show focus, a colour per view, and a status line with a mode label.

### Changed

- Shortcuts now follow families: Alt+letter shows, Alt+Shift+letter makes, Ctrl+letter acts on the file. Project is now Alt+P (was Alt+O), run Alt+R (was Alt+P), AI sessions Alt+A (was Alt+I), split Alt+Shift+S (was Alt+S), replace Ctrl+R (was Alt+H), and format F3 (was Shift+Alt+F). `keys.toml` still overrides any of them.
- Terminal and AI tabs always open in the dock, so a split can't hold a terminal any more.

### Added in earlier work

- A terminal editor: tabs, splits, two panels, a file tree, the mouse, and a command bar (`:`).
- Editing with ordinary keys (no modes): undo and redo, copy, cut and paste, multi-cursor editing, find and replace, safe saves, crash recovery, and files up to 100 MB.
- Projects made of several directories, with a project and directory switcher.
- Terminal tabs running any command, and AI tool sessions that sleep when idle and resume the same chat.
- `:play` to run a directory's project, and live updates of open files that change on disk, with modified-line markers.
- Search across a directory, with a preview of every change before a replace.
- Git view (status, stage, commit, branches, merge, diffs) and GitHub through `gh`.
- Syntax highlighting for Go, Python, JavaScript, TypeScript, Rust, C, JSON, shell, HTML and CSS.
- Language server actions (go to definition, rename, format) for `gopls`, `pyright` and `typescript-language-server`.
- First-run onboarding.
- Settings in `config.toml` and key bindings in `keys.toml`, applied on save.
- A daily update check against GitHub's latest release (it can be turned off) and `:update` to install a new version. `lazycode --version` prints the version.
- Install scripts for Linux, macOS and Windows that verify a SHA-256 checksum, and an app icon that opens LazyCode in your default terminal.
- Binaries for Linux (amd64, arm64), macOS (amd64, arm64) and Windows (amd64). They are not signed.
- Twelve themes including Gruvbox, Dracula, Nord and Tokyo Night, chosen with `:theme`, and `[ui.colors]` to change any colour. Richer syntax colours, panel and file icons, and Git state colours in the file tree.
- User guides in `docs/guide/`.
- Lua plugins from the config folder, added only after you accept what each one says it does, with `:plugin` to list, turn on and turn off. See `docs/guide/plugins.md`.
- A plugin store: `:store` browses reviewed plugins, verifies what it downloads against a pinned commit and checksum, and asks before adding it. Language packs add a language server, colours from text rules, or both.

[Unreleased]: https://github.com/Juan17la/lazycode/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/Juan17la/lazycode/releases/tag/v0.1.0

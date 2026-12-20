# Changelog

All notable changes are listed here, in the [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) format. Versions follow [Semantic Versioning](https://semver.org/). Before 1.0, anything may change, except that your own files (config, keys, projects) keep migrating.

## [Unreleased]

## [0.2.0] - 2026-12-20

### Added

- ▶ Run (and Alt+R) opens the Run window over whatever is open: the folder's commands, each with the folder it runs in, whether it's running, and the last lines the chosen one printed. Add command takes the command and its folder (such as `npm run dev` in `web/` and `docker compose up db`), Run all starts the ticked ones together, Enter or a click starts or stops one, `e` edits one, and Logs opens the full page. `:play` still starts the remembered ones at once.
- Bots, made simpler: Orchestrator's sidebar has ✚ New thread and ◇ New bot. New bot shows the bots beside your threads, and one click opens a bot as a chat: it says what it does, suggests tasks, shows how it works and its rules, and a task box at the foot starts it, with the tool, mode and branch as chips under it. ✚ Make your own makes a bot in five steps with no file to edit: start from a bot (or a blank one), name it, keep or drop each part of its instructions and add rules of your own, choose how it runs, and review what it's told.
- Lazy Bots: AI teammates with one role each, on the AI tool you already have. Alt+B (or `:bots`, or ◇ Bots in Orchestrator) shows ten: Architect, Builder, Debugger, QA engineer, UI engineer, Reviewer, Security engineer, Refactorer, Docs writer and DevOps engineer. Pick one, give it a task (or one of its starters), and it starts as a thread, on a branch of its own in a worktree when it changes code. Each has a prompt with a step-by-step method, the limits of its role, and the same report at the end: Done, Checked, Open, Hand-offs. Every bot is a Markdown file you can change: `e` adds to a bot or changes its tool, model, mode or branch, `d` copies its whole prompt to rewrite it, `n` makes a new one, and `x` goes back to the built-in one. They go in `.lazycode/bots/` so a team can commit them, or in `~/.config/lazycode/bots/` for every project, and a `team.md` there replaces the rules every bot shares. See doc 18.
- A command palette on F1, as in VS Code: every command from the menus and the shortcuts in one list, each with its key, or its `:` command when it has no key. Type any words of a name in any order (`git push`, `wrap word`) and Enter runs it. It takes the place of Help › All Commands. The Shortcuts window, where a key is changed, stays on Alt+K, and the ? in the top bar opens the palette.
- Suggestions as you type in a file, as in VS Code: a list under the cursor with the language's snippets (type `for` and pick the `for` loop) and what its language server suggests, such as a component's name or a method after `.`. Up and Down choose, Enter or Tab puts it in, Esc closes it, and Alt+/ asks for suggestions where nothing is typed yet. The server starts the first time you type a word it could complete. The list opens on each character the server asks for, such as `/` and `"` in an import, so a path like `./components/Bu` completes to the file. Picking a name from a package that isn't imported yet adds its import, as VS Code does. Matching works like VS Code's: letters in order, ranked by the starts of words (`gEBI` finds `getElementById`), and the list keeps asking the server as you type when its first answer was partial. A snippet's placeholders are filled in turn: Tab goes to the next, Shift+Tab back, and one written in several places, such as the `i` of a `for` loop, changes everywhere as you type. Each suggestion shows its kind (ƒ a function, ◆ a variable, ■ a type, ▤ a file), the letters you typed stand out, and the chosen one's signature and documentation show beside the list. Page Up and Page Down move a screen at a time, the wheel scrolls it, and a click puts one in. Typing `(` or `,` in a call shows the function's parameters over it, the one you're on picked out, as VS Code's parameter hints do. Without a server, or where it has nothing, the list offers the words of the file and of the other open files of its language. Inside a string that's a path (`"./`, `"../`, `#include "`, `src="`), it lists the files there, and picking a folder lists what's in it; in a JavaScript or TypeScript import the extension is left out. F12 or Ctrl+click on such a path opens its file, trying the extensions an import leaves out and a folder's `index` file. As in VS Code, the list doesn't open by itself in comments or in Markdown and text files, so Enter still starts a new line there; Alt+/ asks.
- Problems from the language server, as in VS Code: a wavy underline in the problem's colour, the line number in red or yellow, how many errors and warnings in the status bar, and the message of the one on the cursor's line where the hints go. F8 and Shift+F8 go to the next and previous one. Servers are sent the text when typing pauses, so they check it as you go.
- Alt+I (Ctrl+K then I) shows what the server says about the name under the cursor, its signature and docs, with the problems there, until the next key.
- More languages: C and C++ (`clangd`), HTML, CSS and JSON (`vscode-langservers-extracted`, VS Code's own servers), shell scripts (`bash-language-server`) and YAML (`yaml-language-server`), Java (`jdtls`), C# (`csharp-ls`), PHP (`intelephense`), Ruby (`ruby-lsp`), Lua (`lua-language-server`) and TOML (`taplo`), in the plugin store and the first-run screen, with snippets for C, Java, C#, PHP, Ruby, Lua, HTML (`html5` for a page), CSS and shell. Syntax colours for C++, C#, Java, PHP, Ruby, Lua, YAML and TOML.
- Servers get the settings VS Code gives them: Python's server uses the project's virtual environment (`.venv`, `venv`, `env` or the activated one), so installed packages are found; TypeScript suggests exports from modules not imported yet and adds the import; Go fills a call's parameters in as placeholders. A language pack can set its server's `settings` and `init_options` in `language.toml`.
- Ctrl+click on a name goes to its definition, like F12, even in another file: a React component used in a tag opens the file that defines it.
- Rust, through `rust-analyzer` (`rustup component add rust-analyzer`), for definition, rename, format and suggestions.
- Language support in the plugin store (`:store`): install Go, Python, TypeScript/JS and Rust support all at once, or one at a time. It shows even offline, and asks before it runs anything. Each picks the first way this machine has, on Windows, Linux or macOS: the language's own tool (`go`, `npm`, `rustup`), then `pipx` or `pip` for Python, then Homebrew.
- Orchestrator's header has buttons to start a new thread, see usage, and close what's open. Narrow windows show them as icons. The ◆ menu has New Thread and Close Thread too, and Alt+Q closes a thread as it closes a tab in Code.
- **Orchestrator** (Alt+A, or ◆ at the left of the menu bar): the whole window switches between Code, the editor with no AI in it, and Orchestrator, for AI threads. Each mode keeps where you were.
- **History**: the past sessions of Claude Code, Codex and OpenCode, from every project. Read one, resume it, fork it (F), pin it (P), rename it (F2), archive it (Delete) or search everything (/). The tools' own files are never written. It's grouped by Today, Yesterday, This week, This month and Earlier, the last two folded, and shows each session's folder when the sidebar is wide enough.
- **Parallel agents**: threads in their own worktree and branch (W), commit, merge back and open a pull request from the ◆ menu, and a terminal per thread in a drawer (Alt+T).
- **Start window**: LazyCode's app icon (search for it in your system's apps) opens the default terminal on a window that waits for you to choose a folder: one of your projects', or any other with Open a folder…. `lazycode --pick` does the same from a terminal. The development install script now creates the icon too.
- **Run** (Alt+R, the ▶ Run button on the menu bar, or `:play`): LazyCode reads a folder's files and suggests what runs its development environment: the package.json scripts (npm, pnpm, yarn, bun or Deno), Make, just and Task targets, Procfile.dev or Procfile, a Docker Compose file, Rails's `bin/dev`, Django, Flask and uvicorn, and Go, Rust and Python programs. A monorepo's apps, packages and services are looked at too. Nothing found in the files runs until you confirm it once ("This folder's command would run…", Run or Cancel), and then it's remembered in `directories.toml`. Each service runs in a terminal of its own, outside the panes: closing the page leaves it running, and quitting stops it. The page lists every service with its state, its URL once it prints a local address (`o` copies it and opens the browser), and its log. The first row is every service's output merged by time, `g` shows up to four screens as a grid, `c` clears a log, and `/` filters it. `s` starts, `x` stops, `r` restarts, `X` stops what runs in the project, and Enter on a running service types into it. The Terminal menu has Run This Folder, Restart What's Running and Stop What's Running.
- **`:play` commands**: `:play` opens Run and starts what's ticked, `:play COMMAND` sets and remembers a command and runs it, `:play NAME` starts one service, `:play stop` and `:play restart` act on what's running in the project (or on `NAME`), and `:play all` starts everything ticked in the project's folders.
- **Usage page** (Alt+U, `:usage`, Usage… in the ◆ menu, or ▤ Usage in Orchestrator's header): what the AI tools were used for, by provider, model, folder, day, hour and tool. Claude Code's and Codex's own records and OpenCode's sessions are read, and LazyCode's own count covers the others. The ranges are today, 7 days, 30 days and all time (1 to 4, or ←→), `m` ranks by turns, tokens or cost, `r` reads again, and `e` writes `usage-export.csv` next to the usage log. The numbers show at once from what was read last time. Only counts, models, folders and tool names are read.

### Changed

- **Catppuccin Mocha is the default theme**, and first in the list. A config that names a theme keeps it. On the welcome screen, Dark picks Catppuccin Mocha.
- AI tabs and the AI view moved from Code to Orchestrator. Alt+A switches modes instead of AI mode.
- A rule sets the menu bar and the status line apart from the panels, and border lines now join where they meet (┬ ├ ┼ ┴).
- The menu bar shows the mode as a coloured label, spaces its menus out on wide windows, and keeps the project, folder and branch together on the right. Heavy rules frame both bars.
- Orchestrator's sidebar counts the threads, shows when each started and when each past session was last used, colours its sections, and keeps the folder and today's date at its foot. A thread's title line shows its folder and when it started.
- Terminal and Help open plain menus like the others. The terminals running here are under Terminal › Running Here…, and the tips under Help › Tips….
- Picking a folder (Open Folder, Add Folder to Project) is a tree you open and close in place with → and ←, with its buttons in a row above it: Open or Add (S), Parent (U), Path… (P), Hidden (H) and Cancel (Esc).
- Past sessions in History read as turns: your messages sit on their own shade with ❯, answers start with ●, and tool calls stay together with their ✓ on the right.

### Fixed

- Find (Ctrl+F) in a large file no longer freezes while you type: on a 20 MB file each key took about a second and a half, and keys typed meanwhile were lost. Counting matches, Ctrl+F2 and Replace All now read the file once instead of once per match.
- Ctrl+P: Enter pressed before the file list has loaded, as in a big repository, now opens the file once it has. It used to close the window and do nothing.
- File › Close Saved Tabs crashed LazyCode when a terminal or AI tab was in the editor area. Those now stay open.
- Pressing `a` in the Git view before it had read the repository crashed LazyCode. It now says there's nothing to stage yet.
- Clicking a text field in a window (New project, Add command and the rest) now puts the cursor in it. It did nothing.
- Word wrap keeps a wrapped line's indent: the rows after the first start where its text does, rather than at the left edge.
- Installing TypeScript support works again: npm's latest TypeScript (7) no longer has the `tsserver` that `typescript-language-server` drives, so the install now asks for TypeScript 6.
- Rust shows as installed only once `rust-analyzer` really is: rustup puts a stand-in on the PATH that fails until its component is added.
- Every window (Settings, Appearance, Themes, Plugins, Shortcuts and the rest) is spaced the same way: options one under the other, and a blank row above each section and around a note. Before, options had a blank row between them in some windows and not in others, and lost it when the terminal was short. Notes wrap instead of being cut off.
- A message set by a click, such as "Deleted a.txt. Ctrl+Z brings it back.", stays on the status line. The button's release used to wipe it at once.
- The Run window stays put while a command starts printing. It used to grow a row per line of output and move up, so a click could land on the row below the one aimed at.
- Orchestrator's header buttons stay in sight when a thread's name or folder is long. They used to be pushed off, leaving no way to them but the ◆ menu.
- Orchestrator comes back to what was shown when you left it: a thread or a past session, with the focus it had. It used to go to the thread used last.
- OpenCode answered "Free usage limit reached" in threads. LazyCode had made up the session IDs, which the free tier refuses. OpenCode now makes its own session, and LazyCode learns its ID and resumes it. A thread saved before this starts afresh.
- Deleting or renaming a file that's open in a tab now works: the tab closes first (a renamed file reopens under its new name), and unsaved changes are asked about. Before, it only said to close the tabs, and clicking a file opens it, so it nearly always refused.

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

[Unreleased]: https://github.com/Juan17la/lazycode/compare/v0.2.0...HEAD
[0.2.0]: https://github.com/Juan17la/lazycode/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/Juan17la/lazycode/releases/tag/v0.1.0

# Getting started

LazyCode is a code editor that runs in your terminal. You type in files the normal way, with no modes to learn. It groups several folders into a project, and keeps AI tool sessions (such as Claude Code) in tabs beside your code.

Start it in a folder:

```bash
cd ~/code/my-app
lazycode
```

## The first run

A first-run screen asks for a theme and whether to auto-save, and offers to install language tools (`gopls`, `pyright`, `typescript-language-server`). It shows the exact command before anything runs, and you can skip all of it. It also tells you about the daily update check, which you can turn off.

In the file tree, Delete removes the selected file or folder straight away, and Ctrl+Z brings it back until you quit LazyCode.

## Moving around

The screen has a file tree on the left and tabs on the right. Everything has two routes: a key, and a command typed after `:`. Press `:` in the file tree, or Esc then `:` in a file.

| Do this | Key | Command |
|---|---|---|
| Move in the tree, open a file or folder | Arrow keys, Enter | |
| Go into the current tab, or back to the tree | Tab, and Ctrl+Space both ways | |
| Switch project, switch folder | Alt+P, Alt+D (Enter goes back to the last one, 1–9 pick) | `:project`, `:dir` |
| Open a file by name | Ctrl+P | |
| Save | Ctrl+S | `:save` or `:w` |
| Previous or next tab | Alt+, and Alt+. | |
| Close the tab | Ctrl+W | `:close` |
| Split the view | Alt+Shift+S | `:split` or `:split down` |
| Find in a file | Ctrl+F | `:find` |
| Search the folder | Alt+F | `:search` |
| Quit | | `:quit` or `:q` |

**On macOS, read every Alt shortcut as Ctrl+K, then the key.** Alt+D is Ctrl+K, then D. Option types special characters on a Mac, so Alt doesn't work by default there.

The mouse works: click files, tabs and cursor positions, and scroll. LazyCode takes the mouse, so hold Shift to select text the terminal's way.

## Several folders in one project

The menu bar at the top has everything, F1 finds any command and its key, and Alt+S opens the settings. Files open in tabs at the top, and terminals and AI tools in a dock at the bottom. Tabs have close buttons, and the mouse can drag the edges between areas.

LazyCode opens on the current folder. To go to another one, use File > Open Folder, or click the folder name in the top bar. To group folders, press Alt+Shift+P and Alt+Shift+F, or type `:project new Shop`, then `:dir add ~/code/shop-web`, and again for each folder. Switch with Alt+P (projects) and Alt+D (directories), or `:project` and `:dir`. It's saved in `projects.toml` ([Keys and config](keys-and-config.md)).

## Terminals and AI tools

`:term` opens your shell in a tab, and `:term claude` runs a command, here an AI tool. Inside a terminal tab every key goes to the tool, except Ctrl+Space, which takes you back out (and in again), Alt+Q, which closes the tab, and Alt+P and Alt+D, which switch project and folder.

Alt+A switches the whole window between Code and Orchestrator, also from the ◆ at the left of the menu bar. Code is the editor, with no AI in it. Orchestrator is for AI, and comes back to what you left there: a thread, a past session or the pipeline. Its sidebar has two tabs, **Threads** and **Pipelines**, which `[` and `]` switch between. Threads lists the threads of every project, grouped by project and folder. Press Alt+A again, even inside the tool, to go back to Code where you left it. In the sidebar, Enter goes to a thread or resumes it, N starts a new one, F2 renames it, and Alt+, and Alt+. go through them. Under the threads, **History** lists the past sessions of Claude Code, Codex and OpenCode, from every project, including ones you never started here. Enter reads one in the main area, and Enter again resumes it as a thread. F forks it into a new thread, P pins it to the top, F2 renames it, Delete archives it, / searches every thread and past session, and R reads History again. LazyCode never writes to the tools' own files. A thread runs in its tool's own screen, in the main area, as it does in a terminal. Its folder's terminal opens with Alt+T, in a drawer under the thread, and Alt+T again hides it; the shell keeps running. W in the sidebar, or **New Thread in a Worktree…** in the ◆ menu, starts a thread on a new branch in its own folder, next to the repository's in `<repo>.worktrees`, so several agents can work on one repository at once; the thread's title shows its branch. From the ◆ menu a thread commits everything changed in its folder (**Commit Thread…**), merges its branch back into the folder it was made from once that's committed (**Merge Thread Back**), or pushes its branch and opens a pull request with gh (**Open Pull Request**). LazyCode never removes a worktree: `git worktree remove` does. An idle session stops after 30 minutes to free memory, and resumes the same conversation when you select it. Alt+E goes back to Code, on the files. When the tool changes a file you have open, it updates on screen, and changed lines are marked. If you have unsaved edits in it, LazyCode never replaces them.

A pipeline's agents are the exception: LazyCode draws each one as a **chat**, with highlighted answers, each tool call on one line (click it, or Ctrl+O for all, to see its output), permission requests (Y allows once, A always, N denies) and the tool's questions (a number picks an answer). Type in the composer at the bottom: @ completes a file, / one of the tool's commands, Up goes back through what you sent, Alt+Enter adds a line, and a message sent while it works waits its turn. Esc twice interrupts. The line under the composer shows the model, the effort and the context in use. Because only a pipeline's agents are chats, the **Changes** and **Todo** sections, the usage bar, and **Undo Turn…** in the ◆ menu show only for them: Changes lists the files its edits changed, Enter on one shows its diff, and C on a line of the diff sends a comment to the agent with it. Only the edit tools' changes are seen, not what a command changes, and they're kept while the chat runs.

## Running your project

Alt+R, the ▶ Run button on the menu bar, or `:play` opens Run for the current directory. LazyCode finds what runs the project from its files (the scripts in package.json, a Makefile, a Procfile, a Docker Compose file and so on), suggests the development command first, and asks you to confirm each command once, before its first run. What's ticked starts together, and each command runs in a terminal of its own, with its log, its address once it prints a local one (`o` copies it and opens it), and a grid of the screens (`g`). `x` stops one, and `X` stops what runs in the project. Closing the page leaves them running; quitting stops them. `:play cargo build` sets a different command and remembers it.

## Git and language tools

Alt+G shows Git: S stages, U unstages, C commits, P pushes, L pulls, F fetches, B switches branch. In a Go, Python, JavaScript, TypeScript, Rust, C or C++, HTML, CSS, JSON, shell or YAML file, F12 goes to a definition, F2 renames, F3 formats, F8 goes to the next problem and Alt+I shows the docs, if the language's server is installed.

## Where next

[Keys and config](keys-and-config.md) lists every key and setting. Used VS Code? [Coming from VS Code](coming-from-vscode.md). Used Neovim? [Coming from Neovim](coming-from-neovim.md). Something wrong? [Troubleshooting](troubleshooting.md).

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

The menu bar at the top has everything, F1 lists the shortcuts, and Alt+S opens the settings. Files open in tabs at the top, and terminals and AI tools in a dock at the bottom. Tabs have close buttons, and the mouse can drag the edges between areas.

LazyCode opens on the current folder. To go to another one, use File > Open Folder, or click the folder name in the top bar. To group folders, press Alt+Shift+P and Alt+Shift+F, or type `:project new Shop`, then `:dir add ~/code/shop-web`, and again for each folder. Switch with Alt+P (projects) and Alt+D (directories), or `:project` and `:dir`. It's saved in `projects.toml` ([Keys and config](keys-and-config.md)).

## Terminals and AI tools

`:term` opens your shell in a tab, and `:term claude` runs a command, here an AI tool. Inside a terminal tab every key goes to the tool, except Ctrl+Space, which takes you back out (and in again), Alt+Q, which closes the tab, and Alt+P and Alt+D, which switch project and folder.

Alt+A switches the whole window between Code and Orchestrator, also from the ◆ at the left of the menu bar. Code is the editor, with no AI in it. Orchestrator is for AI: the thread you used last fills the window, and the sidebar lists the threads of every project, grouped by project and folder. Press Alt+A again, even inside the tool, to go back to Code where you left it. In the sidebar, Enter goes to a session or resumes it, N starts a new one, F2 renames it, and Alt+, and Alt+. go through them. Under the threads, **History** lists the past sessions of Claude Code, Codex and OpenCode, from every project, including ones you never started here. Enter reads one in the main area, and Enter again resumes it as a thread. F forks it into a new thread, P pins it to the top, F2 renames it, Delete archives it, / searches every thread and past session, and R reads History again. LazyCode never writes to the tools' own files. Claude Code threads open as a **chat** in Orchestrator, drawn by LazyCode instead of the tool's screen: answers with highlighted code, each tool call on one line (click it, or Ctrl+O for all, to see its output), and permission requests in the chat (Y allows once, A always, N denies), and its questions too (a number picks an answer). Type in the composer at the bottom: @ completes a file, / one of the tool's commands, Up goes back through what you sent, Alt+Enter adds a line, and a message sent while it works waits its turn. Esc twice interrupts, Ctrl+R sends the last message again, and Shift+Tab changes the permission mode. The line under the composer shows the model, the mode, how much context is used and the cost. The ◆ menu changes the model, effort and mode, and **Open in Terminal** shows the same chat in the tool's own screen. While a chat runs, the sidebar also shows **Changes**, the files its edits changed, and **Todo**, the agent's list. Enter on a changed file shows its diff in the main area, over all the chat's turns, and T goes through them one turn at a time. C on a line of the diff asks for a comment and sends it to the agent with the line, and Esc goes back to the chat. **Undo Turn…** in the ◆ menu puts the files back to before a turn, after asking, and tells the agent with your next message. Only the edit tools' changes are seen, not what a command changes, and they're kept while the chat runs. W in the sidebar, or **New Thread in a Worktree…** in the ◆ menu, starts a thread on a new branch in its own folder, next to the repository's in `<repo>.worktrees`, so several agents can work on one repository at once; the thread's title shows its branch. From the ◆ menu a thread commits everything changed in its folder (**Commit Thread…**), merges its branch back into the folder it was made from once that's committed (**Merge Thread Back**), or pushes its branch and opens a pull request with gh (**Open Pull Request**). LazyCode never removes a worktree: `git worktree remove` does. Alt+T in Orchestrator opens the thread's own terminal in a drawer above the composer, in the thread's folder, and Alt+T again hides it; the shell keeps running. An idle session stops after 30 minutes to free memory, and resumes the same chat when you select it. Alt+E goes back to Code, on the files. When the tool changes a file you have open, it updates on screen, and changed lines are marked. If you have unsaved edits in it, LazyCode never replaces them.

## Running your project

Alt+R (or `:play`) runs the project in the current directory. `:play cargo build` sets a different command and remembers it.

## Git and language tools

Alt+G shows Git: S stages, U unstages, C commits, P pushes, L pulls, F fetches, B switches branch. In a Go, Python, JavaScript or TypeScript file, F12 goes to a definition, F2 renames, and Alt+Shift+F formats, if the language's server is installed.

## Where next

[Keys and config](keys-and-config.md) lists every key and setting. Used VS Code? [Coming from VS Code](coming-from-vscode.md). Used Neovim? [Coming from Neovim](coming-from-neovim.md). Something wrong? [Troubleshooting](troubleshooting.md).

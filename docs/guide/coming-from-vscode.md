# Coming from VS Code

Typing works the way you expect: arrow keys, Shift to select, Ctrl+C, X and V, Ctrl+Z and Ctrl+Y, Ctrl+S, Ctrl+F, Ctrl+A. Click to place the cursor. Most differences are about where things live, because everything runs inside a terminal.

## Same keys

| You know | LazyCode | Note |
|---|---|---|
| Ctrl+P, open by name | Ctrl+P | |
| Ctrl+D, next occurrence | Ctrl+D | Select the word, then add a cursor on its next match |
| Ctrl+Shift+L, all occurrences | Ctrl+F2 | `:selectall`. On macOS, Ctrl+K then O |
| Ctrl+Shift+Z, redo | Ctrl+Shift+Z or Ctrl+Y | |
| Ctrl+W, close tab | Ctrl+W | |
| F12 or Ctrl+click, go to definition | F12 or Ctrl+click | Needs the language server, except on a path in a string, such as an import's, which opens its file |
| Suggestions (IntelliSense) and snippets | As you type, or Alt+/ | Snippets, words from open files and paths in strings work without a server. Tab moves through a snippet's placeholders, and picking an unimported name adds its import. Not by itself in comments or Markdown |
| Parameter hints | After `(` and `,` | Needs the language server. Esc hides them |
| Problems: squiggles, F8 to the next | The same, with the message on the status line | Needs the language server |
| Hover for docs | Alt+I, or Ctrl+K then I | Shows the problems there too |
| F2, rename | F2 | Needs the language server |
| Shift+Alt+F, format | F3 | Needs the language server |
| Ctrl+Left and Right, by word | Ctrl+Left and Right | |
| Ctrl+Home and End | Ctrl+Home and End | |
| Ctrl+C with nothing selected copies the line | The same, and so does Ctrl+X | |

## Different

| In VS Code | In LazyCode |
|---|---|
| Ctrl+Shift+P or F1, command palette | F1. Or press `:` in the tree, or Esc then `:` in a file, and type a command such as `:save` |
| Ctrl+Shift+F, search in files | Alt+F, or `:search` |
| Ctrl+H, replace | Ctrl+R, or `:replace` (Enter replaces, Alt+A replaces all). Replacing across files, from Alt+F, shows every change before making it |
| Ctrl+B, show or hide the side bar | Ctrl+B opens or closes a second panel. Alt+E shows the files |
| Ctrl+\\ or Ctrl+Alt+Right, split | Alt+Shift+S, or `:split`. Alt+W moves between splits, panels and the dock |
| Ctrl+Shift+`, new terminal | `:term` opens a shell in a tab. Ctrl+Space leaves a terminal tab, and goes back in |
| Ctrl+Shift+G, source control | Alt+G, or `:git` |
| Workspaces with several folders | Projects: Alt+Shift+P and Alt+Shift+F, or `:project new NAME`, `:dir add PATH`. Alt+P and Alt+D switch |
| Run button, tasks | Alt+R or the ▶ Run button opens the Run window: the folder's commands, each in its own folder, started together and watched; `:play` starts them at once |
| Extensions | None yet. Plugins are planned |
| Settings UI, settings.json | `:config` opens `config.toml`. `:config keys` opens `keys.toml` |

Esc goes back to one cursor. Esc then `:` opens the command bar.

## Not there yet

No comment toggle, go to line, move line up or down, or Alt+click for extra cursors. Use Ctrl+D or Ctrl+F2 for multiple cursors. Settings are few ([Keys and config](keys-and-config.md)).

## What you gain

AI tools such as Claude Code run in tabs that sleep when idle and resume the same chat, and files they change update live with the changed lines marked. It uses little memory: the budget is under 300 MB.

## Tips

- Your terminal gets keys before LazyCode does. If a shortcut doesn't arrive, see [Troubleshooting](troubleshooting.md), and rebind it in `keys.toml`.
- LazyCode takes the mouse. Hold Shift to select text the terminal's way, for copying out of the terminal.
- On macOS, every Alt shortcut is Ctrl+K, then the key.

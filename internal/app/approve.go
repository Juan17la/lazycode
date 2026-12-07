package app

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Routine approvals: with ask_before = "risky", a thread's tool calls that only read the project, edit
// files inside it, or build, test and check it run without asking. Everything else still asks: what
// deletes or overwrites outside the folder, rewrites git history or pushes, installs, reaches the
// network, runs a script, or can't be read with certainty (a $(…), a variable, an unknown command).
// When in doubt it asks: a wrong "routine" is the costly mistake, an extra question isn't.

// routine reports whether a tool call can run without asking, for a thread working in dir.
func routine(tool string, raw json.RawMessage, dir string) bool {
	var in struct {
		Command      string `json:"command"`
		FilePath     string `json:"file_path"`
		Path         string `json:"path"`
		NotebookPath string `json:"notebook_path"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return false
	}
	switch tool {
	case "Read", "Glob", "Grep", "LS", "NotebookRead":
		return inside(dir, in.FilePath) && inside(dir, in.Path) && inside(dir, in.NotebookPath)
	case "TodoWrite", "TaskCreate", "TaskUpdate", "TaskList", "TaskGet", "WebSearch":
		return true // They change nothing, or only the agent's own list.
	case "Edit", "Write", "MultiEdit", "NotebookEdit":
		path := either(in.FilePath != "", in.FilePath, in.NotebookPath)
		return path != "" && writable(dir, path)
	case "Bash":
		return routineCommand(in.Command, dir)
	}
	return false
}

// inside reports whether path is dir or under it. An empty path is the folder itself.
func inside(dir, path string) bool {
	if path == "" || path == "/dev/null" {
		return true
	}
	if strings.HasPrefix(path, "~") || strings.Contains(path, "$") {
		return false
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	rel, err := filepath.Rel(dir, filepath.Clean(path))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// writable is inside, but not git's own folder, which only git should change.
func writable(dir, path string) bool {
	if !inside(dir, path) || path == "/dev/null" {
		return false
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	rel, _ := filepath.Rel(dir, filepath.Clean(path)) //nolint:errcheck // inside checked it.
	first, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
	return first != ".git"
}

// routineCommand reports whether every command of a shell line is routine.
func routineCommand(line, dir string) bool {
	if strings.TrimSpace(line) == "" || strings.ContainsAny(line, "`") || strings.Contains(line, "$(") || strings.Contains(line, "<(") || strings.Contains(line, ">(") {
		return false
	}
	cmds, ok := shellWords(line)
	if !ok || len(cmds) == 0 {
		return false
	}
	for _, words := range cmds {
		if !routineSimple(words, dir) {
			return false
		}
	}
	return true
}

// shellWords splits a shell line into its simple commands, and those into words, with quotes taken
// off. Redirections are words of their own: >, >> and <, and >& with what follows. ok is false for a
// line it can't split, such as an open quote.
func shellWords(line string) (cmds [][]string, ok bool) {
	var cur []string
	var word strings.Builder
	inWord := false
	var quote rune
	flushWord := func() {
		if inWord {
			cur = append(cur, word.String())
			word.Reset()
			inWord = false
		}
	}
	flushCmd := func() {
		flushWord()
		if len(cur) > 0 {
			cmds = append(cmds, cur)
			cur = nil
		}
	}
	rs := []rune(line)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case quote != 0:
			switch {
			case r == quote:
				quote = 0
			case r == '\\' && quote == '"' && i+1 < len(rs):
				i++
				word.WriteRune(rs[i])
			default:
				word.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, inWord = r, true
		case r == '\\':
			if i+1 < len(rs) {
				i++
				word.WriteRune(rs[i])
				inWord = true
			}
		case r == ' ' || r == '\t':
			flushWord()
		case r == ';' || r == '|' || r == '&' || r == '\n' || r == '(' || r == ')':
			flushCmd()
		case r == '>' || r == '<':
			if word.String() == "2" || word.String() == "1" { // A file descriptor, not an argument.
				word.Reset()
				inWord = false
			}
			flushWord()
			op := string(r)
			if r == '>' && i+1 < len(rs) && rs[i+1] == '>' {
				op, i = ">>", i+1
			}
			if r == '>' && i+1 < len(rs) && rs[i+1] == '&' { // >&2, 2>&1: to another descriptor.
				i++
				for i+1 < len(rs) && rs[i+1] >= '0' && rs[i+1] <= '9' {
					i++
				}
				continue
			}
			cur = append(cur, op)
		default:
			word.WriteRune(r)
			inWord = true
		}
	}
	if quote != 0 {
		return nil, false
	}
	flushCmd()
	return cmds, true
}

var (
	// readers only read, or print, or make folders and empty files.
	readers = []string{"ls", "cat", "head", "tail", "wc", "grep", "egrep", "fgrep", "rg", "echo", "printf", "pwd", "which",
		"type", "file", "stat", "du", "df", "tree", "sort", "uniq", "diff", "cmp", "cut", "tr", "jq", "true", "false", "test", "[",
		"date", "basename", "dirname", "realpath", "readlink", "cd", "mkdir", "touch", "nl", "column", "comm", "od", "xxd",
		"md5sum", "sha1sum", "sha256sum", "whoami", "uname", "gofmt"}
	// checkers build, test and check a project, by its own tool's name.
	checkers = []string{"pytest", "mypy", "ruff", "black", "flake8", "pylint", "tsc", "eslint", "prettier", "vitest", "jest", "golangci-lint", "staticcheck"}
	// subcommands are each tool's routine ones.
	subcommands = map[string][]string{
		"go":    {"build", "test", "vet", "fmt", "list", "env", "version", "doc", "mod"},
		"cargo": {"build", "check", "test", "clippy", "fmt", "doc", "tree", "metadata", "bench"},
		"npm":   {"test", "t", "run", "run-script", "ls", "list", "outdated", "view", "why"},
		"pnpm":  {"test", "t", "run", "ls", "list", "outdated", "why"},
		"yarn":  {"test", "run", "list", "outdated", "why"},
		"bun":   {"test", "run"},
		"make":  {"", "test", "check", "lint", "build", "fmt", "vet", "all"},
		"git": {"status", "diff", "log", "show", "branch", "rev-parse", "ls-files", "blame", "grep", "add", "commit", "fetch",
			"describe", "shortlog", "remote", "tag", "config", "stash", "worktree"},
	}
	sedPrint = regexp.MustCompile(`^([0-9]+|\$)?(,([0-9]+|\$))?p$`)
)

// routineSimple reports whether one simple command is routine: a known reader or checker, whose
// paths and redirections stay inside dir.
func routineSimple(words []string, dir string) bool {
	for len(words) > 0 && strings.Contains(words[0], "=") && !strings.HasPrefix(words[0], "=") { // NAME=value before it.
		words = words[1:]
	}
	var args []string
	for i := 0; i < len(words); i++ {
		switch w := words[i]; {
		case w == ">" || w == ">>":
			if i+1 >= len(words) || !writable(dir, words[i+1]) && words[i+1] != "/dev/null" {
				return false
			}
			i++
		case w == "<":
			if i+1 >= len(words) || !inside(dir, words[i+1]) {
				return false
			}
			i++
		case strings.Contains(w, "$"), strings.HasPrefix(w, "~"):
			return false
		case strings.HasPrefix(pathPart(w), "/") || strings.Contains(w, ".."):
			if !inside(dir, pathPart(w)) {
				return false
			}
			args = append(args, w)
		default:
			args = append(args, w)
		}
	}
	if len(args) == 0 {
		return true
	}
	name, rest := args[0], args[1:]
	switch {
	case slices.Contains(readers, name) || slices.Contains(checkers, name):
		return !slices.Contains(rest, "-w") || name == "gofmt" // gofmt -w rewrites files inside, which is an edit.
	case name == "find":
		return !slices.ContainsFunc(rest, func(a string) bool {
			return slices.Contains([]string{"-delete", "-exec", "-execdir", "-ok", "-okdir", "-fprint", "-fprintf", "-fls"}, a)
		})
	case name == "sed": // Printing lines only: sed -n '1,20p' file.
		return slices.Contains(rest, "-n") && slices.ContainsFunc(rest, sedPrint.MatchString) &&
			!slices.ContainsFunc(rest, func(a string) bool { return strings.HasPrefix(a, "-") && a != "-n" })
	case name == "python" || name == "python3":
		return len(rest) >= 2 && rest[0] == "-m" && slices.Contains([]string{"pytest", "unittest", "mypy", "ruff", "black", "flake8", "pylint"}, rest[1]) ||
			len(rest) == 1 && (rest[0] == "--version" || rest[0] == "-V")
	case name == "node":
		return len(rest) == 1 && rest[0] == "--version"
	case name == "env":
		return len(rest) == 0
	}
	subs, known := subcommands[name]
	if !known {
		return false
	}
	sub := ""
	for i := 0; i < len(rest); i++ {
		if rest[i] == "-C" && name == "git" { // git -C path: checked above as a path if it leaves.
			i++
			continue
		}
		if !strings.HasPrefix(rest[i], "-") {
			sub = rest[i]
			rest = rest[i+1:]
			break
		}
	}
	if !slices.Contains(subs, sub) {
		return false
	}
	if name == "git" {
		return routineGit(sub, rest)
	}
	return true
}

// pathPart is the path in a word: all of it, or what follows = in --flag=path.
func pathPart(w string) string {
	if strings.HasPrefix(w, "-") {
		if _, after, ok := strings.Cut(w, "="); ok {
			return after
		}
	}
	return w
}

// routineGit is a git subcommand's arguments that only read, or add and commit locally.
func routineGit(sub string, rest []string) bool {
	has := func(flags ...string) bool {
		return slices.ContainsFunc(rest, func(a string) bool { return slices.Contains(flags, a) })
	}
	switch sub {
	case "branch":
		return !has("-d", "-D", "--delete", "-m", "-M", "--move", "-c", "-C", "-f", "--force")
	case "remote":
		return len(rest) == 0 || has("-v", "--verbose") && len(rest) == 1
	case "tag":
		return len(rest) == 0 || has("-l", "--list")
	case "config":
		return has("--get", "--list", "-l", "--get-all")
	case "stash", "worktree":
		return len(rest) > 0 && (rest[0] == "list" || rest[0] == "show")
	case "commit":
		return !has("--amend")
	case "add":
		return !has("-f", "--force")
	}
	return true
}

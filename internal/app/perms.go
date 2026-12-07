package app

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// A pipeline's Permission: what its agents may do without asking. Every tool call is put in a kind
// (reading, editing in the folder, deleting, a database…), and each kind is allowed, asked about or
// denied. The four choices are presets of that table, and Personalize sets it kind by kind. Claude
// Code asks LazyCode before each call, so it's answered from the table; the tools that can't ask
// (Codex, OpenCode, Gemini and the rest) are started with the arguments nearest to it, and refuse
// what's critical rather than doing it unasked.

// The permission choices.
const (
	permAsk      = "ask"      // Asks before commands and edits, as Claude Code does by itself.
	permCritical = "critical" // Asks only before what's hard to undo: deleting, databases, pushing, the system.
	permAll      = "all"      // Allows everything.
	permCustom   = "custom"   // Kind by kind.
)

var permChoices = []string{permAsk, permCritical, permAll, permCustom}

// permLabel is how a choice reads in Settings.
func permLabel(perm string) string {
	switch perm {
	case permCritical:
		return "Only critical"
	case permAll:
		return "Allow everything"
	case permCustom:
		return "Personalized"
	}
	return "Ask for commands"
}

// The answers a kind can have.
const (
	allow = "allow"
	ask   = "ask"
	deny  = "deny"
)

// The kinds of tool call, from least to most critical: a shell line is the most critical of its
// commands' kinds.
const (
	catRead     = "read"
	catEdit     = "edit"
	catBuild    = "build"
	catCommit   = "commit"
	catShell    = "shell"
	catNetwork  = "network"
	catInstall  = "install"
	catDelete   = "delete"
	catOutside  = "outside"
	catPush     = "push"
	catDatabase = "database"
	catSystem   = "system"
)

// permKinds are the kinds, in the order Personalize lists them, with what each covers.
var permKinds = []struct{ key, label string }{
	{catRead, "Read files in the project"},
	{catEdit, "Edit files in the project"},
	{catBuild, "Build, test and lint"},
	{catCommit, "Git commits and branches"},
	{catShell, "Other shell commands"},
	{catNetwork, "Network and web"},
	{catInstall, "Install packages"},
	{catDelete, "Delete files"},
	{catOutside, "Outside the project, .git, secrets"},
	{catPush, "Git push and history rewrites"},
	{catDatabase, "Databases and migrations"},
	{catSystem, "System, sudo, unreadable commands"},
}

// critical are the kinds Only critical asks about.
var criticalKinds = []string{catDelete, catOutside, catPush, catDatabase, catSystem}

// severity orders the kinds, for a shell line of several commands.
func severity(kind string) int {
	return slices.IndexFunc(permKinds, func(k struct{ key, label string }) bool { return k.key == kind })
}

// permPreset is a choice's table.
func permPreset(perm string) map[string]string {
	out := map[string]string{}
	for _, k := range permKinds {
		switch perm {
		case permAll:
			out[k.key] = allow
		case permCritical:
			out[k.key] = either(slices.Contains(criticalKinds, k.key), ask, allow)
		default:
			out[k.key] = either(k.key == catRead, allow, ask)
		}
	}
	return out
}

// encodePerms and decodePerms keep a table as text, as a thread saves it: "read=allow,edit=ask".
func encodePerms(m map[string]string) string {
	var parts []string
	for _, k := range permKinds {
		if v := m[k.key]; v != "" {
			parts = append(parts, k.key+"="+v)
		}
	}
	return strings.Join(parts, ",")
}

func decodePerms(s string) map[string]string {
	out := map[string]string{}
	for _, part := range strings.Split(s, ",") {
		if k, v, ok := strings.Cut(part, "="); ok {
			out[k] = v
		}
	}
	return out
}

// permLevel is the choice nearest a table, for a tool that only has a few modes: everything allowed
// is all, asking only about critical kinds is critical, and anything stricter is ask.
func permLevel(m map[string]string) string {
	level := permAll
	for _, k := range permKinds {
		switch {
		case m[k.key] == allow:
		case slices.Contains(criticalKinds, k.key):
			level = either(level == permAll, permCritical, level)
		default:
			return permAsk
		}
	}
	return level
}

// noAsking is what a tool that can't ask does with a kind: a critical one it would ask about is
// refused, and any other runs.
func noAsking(m map[string]string, kind string) string {
	if v := m[kind]; v != ask {
		return either(v == "", allow, v)
	}
	return either(slices.Contains(criticalKinds, kind), deny, allow)
}

// Classifying a call.

// permKind is the kind of a tool call by a thread working in dir. "" is one that changes nothing,
// such as the agent's own todo list.
func permKind(tool string, raw json.RawMessage, dir string) string {
	var in struct {
		Command      string `json:"command"`
		FilePath     string `json:"file_path"`
		Path         string `json:"path"`
		NotebookPath string `json:"notebook_path"`
	}
	json.Unmarshal(raw, &in) //nolint:errcheck // Missing fields are the folder itself.
	switch tool {
	case "Read", "Glob", "Grep", "LS", "NotebookRead":
		return either(inside(dir, in.FilePath) && inside(dir, in.Path) && inside(dir, in.NotebookPath), catRead, catOutside)
	case "TodoWrite", "TaskCreate", "TaskUpdate", "TaskList", "TaskGet", "ExitPlanMode", "AskUserQuestion":
		return ""
	case "WebSearch", "WebFetch":
		return catNetwork
	case "Edit", "Write", "MultiEdit", "NotebookEdit":
		path := either(in.FilePath != "", in.FilePath, in.NotebookPath)
		return either(path != "" && writable(dir, path) && !secret(path), catEdit, catOutside)
	case "Bash":
		return commandKind(in.Command, dir)
	}
	return catShell
}

// secret reports whether a file holds what shouldn't be changed unasked: keys and .env files.
func secret(path string) bool {
	base := strings.ToLower(filepath.Base(path))
	return strings.HasPrefix(base, ".env") || slices.Contains([]string{"id_rsa", "id_ed25519", ".npmrc", ".pypirc", ".netrc", "credentials", "credentials.json"}, base) ||
		strings.HasSuffix(base, ".pem") || strings.HasSuffix(base, ".key")
}

var sqlWrites = regexp.MustCompile(`(?i)\b(drop\s+(table|database|schema|index)|truncate\s+table|delete\s+from|alter\s+table|update\s+\w+\s+set)\b`)

// commandKind is a shell line's kind: the most critical of its commands'. A line that can't be read
// with certainty is system, so it's asked about whenever anything critical is.
func commandKind(line, dir string) string {
	if strings.TrimSpace(line) == "" {
		return catShell
	}
	if strings.ContainsAny(line, "`") || strings.Contains(line, "$(") || strings.Contains(line, "<(") || strings.Contains(line, ">(") {
		return catSystem
	}
	cmds, ok := shellWords(line)
	if !ok || len(cmds) == 0 {
		return catSystem
	}
	kind := catRead
	if sqlWrites.MatchString(line) {
		kind = catDatabase
	}
	for i, words := range cmds {
		k := simpleKind(words, dir)
		if i > 0 && (k == catShell || k == catRead) && len(words) == 1 && slices.Contains([]string{"sh", "bash", "zsh", "dash", "python", "python3", "node"}, words[0]) {
			k = catSystem // Something piped into a shell: curl … | sh.
		}
		if severity(k) > severity(kind) {
			kind = k
		}
	}
	return kind
}

var (
	databases  = []string{"psql", "mysql", "mariadb", "sqlite3", "mongosh", "mongo", "redis-cli", "cqlsh", "clickhouse-client", "sqlcmd", "pg_dump", "pg_restore", "dropdb", "createdb", "mysqldump", "alembic", "flyway", "liquibase"}
	networkers = []string{"curl", "wget", "ssh", "scp", "sftp", "rsync", "nc", "ncat", "telnet", "ftp", "http", "https", "xh"}
	systemCmds = []string{"sudo", "doas", "su", "systemctl", "service", "launchctl", "reboot", "shutdown", "halt", "mount", "umount", "mkfs", "fdisk", "parted",
		"crontab", "iptables", "ufw", "kill", "killall", "pkill", "chroot", "eval", "exec", "source", ".", "apt", "apt-get", "dnf", "yum", "pacman", "zypper", "apk",
		"brew", "snap", "flatpak", "port", "choco", "winget", "dd", "shred"}
	deleters = []string{"rm", "rmdir", "unlink", "truncate"}
	// installers add packages: the tool, and its subcommands that do.
	installers = map[string][]string{
		"npm": {"install", "i", "ci", "add", "uninstall", "remove", "rm", "update", "exec"}, "pnpm": {"install", "i", "add", "remove", "update", "dlx"},
		"yarn": {"install", "add", "remove", "upgrade", "dlx"}, "bun": {"install", "i", "add", "remove", "x"}, "pip": {"install", "uninstall"},
		"pip3": {"install", "uninstall"}, "uv": {"add", "remove", "pip", "sync", "tool"}, "poetry": {"add", "remove", "install"}, "cargo": {"install", "add", "remove"},
		"go": {"install", "get"}, "gem": {"install", "uninstall"}, "composer": {"install", "require", "remove"}, "bundle": {"install", "add"},
		"npx": nil, "pipx": nil, "bunx": nil,
	}
	builders = []string{"make", "go", "cargo", "npm", "pnpm", "yarn", "bun", "gradle", "./gradlew", "mvn", "dotnet", "swift", "zig", "cmake", "ninja", "deno", "mix", "rustc", "gcc", "clang"}
	// pushes are git's subcommands that change what others see, or rewrite what's been done.
	pushes = []string{"push", "reset", "rebase", "filter-branch", "filter-repo", "reflog", "gc", "prune", "update-ref"}
)

// simpleKind is one simple command's kind.
func simpleKind(words []string, dir string) string {
	for len(words) > 0 && strings.Contains(words[0], "=") && !strings.HasPrefix(words[0], "=") {
		words = words[1:]
	}
	if len(words) == 0 {
		return catRead
	}
	kind := catShell
	if routineSimple(words, dir) {
		kind = catRead
		if slices.Contains(checkers, words[0]) || slices.Contains(builders, words[0]) {
			kind = catBuild
		}
		if words[0] == "git" {
			kind = gitKind(words[1:])
		}
		if words[0] == "mkdir" || words[0] == "touch" || words[0] == "gofmt" || slices.Contains(words, ">") || slices.Contains(words, ">>") {
			kind = maxKind(kind, catEdit)
		}
		return kind
	}
	var args []string
	outside := false
	for i := 0; i < len(words); i++ {
		switch w := words[i]; {
		case w == ">" || w == ">>":
			if i+1 < len(words) {
				if t := words[i+1]; t != "/dev/null" && (!writable(dir, t) || secret(t)) {
					outside = true
				}
				i++
			}
			kind = maxKind(kind, catEdit)
		case w == "<":
			if i+1 < len(words) && !inside(dir, words[i+1]) {
				outside = true
			}
			i++
		case strings.Contains(w, "$"), strings.HasPrefix(w, "~"):
			outside = true
			args = append(args, w)
		case strings.HasPrefix(pathPart(w), "/") || strings.Contains(w, ".."):
			if !inside(dir, pathPart(w)) {
				outside = true
			}
			args = append(args, w)
		default:
			args = append(args, w)
		}
	}
	if len(args) == 0 {
		return either(outside, catOutside, catEdit)
	}
	name, rest := filepath.Base(args[0]), args[1:]
	sub := ""
	for _, r := range rest {
		if !strings.HasPrefix(r, "-") {
			sub = r
			break
		}
	}
	switch {
	case slices.Contains(systemCmds, name):
		return catSystem
	case slices.Contains(databases, name):
		return catDatabase
	case name == "prisma" && (sub == "migrate" || sub == "db"), name == "drizzle-kit" && (sub == "push" || sub == "migrate"),
		(name == "rails" || name == "rake") && strings.HasPrefix(sub, "db:"), name == "sequelize" && strings.HasPrefix(sub, "db:"),
		name == "knex" && strings.HasPrefix(sub, "migrate"), name == "supabase" && sub == "db",
		(name == "python" || name == "python3") && len(rest) > 1 && strings.HasSuffix(rest[0], "manage.py") && slices.Contains([]string{"migrate", "flush", "dbshell", "sqlflush", "loaddata"}, rest[1]):
		return catDatabase
	case slices.Contains(deleters, name):
		return pick(outside || slices.ContainsFunc(rest, func(r string) bool { return r == "/" || r == "*" || r == "." }), catOutside, catDelete)
	case name == "find" && slices.ContainsFunc(rest, func(r string) bool { return r == "-delete" || r == "-exec" || r == "-execdir" }):
		return pick(outside, catOutside, catDelete)
	case name == "git":
		if outside {
			return catOutside
		}
		return gitKind(rest)
	case name == "chmod" || name == "chown" || name == "chgrp":
		return pick(outside || slices.Contains(rest, "-R"), catSystem, catEdit)
	case slices.Contains(networkers, name):
		return catNetwork
	}
	if subs, ok := installers[name]; ok && (subs == nil || slices.Contains(subs, sub)) {
		if subs == nil && sub != "" { // npx prisma migrate: the tool it runs counts too.
			at := slices.Index(rest, sub)
			return maxKind(catInstall, simpleKind(rest[at:], dir))
		}
		return catInstall
	}
	if outside {
		return catOutside
	}
	switch {
	case slices.Contains(builders, name), slices.Contains(checkers, name):
		return catBuild
	case name == "mv" || name == "cp" || name == "ln" || name == "sed" || name == "tee" || name == "patch":
		return catEdit
	}
	return kind
}

// gitKind is a git command's kind, from what follows "git".
func gitKind(rest []string) string {
	sub, i := "", 0
	for ; i < len(rest); i++ {
		if rest[i] == "-C" || rest[i] == "-c" {
			i++
			continue
		}
		if !strings.HasPrefix(rest[i], "-") {
			sub = rest[i]
			break
		}
	}
	args := rest[min(i+1, len(rest)):]
	has := func(flags ...string) bool {
		return slices.ContainsFunc(args, func(a string) bool { return slices.Contains(flags, a) })
	}
	switch {
	case slices.Contains(pushes, sub), sub == "commit" && has("--amend"), sub == "branch" && has("-D", "-d", "--delete", "-f", "--force"),
		sub == "tag" && has("-d", "--delete"), sub == "checkout" && has("-f", "--force", "--", "."), sub == "stash" && has("drop", "clear"):
		return catPush
	case sub == "clean", sub == "rm", sub == "restore":
		return catDelete
	case sub == "clone", sub == "fetch", sub == "pull", sub == "remote" && len(args) > 0 && args[0] != "-v":
		return catNetwork
	case routineGit(sub, args) && sub != "add" && sub != "commit" && sub != "stash" && sub != "worktree":
		return catRead
	}
	return catCommit
}

func maxKind(a, b string) string { return pick(severity(b) > severity(a), b, a) }

// What a thread does with a call.

// approvalFor is allow, ask or deny for a call a thread's tool asks about: from its table when it has
// one, as a pipeline's agents do, else from the settings (routine calls run, or none do).
func (a *app) approvalFor(e *sessionEntry, tool string, raw json.RawMessage) (string, string) {
	policy := either(e.Approve != "", e.Approve, a.cfg.Sessions.AskBefore)
	switch policy {
	case permCustom:
		kind := permKind(tool, raw, e.Dir)
		if kind == "" {
			return allow, "routine"
		}
		v := decodePerms(e.Perms)[kind]
		return either(v == "", ask, v), kindLabel(kind)
	case "all":
		return ask, ""
	}
	if routine(tool, raw, e.Dir) {
		return allow, "routine"
	}
	return ask, ""
}

func kindLabel(kind string) string {
	for _, k := range permKinds {
		if k.key == kind {
			return strings.ToLower(k.label[:1]) + k.label[1:]
		}
	}
	return kind
}

// Tools that can't ask: the arguments nearest a thread's table.

// codexPerms is Codex's mode and arguments for a table: read only if editing isn't allowed, the
// folder's sandbox while anything critical isn't, else none; the network is let into the sandbox
// when it's allowed.
func codexPerms(m map[string]string) (mode string, extra []string) {
	switch {
	case noAsking(m, catEdit) == deny:
		return "default", nil
	case permLevel(m) == permAll:
		return "bypassPermissions", nil
	}
	if noAsking(m, catNetwork) == allow {
		extra = []string{"-c", "sandbox_workspace_write.network_access=true"}
	}
	return "acceptEdits", extra
}

// openCodePerms is OpenCode's permission settings for a table, as the JSON its
// OPENCODE_CONFIG_CONTENT takes: edits, web fetches, and shell commands by pattern, the most
// critical last so they win.
func openCodePerms(m map[string]string) string {
	bash := map[string]string{"*": noAsking(m, catShell)}
	for kind, patterns := range map[string][]string{
		catBuild:    {"go *", "cargo *", "npm test*", "npm run *", "make*", "pytest*"},
		catCommit:   {"git add*", "git commit*", "git checkout*", "git switch*", "git merge*", "git stash*"},
		catNetwork:  {"curl *", "wget *", "ssh *", "git pull*", "git fetch*", "git clone*"},
		catInstall:  {"npm install*", "npm i *", "pnpm add*", "yarn add*", "pip install*", "cargo install*", "go install*", "npx *"},
		catDelete:   {"rm *", "rmdir *", "git clean*", "git rm *"},
		catPush:     {"git push*", "git reset*", "git rebase*", "git branch -D*"},
		catDatabase: {"psql*", "mysql*", "sqlite3*", "mongosh*", "redis-cli*", "prisma migrate*", "prisma db*"},
		catSystem:   {"sudo *", "su *", "chmod -R*", "chown *", "systemctl *", "kill *", "dd *"},
	} {
		for _, p := range patterns {
			bash[p] = noAsking(m, kind)
		}
	}
	data, _ := json.Marshal(map[string]any{"permission": map[string]any{ //nolint:errcheck // Maps of strings marshal.
		"edit":     noAsking(m, catEdit),
		"webfetch": noAsking(m, catNetwork),
		"bash":     bash,
	}})
	return string(data)
}

// genericPerms is a tool's own arguments for a table's level, from its harness.
func genericPerms(args map[string][]string, m map[string]string) []string {
	level := permLevel(m)
	if noAsking(m, catEdit) == deny {
		level = permAsk
	}
	if got, ok := args[level]; ok {
		return got
	}
	if level == permCritical { // Nearest the stricter one, for a tool that has no middle.
		return args[permAsk]
	}
	return nil
}

// cantAsk says, for the Permission row, how a tool that can't ask applies the choice.
func cantAsk(tool string) string {
	switch tool {
	case "Claude Code":
		return ""
	case "Codex":
		return "Codex can't ask: it runs sandboxed in the folder, and critical calls are refused."
	}
	return fmt.Sprintf("%s can't ask while it runs: what would be asked about that's critical is refused, the rest runs.", tool)
}

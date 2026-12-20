package run

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"unicode"
)

const (
	maxFolders  = 64      // Looked in, under the folder, however big the monorepo is.
	maxTasks    = 20      // Listed from one file, besides what's suggested.
	maxFileSize = 1 << 20 // A build file bigger than this isn't one.
)

// safeName is what a script, target or folder must look like to go into a command: names come from
// the project's files, and one such as "dev; rm -rf ~" would otherwise run what it says.
var safeName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_:.@/+-]*$`)

// groupFolders hold a monorepo's parts, one level down.
var groupFolders = []string{"apps", "packages", "services", "projects", "libs"}

// skipFolders have nothing to run, or not the project's.
var skipFolders = []string{"node_modules", "vendor", "dist", "build", "out", "target", "bin", "obj", "coverage", "venv", "env",
	"__pycache__", "testdata", "tmp", "public", "static", "assets", "third_party", "site-packages", "cmd", "internal"}

// quietFolders may have something to run, but not to work on the project.
var quietFolders = []string{"examples", "example", "samples", "demo", "docs", "test", "tests", "e2e", "fixtures", "scripts", "tools"}

// lookPath is replaced by tests.
var lookPath = exec.LookPath

// folder is a folder being looked in.
type folder struct {
	path    string // On disk.
	rel     string // Under the root, with forward slashes. Empty is the root.
	names   map[string]bool
	manager string // Node's package manager, from the root's lock file unless it has its own.

	found []Service
	compose
	runner string // What its own dev command runs, as text, to tell what it already covers.
	works  bool   // Its dev command runs the workspaces' too.
}

// compose is what's in a folder's compose file.
type compose struct {
	tool          string // "docker compose", or empty without a compose file.
	infra, builds []string
}

// Detect lists what could run in a folder and the folders right under it, or under apps, packages
// and such. Those that make up its development environment are on, and each thing is on once.
func Detect(root string) []Service {
	top := look(root, "", "npm")
	if top == nil {
		return nil
	}
	folders := []*folder{top}
	add := func(rel, manager string) {
		if len(folders) < maxFolders {
			if f := look(root, rel, manager); f != nil {
				folders = append(folders, f)
			}
		}
	}
	for _, name := range subfolders(root) {
		if slices.Contains(groupFolders, name) {
			for _, inner := range subfolders(filepath.Join(root, name)) {
				add(name+"/"+inner, top.manager)
			}
		}
		add(name, top.manager)
	}
	for _, f := range folders {
		f.detect()
	}
	settle(folders)
	var out []Service
	for _, on := range []bool{true, false} { // What's suggested first.
		for _, f := range folders {
			for _, s := range f.found {
				if s.On == on {
					s.Name = Unique(out, s.Name)
					out = append(out, s)
				}
			}
		}
	}
	return out
}

// settle turns off what another folder's command runs already, and names what's left.
func settle(folders []*folder) {
	top := folders[0]
	app := false // Something besides a compose file is on.
	python := slices.ContainsFunc(top.found, func(s Service) bool { return s.On && s.Kind == "python" })
	for _, f := range folders {
		if f != top && python && !f.names["pyproject.toml"] && !f.names["requirements.txt"] && !f.names["manage.py"] { // Its package.
			f.found = slices.DeleteFunc(f.found, func(s Service) bool { return s.Kind == "python" })
		}
		base := path.Base(f.rel)
		group, _, nested := strings.Cut(f.rel, "/")
		if f != top && (top.works || mentions(top.runner, base) || slices.Contains(quietFolders, base) || nested && slices.Contains(quietFolders, group)) {
			for i := range f.found {
				f.found[i].On = false
			}
		}
		app = app || slices.ContainsFunc(f.found, func(s Service) bool { return s.On })
	}
	for _, f := range folders {
		f.addCompose(app, top)
	}
	names := map[string]int{}
	for _, f := range folders {
		names[path.Base(f.rel)]++
	}
	for _, f := range folders {
		if f.rel == "" {
			continue
		}
		base := path.Base(f.rel)
		if names[base] > 1 {
			base = f.rel
		}
		on := 0
		for _, s := range f.found {
			if s.On {
				on++
			}
		}
		for i, s := range f.found {
			f.found[i].Name = base + ":" + s.Name
			if s.On && on == 1 { // The folder's one server goes by the folder's name.
				f.found[i].Name = base
			}
		}
	}
}

// mentions reports whether a command's text has a folder's name in it as a word.
func mentions(text, name string) bool {
	return text != "" && regexp.MustCompile(`(^|[^A-Za-z0-9_-])`+regexp.QuoteMeta(name)+`($|[^A-Za-z0-9_-])`).MatchString(text)
}

func subfolders(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() && !strings.HasPrefix(name, ".") && !slices.Contains(skipFolders, name) && safeName.MatchString(name) {
			out = append(out, name)
		}
	}
	return out
}

func look(root, rel, manager string) *folder {
	f := &folder{path: filepath.Join(root, filepath.FromSlash(rel)), rel: rel, names: map[string]bool{}, manager: manager}
	entries, err := os.ReadDir(f.path)
	if err != nil {
		return nil
	}
	for _, entry := range entries {
		f.names[entry.Name()] = true
	}
	for _, lock := range [][2]string{{"package-lock.json", "npm"}, {"pnpm-lock.yaml", "pnpm"}, {"yarn.lock", "yarn"}, {"bun.lock", "bun"}, {"bun.lockb", "bun"}} {
		if f.names[lock[0]] {
			f.manager = lock[1]
		}
	}
	return f
}

// read returns a regular file's text, if it's there and of a sensible size.
func (f *folder) read(name string) (string, bool) {
	file := filepath.Join(f.path, filepath.FromSlash(name))
	info, err := os.Stat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxFileSize {
		return "", false
	}
	data, err := os.ReadFile(file)
	return string(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))), err == nil
}

func (f *folder) exists(name string) bool {
	_, err := os.Stat(filepath.Join(f.path, filepath.FromSlash(name)))
	return err == nil
}

// add lists a command. One that can't be read whole, for characters that don't show, isn't listed.
func (f *folder) add(name, command, kind string) {
	command = strings.TrimSpace(strings.ReplaceAll(command, "\t", " "))
	if command == "" || strings.ContainsFunc(command, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return
	}
	if slices.ContainsFunc(f.found, func(s Service) bool { return s.Name == name }) {
		name = kind + ":" + name
	}
	f.found = append(f.found, Service{Name: name, Command: command, Dir: f.rel, Kind: kind})
}

// suggest turns on the one with this kind and name, and remembers what it runs.
func (f *folder) suggest(kind, name, text string) bool {
	for i, s := range f.found {
		if s.Kind == kind && (s.Name == name || s.Name == kind+":"+name) {
			f.found[i].On = true
			f.runner += text + "\n"
			return true
		}
	}
	return false
}

// task is a name in a file of tasks, with what it runs.
type task struct{ name, text string }

// first is the first of names that's in tasks.
func first(tasks []task, names ...string) (task, bool) {
	for _, name := range names {
		if i := slices.IndexFunc(tasks, func(t task) bool { return t.name == name }); i >= 0 {
			return tasks[i], true
		}
	}
	return task{}, false
}

// listTasks adds the tasks of a file, those worth suggesting first so that a long file can't push them out.
func (f *folder) listTasks(tasks []task, prefix, kind string) {
	rank := func(t task) int {
		return pick(slices.Contains([]string{"dev", "develop", "start", "serve", "run", "up"}, t.name), 0, 1)
	}
	tasks = slices.Clone(tasks)
	slices.SortStableFunc(tasks, func(x, y task) int { return rank(x) - rank(y) })
	for i, t := range tasks {
		if i < maxTasks {
			f.add(t.name, prefix+t.name, kind)
		}
	}
}

// detect lists a folder's commands, and turns on what's worth it: the author's own dev command over
// the language's usual one, and what starts everything over its parts.
func (f *folder) detect() {
	node, hasDev := f.node()
	deno := f.deno()
	framework := f.framework()
	runner, tasks := f.taskRunner()
	entries, procDev := f.procfile()
	generic := f.generic()
	f.readCompose()

	if f.names["bin"] && runtime.GOOS != "windows" && f.exists("bin/dev") {
		text, _ := f.read("bin/dev")
		for _, e := range entries {
			text += "\n" + e.text
		}
		f.add("bin/dev", binCommand(filepath.Join(f.path, "bin", "dev")), "rails")
		f.suggest("rails", "bin/dev", text)
		return
	}
	if procDev {
		for _, e := range entries {
			f.suggest("procfile", e.name, e.text)
		}
		return
	}
	some := false
	if hasDev {
		if t, ok := first(node, "dev"); ok {
			some = f.suggest(f.manager, "dev", t.text)
			f.works = f.workspaces(t.text)
		}
	}
	if t, ok := first(deno, "dev"); ok && !some {
		some = f.suggest("deno", "dev", t.text)
	}
	devTask, hasTask := first(tasks, "dev", "develop")
	if framework != "" && (some || !hasTask) {
		some = f.suggest("python", framework, "") || f.suggest("rails", framework, "") || some
	}
	if some {
		return
	}
	if hasTask && f.suggest(runner, devTask.name, devTask.text) {
		f.works = strings.Contains(devTask.text, "-w ") || f.workspaces(devTask.text)
		return
	}
	if t, ok := first(node, "start", "serve"); ok {
		f.suggest(f.manager, t.name, t.text)
		f.works = f.workspaces(t.text)
		return
	}
	if t, ok := first(deno, "start", "serve"); ok {
		f.suggest("deno", t.name, t.text)
		return
	}
	names := []string{"run", "start", "serve", "up"}
	if f.tool != "" { // Its "up" is compose's own.
		names = names[:3]
	}
	if t, ok := first(tasks, names...); ok {
		f.suggest(runner, t.name, t.text)
		return
	}
	for _, e := range entries {
		if e.name != "release" {
			some = f.suggest("procfile", e.name, e.text) || some
		}
	}
	if !some && generic != "" {
		for _, kind := range []string{"node", "go", "cargo", "python"} {
			if f.suggest(kind, generic, "") {
				break
			}
		}
	}
}

// workspaces reports whether a dev command in the root runs its packages' dev commands too.
func (f *folder) workspaces(text string) bool {
	if f.rel != "" {
		return false
	}
	for _, marker := range []string{"turbo", "concurrently", "npm-run-all", "run-p ", "nx ", "lerna", "--workspaces", "--filter", "--parallel", "-r "} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

// node reads package.json's scripts, or finds a file to run without any. hasDev is for a dev script.
func (f *folder) node() (tasks []task, hasDev bool) {
	text, ok := f.read("package.json")
	var pkg struct {
		Scripts        map[string]string `json:"scripts"`
		PackageManager string            `json:"packageManager"`
	}
	if ok && json.Unmarshal([]byte(text), &pkg) != nil {
		return nil, false // Asking beats guessing from a broken file.
	}
	if name, _, _ := strings.Cut(pkg.PackageManager, "@"); slices.Contains([]string{"npm", "pnpm", "yarn", "bun"}, name) {
		f.manager = name
	}
	for name, script := range pkg.Scripts {
		if !safeName.MatchString(name) || script == "" || name == "prepare" || strings.HasPrefix(name, "prepublish") {
			continue
		}
		of := strings.TrimPrefix(strings.TrimPrefix(name, "pre"), "post")
		if of != name && pkg.Scripts[of] != "" { // Runs by itself, before or after the one it names.
			continue
		}
		tasks = append(tasks, task{name, script})
	}
	slices.SortFunc(tasks, func(x, y task) int { return strings.Compare(x.name, y.name) })
	f.listTasks(tasks, f.manager+" run ", f.manager)
	_, hasDev = first(tasks, "dev")
	return tasks, hasDev
}

func (f *folder) deno() (tasks []task) {
	for _, name := range []string{"deno.json", "deno.jsonc"} {
		text, ok := f.read(name)
		var cfg struct {
			Tasks map[string]any `json:"tasks"`
		}
		if !ok || json.Unmarshal([]byte(text), &cfg) != nil {
			continue
		}
		for name, what := range cfg.Tasks {
			if safeName.MatchString(name) {
				script, _ := what.(string)
				tasks = append(tasks, task{name, script})
			}
		}
		break
	}
	slices.SortFunc(tasks, func(x, y task) int { return strings.Compare(x.name, y.name) })
	f.listTasks(tasks, "deno task ", "deno")
	return tasks
}

// python is how the folder's Python runs: with its virtual environment, if it has one.
func (f *folder) python() string {
	windows := runtime.GOOS == "windows"
	for _, lock := range [][2]string{{"uv.lock", "uv run python"}, {"poetry.lock", "poetry run python"}, {"Pipfile.lock", "pipenv run python"}} {
		if f.names[lock[0]] {
			return lock[1]
		}
	}
	for _, venv := range []string{".venv", "venv"} {
		if windows && f.exists(venv+"/Scripts/python.exe") {
			return venv + `\Scripts\python`
		}
		if !windows && f.exists(venv+"/bin/python") {
			return venv + "/bin/python"
		}
	}
	return pick(windows, "python", "python3")
}

var (
	fastAPI = regexp.MustCompile(`(?m)^(\w+)(?:\s*:\s*\w+)?\s*=\s*FastAPI\(`)
	flask   = regexp.MustCompile(`(?m)^\w+(?:\s*:\s*\w+)?\s*=\s*Flask\(|^def create_app\(`)
)

// framework finds a web framework's dev server, and returns its name if there's one.
func (f *folder) framework() string {
	if f.names["manage.py"] {
		f.add("django", f.python()+" manage.py runserver", "python")
		return "django"
	}
	for _, file := range []string{"main.py", "app.py", "app/main.py", "src/main.py", "wsgi.py"} {
		text, ok := f.read(file)
		if !ok {
			continue
		}
		module := strings.ReplaceAll(strings.TrimSuffix(file, ".py"), "/", ".")
		if m := fastAPI.FindStringSubmatch(text); m != nil {
			f.add("uvicorn", f.python()+" -m uvicorn "+module+":"+m[1]+" --reload", "python")
			return "uvicorn"
		}
		if flask.MatchString(text) {
			f.add("flask", f.python()+" -m flask --app "+module+" run --debug", "python")
			return "flask"
		}
	}
	if f.names["bin"] && f.exists("bin/rails") {
		command := binCommand(filepath.Join(f.path, "bin", "rails"))
		f.add("rails", pick(runtime.GOOS == "windows", "ruby bin/rails", command)+" server", "rails")
		return "rails"
	}
	return ""
}

// binCommand runs a script in bin, whether or not it's marked as a program.
func binCommand(file string) string {
	command := "bin/" + filepath.Base(file)
	if info, err := os.Stat(file); err == nil && info.Mode()&0o111 == 0 {
		return "sh " + command
	}
	return command
}

var (
	makeTarget = regexp.MustCompile(`^([A-Za-z0-9_][A-Za-z0-9_ -]*?)\s*::?(?:[^=:]|$)`)
	justRecipe = regexp.MustCompile(`^@?([A-Za-z_][A-Za-z0-9_-]*)([^:=]*):(?:[^=]|$)`)
)

// taskRunner reads a Makefile, or else a justfile or a Taskfile.
func (f *folder) taskRunner() (kind string, tasks []task) {
	addTask := func(name, text string) {
		if safeName.MatchString(name) && !slices.ContainsFunc(tasks, func(t task) bool { return t.name == name }) {
			tasks = append(tasks, task{name, text})
		}
	}
	for _, file := range [][2]string{{"Makefile", "make"}, {"makefile", "make"}, {"GNUmakefile", "make"}, {"justfile", "just"}, {"Justfile", "just"}, {".justfile", "just"}} {
		text, ok := f.read(file[0])
		if !ok {
			continue
		}
		lines := strings.Split(text, "\n")
		for i, line := range lines {
			var names []string
			if m := makeTarget.FindStringSubmatch(line); file[1] == "make" && m != nil {
				names = strings.Fields(m[1])
			} else if m := justRecipe.FindStringSubmatch(line); file[1] == "just" && m != nil && strings.TrimSpace(m[2]) == "" && m[1] != "set" {
				names = []string{m[1]} // One that takes arguments can't run without them.
			}
			recipe := line
			for _, next := range lines[i+1:] {
				if next != "" && !strings.HasPrefix(next, "\t") && !strings.HasPrefix(next, " ") {
					break
				}
				recipe += "\n" + next
			}
			for _, name := range names {
				addTask(name, recipe)
			}
		}
		f.listTasks(tasks, file[1]+" ", file[1])
		return file[1], tasks
	}
	for _, name := range []string{"Taskfile.yml", "Taskfile.yaml", "taskfile.yml", "taskfile.yaml"} {
		if text, ok := f.read(name); ok {
			for _, b := range yamlBlocks(text, "tasks") {
				addTask(b.name, b.text)
			}
			f.listTasks(tasks, "task ", "task")
			return "task", tasks
		}
	}
	return "", nil
}

// yamlBlocks returns the entries right under a top-level key, with their text. It reads only what
// indentation says, which is all that names need.
func yamlBlocks(text, key string) (out []task) {
	in, indent := false, -1
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		depth := len(line) - len(strings.TrimLeft(line, " "))
		if depth == 0 {
			in = strings.HasPrefix(line, key+":")
			continue
		}
		if !in {
			continue
		}
		if indent < 0 {
			indent = depth
		}
		if name, _, ok := strings.Cut(trimmed, ":"); depth == indent && ok {
			out = append(out, task{strings.Trim(name, `"'`), trimmed})
		} else if len(out) > 0 {
			out[len(out)-1].text += "\n" + trimmed
		}
	}
	return out
}

// procfile reads Procfile.dev, or else Procfile. dev is for the first.
func (f *folder) procfile() (entries []task, dev bool) {
	text, dev := f.read("Procfile.dev")
	if !dev {
		text, _ = f.read("Procfile")
	}
	for _, line := range strings.Split(text, "\n") {
		name, command, ok := strings.Cut(strings.TrimSpace(line), ":")
		if ok && safeName.MatchString(name) && len(entries) < maxTasks {
			entries = append(entries, task{name, strings.TrimSpace(command)})
			f.add(name, command, "procfile")
		}
	}
	return entries, dev && len(entries) > 0
}

// generic finds what the language itself would run. It returns its name if there's just one answer.
func (f *folder) generic() string {
	if text, ok := f.read("package.json"); !ok || json.Valid([]byte(text)) {
		for _, file := range [][2]string{{"index.js", "node"}, {"index.ts", "npx tsx"}} {
			if f.names[file[0]] {
				f.add("index", file[1]+" "+file[0], "node")
				return "index"
			}
		}
	}
	if f.names["go.mod"] {
		return f.golang()
	}
	if f.names["Cargo.toml"] {
		if f.exists("src/main.rs") {
			f.add("cargo", "cargo run", "cargo")
			return "cargo"
		}
		return ""
	}
	for _, name := range []string{"main.py", "app.py"} {
		if f.names[name] {
			f.add(strings.TrimSuffix(name, ".py"), f.python()+" "+name, "python")
			return strings.TrimSuffix(name, ".py")
		}
	}
	return ""
}

// golang finds the main packages: this folder's, and those under cmd.
func (f *folder) golang() string {
	for name := range f.names {
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		if text, _ := f.read(name); name == "main.go" || strings.HasPrefix(text, "package main") || strings.Contains(text, "\npackage main") {
			f.add("go", "go run .", "go")
			break
		}
	}
	main := len(f.found) > 0 && f.found[len(f.found)-1].Kind == "go"
	entries, _ := os.ReadDir(filepath.Join(f.path, "cmd"))
	var commands []string
	for _, entry := range entries {
		if entry.IsDir() && safeName.MatchString(entry.Name()) && len(commands) < maxTasks {
			commands = append(commands, entry.Name())
			f.add(entry.Name(), "go run ./cmd/"+entry.Name(), "go")
		}
	}
	switch {
	case main:
		return "go"
	case len(commands) == 1:
		return commands[0]
	}
	return "" // Several commands, and any guess could be wrong.
}

// readCompose notes a compose file's services: those it builds, which are the app, and the rest.
func (f *folder) readCompose() {
	for _, name := range []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"} {
		text, ok := f.read(name)
		if !ok {
			continue
		}
		f.tool = "docker compose"
		_, err := lookPath("docker")
		if _, old := lookPath("docker-compose"); err != nil && old == nil {
			f.tool = "docker-compose"
		}
		for _, b := range yamlBlocks(text, "services") {
			switch {
			case !safeName.MatchString(b.name):
			case regexp.MustCompile(`(?m)^build:`).MatchString(b.text):
				f.builds = append(f.builds, b.name)
			default:
				f.infra = append(f.infra, b.name)
			}
		}
		return
	}
}

// addCompose suggests a compose file along with the app's own command, but only the services that
// aren't the app, which would otherwise run twice. Without a command of the app's, it runs whole.
func (f *folder) addCompose(app bool, top *folder) {
	if f.tool == "" {
		return
	}
	quiet := slices.Contains(quietFolders, path.Base(f.rel))
	covered := regexp.MustCompile(`docker[ -]compose`).MatchString(f.runner + top.runner)
	on := !covered && !quiet && (!app || len(f.builds) == 0)
	if app && !covered && !quiet && len(f.builds) > 0 && len(f.infra) > 0 {
		f.add("docker", f.tool+" up "+strings.Join(f.infra, " "), "compose")
		f.found[len(f.found)-1].On = true
		f.add("docker:all", f.tool+" up", "compose")
		return
	}
	f.add("docker", f.tool+" up", "compose")
	f.found[len(f.found)-1].On = on
}

func pick[T any](cond bool, yes, no T) T {
	if cond {
		return yes
	}
	return no
}

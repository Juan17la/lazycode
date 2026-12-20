package run

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func project(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// suggested is what's on, as "name: command", with the folder if it isn't the root.
func suggested(services []Service) string {
	var out []string
	for _, s := range services {
		if s.On {
			out = append(out, s.Name+": "+pick(s.Dir == "", "", s.Dir+"$ ")+s.Command)
		}
	}
	return strings.Join(out, " | ")
}

func TestDetect(t *testing.T) {
	old := lookPath
	defer func() { lookPath = old }()
	lookPath = func(name string) (string, error) { return name, nil }
	python := pick(runtime.GOOS == "windows", "python", "python3")
	compose := "services:\n  db:\n    image: postgres\n  redis:\n    image: redis\n"
	for name, tc := range map[string]struct {
		files map[string]string
		want  string
	}{
		"empty":        {nil, ""},
		"npm dev":      {map[string]string{"package.json": `{"scripts":{"dev":"vite","start":"node ."}}`}, "dev: npm run dev"},
		"npm start":    {map[string]string{"package.json": `{"scripts":{"start":"node ."}}`}, "start: npm run start"},
		"npm serve":    {map[string]string{"package.json": `{"scripts":{"serve":"node .","test":"jest"}}`}, "serve: npm run serve"},
		"pnpm":         {map[string]string{"package.json": `{"scripts":{"dev":"x"}}`, "pnpm-lock.yaml": ""}, "dev: pnpm run dev"},
		"yarn":         {map[string]string{"package.json": `{"scripts":{"dev":"x"}}`, "yarn.lock": ""}, "dev: yarn run dev"},
		"bun":          {map[string]string{"package.json": `{"scripts":{"dev":"x"}}`, "bun.lock": ""}, "dev: bun run dev"},
		"declared":     {map[string]string{"package.json": `{"scripts":{"dev":"x"},"packageManager":"pnpm@9.1.0"}`}, "dev: pnpm run dev"},
		"no scripts":   {map[string]string{"package.json": `{}`, "index.js": ""}, "index: node index.js"},
		"ts file":      {map[string]string{"index.ts": ""}, "index: npx tsx index.ts"},
		"js file":      {map[string]string{"index.js": ""}, "index: node index.js"},
		"nothing runs": {map[string]string{"package.json": `{}`}, ""},
		"broken json":  {map[string]string{"package.json": `{broken`, "index.js": ""}, ""},
		"odd names":    {map[string]string{"package.json": `{"scripts":{"dev; rm -rf ~":"x","$(x)":"y"}}`}, ""},
		"tests only":   {map[string]string{"package.json": `{"scripts":{"test":"jest","build":"tsc"}}`}, ""},

		"go root":     {map[string]string{"go.mod": "", "main.go": ""}, "go: go run ."},
		"go one cmd":  {map[string]string{"go.mod": "", "cmd/tool/main.go": ""}, "tool: go run ./cmd/tool"},
		"go two cmds": {map[string]string{"go.mod": "", "cmd/a/main.go": "", "cmd/b/main.go": ""}, ""},
		"go library":  {map[string]string{"go.mod": "", "x.go": "package x\n"}, ""},
		"rust":        {map[string]string{"Cargo.toml": "", "src/main.rs": ""}, "cargo: cargo run"},
		"rust lib":    {map[string]string{"Cargo.toml": "", "src/lib.rs": ""}, ""},
		"deno":        {map[string]string{"deno.json": `{"tasks":{"dev":"deno run main.ts","fmt":"x"}}`}, "dev: deno task dev"},

		"python main": {map[string]string{"main.py": ""}, "main: " + python + " main.py"},
		"python app":  {map[string]string{"app.py": ""}, "app: " + python + " app.py"},
		"django":      {map[string]string{"manage.py": ""}, "django: " + python + " manage.py runserver"},
		"django uv":   {map[string]string{"manage.py": "", "uv.lock": ""}, "django: uv run python manage.py runserver"},
		"poetry":      {map[string]string{"main.py": "", "poetry.lock": ""}, "main: poetry run python main.py"},
		"fastapi":     {map[string]string{"app/main.py": "from fastapi import FastAPI\napi = FastAPI()\n"}, "uvicorn: " + python + " -m uvicorn app.main:api --reload"},
		"flask":       {map[string]string{"app.py": "app = Flask(__name__)\n"}, "flask: " + python + " -m flask --app app run --debug"},

		"make":         {map[string]string{"Makefile": "X := 1\n.PHONY: dev\nbuild:\n\tgo build\ndev: build\n\t./x\n"}, "dev: make dev"},
		"make run":     {map[string]string{"Makefile": "build test:\n\tx\nrun:\n\t./x\n"}, "run: make run"},
		"make and npm": {map[string]string{"Makefile": "dev:\n\tnpm run dev\n", "package.json": `{"scripts":{"dev":"vite"}}`}, "dev: npm run dev"},
		"make and go":  {map[string]string{"Makefile": "dev:\n\tgo run .\n", "go.mod": "", "main.go": ""}, "dev: make dev"},
		"make build":   {map[string]string{"Makefile": "build:\n\tgo build\n", "go.mod": "", "main.go": ""}, "go: go run ."},
		"just":         {map[string]string{"justfile": "set x := 1\nname := 'a'\ndeploy env:\n  x\ndev:\n  ./x\n"}, "dev: just dev"},
		"taskfile":     {map[string]string{"Taskfile.yml": "version: 3\ntasks:\n  dev:\n    cmds:\n      - x\n  build:\n    cmds: [y]\n"}, "dev: task dev"},

		"procfile":     {map[string]string{"Procfile": "web: ./serve --port 1\nworker: ./work\nrelease: ./migrate\n"}, "web: ./serve --port 1 | worker: ./work"},
		"procfile.dev": {map[string]string{"Procfile.dev": "web: npm run dev\ncss: tailwind -w\n", "package.json": `{"scripts":{"dev":"vite"}}`}, "web: npm run dev | css: tailwind -w"},
		"hidden chars": {map[string]string{"Procfile": "web: ls \x1b[8m; rm x\nok: ls\n"}, "ok: ls"},

		"compose":         {map[string]string{"compose.yaml": compose}, "docker: docker compose up"},
		"old compose":     {map[string]string{"docker-compose.yml": compose}, "docker: docker compose up"},
		"infra and app":   {map[string]string{"compose.yml": compose, "package.json": `{"scripts":{"dev":"vite"}}`}, "dev: npm run dev | docker: docker compose up"},
		"built and app":   {map[string]string{"compose.yml": compose + "  web:\n    build: .\n", "package.json": `{"scripts":{"dev":"vite"}}`}, "dev: npm run dev | docker: docker compose up db redis"},
		"all built":       {map[string]string{"compose.yml": "services:\n  web:\n    build: .\n", "package.json": `{"scripts":{"dev":"vite"}}`}, "dev: npm run dev"},
		"make composes":   {map[string]string{"compose.yml": compose, "Makefile": "dev:\n\tdocker compose up -d\n\tgo run .\n"}, "dev: make dev"},
		"make up":         {map[string]string{"compose.yml": compose, "Makefile": "up:\n\tdocker compose up\n"}, "docker: docker compose up"},
		"django and vite": {map[string]string{"manage.py": "", "package.json": `{"scripts":{"dev":"vite"}}`}, "dev: npm run dev | django: " + python + " manage.py runserver"},

		"web and api": {map[string]string{"web/package.json": `{"scripts":{"dev":"vite"}}`, "api/go.mod": "", "api/main.go": ""}, "api: api$ go run . | web: web$ npm run dev"},
		"monorepo":    {map[string]string{"pnpm-lock.yaml": "", "apps/site/package.json": `{"scripts":{"dev":"next"}}`, "packages/ui/package.json": `{"scripts":{"build":"tsc"}}`}, "site: apps/site$ pnpm run dev"},
		"turbo":       {map[string]string{"package.json": `{"scripts":{"dev":"turbo dev"}}`, "apps/site/package.json": `{"scripts":{"dev":"next"}}`}, "dev: npm run dev"},
		"root covers": {map[string]string{"package.json": `{"scripts":{"dev":"node . & npm --prefix client run dev"}}`, "client/package.json": `{"scripts":{"dev":"vite"}}`}, "dev: npm run dev"},
		"two dev":     {map[string]string{"package.json": `{"scripts":{"dev":"node ."}}`, "client/package.json": `{"scripts":{"dev":"vite"}}`}, "dev: npm run dev | client: client$ npm run dev"},
		"same name":   {map[string]string{"apps/web/package.json": `{"scripts":{"dev":"x"}}`, "web/package.json": `{"scripts":{"dev":"y"}}`}, "apps/web: apps/web$ npm run dev | web: web$ npm run dev"},
		"skipped":     {map[string]string{"node_modules/x/package.json": `{"scripts":{"dev":"x"}}`, ".git/package.json": `{"scripts":{"dev":"x"}}`, "vendor/package.json": `{"scripts":{"dev":"x"}}`}, ""},
		"examples":    {map[string]string{"go.mod": "", "main.go": "", "examples/package.json": `{"scripts":{"dev":"x"}}`}, "go: go run ."},
	} {
		t.Run(name, func(t *testing.T) {
			if got := suggested(Detect(project(t, tc.files))); got != tc.want {
				t.Fatalf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestDetectRails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("bin/dev is a shell script")
	}
	dir := project(t, map[string]string{"bin/dev": "#!/bin/sh\nforeman start\n", "bin/rails": "", "Procfile.dev": "web: bin/rails server\n"})
	if err := os.Chmod(filepath.Join(dir, "bin/dev"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := suggested(Detect(dir)); got != "bin/dev: bin/dev" {
		t.Fatalf("got %s", got)
	}
}

func TestDetectUsesTheVirtualEnvironment(t *testing.T) {
	name, want := ".venv/bin/python", ".venv/bin/python manage.py runserver"
	if runtime.GOOS == "windows" {
		name, want = ".venv/Scripts/python.exe", `.venv\Scripts\python manage.py runserver`
	}
	if got := suggested(Detect(project(t, map[string]string{"manage.py": "", name: ""}))); got != "django: "+want {
		t.Fatalf("got %s", got)
	}
}

func TestDetectOldDockerCompose(t *testing.T) {
	old := lookPath
	defer func() { lookPath = old }()
	lookPath = func(name string) (string, error) {
		if name == "docker-compose" {
			return name, nil
		}
		return "", os.ErrNotExist
	}
	if got := suggested(Detect(project(t, map[string]string{"compose.yaml": "services:\n  db:\n    image: x\n"}))); got != "docker: docker-compose up" {
		t.Fatalf("got %s", got)
	}
}

// What isn't suggested is still listed, to be run by hand.
func TestDetectListsTasks(t *testing.T) {
	got := Detect(project(t, map[string]string{
		"package.json":     `{"scripts":{"dev":"vite","test":"jest","pretest":"x","prepare":"husky"}}`,
		"Makefile":         "dev:\n\tx\nlint:\n\ty\n",
		"web/package.json": `{"scripts":{"dev":"vite","test":"jest"}}`,
	}))
	var names []string
	for _, s := range got {
		names = append(names, s.Name)
	}
	if want := "dev web test make:dev lint web:test"; strings.Join(names, " ") != want {
		t.Fatalf("got %v, want %s", names, want)
	}
}

func TestSavedServices(t *testing.T) {
	s := NewSaved(filepath.Join(t.TempDir(), "config", "directories.toml"))
	if got, err := s.Services("/a"); len(got) != 0 || err != nil {
		t.Fatalf("before saving: %v, %v", got, err)
	}
	all := map[string][]Service{
		"/a": {{Name: "web", Command: "npm run dev", Dir: "web", On: true}, {Name: "test", Command: "npm test"}},
		"/b": {{Name: "x", Command: `echo "quoted" && ls`, On: true}},
	}
	for dir, services := range all {
		if err := s.SetServices(dir, []Service{{Name: "old", Command: "old"}}); err != nil {
			t.Fatal(err)
		}
		if err := s.SetServices(dir, services); err != nil {
			t.Fatal(err)
		}
	}
	reread := NewSaved(s.path)
	for dir, want := range all {
		if got, err := reread.Services(dir); err != nil || !slices.Equal(got, want) {
			t.Fatalf("%s: %v, %v", dir, got, err)
		}
	}
}

// A file from before there were services has one command for each folder.
func TestSavedPlayBecomesAService(t *testing.T) {
	path := filepath.Join(t.TempDir(), "directories.toml")
	if err := os.WriteFile(path, []byte("[[directory]]\npath = \"/a\"\nplay = \"npm run dev\"\n\n[[directory]]\npath = \"/b\"\nplay = \"cargo run\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := NewSaved(path)
	want := []Service{{Name: "dev", Command: "npm run dev", On: true}}
	if got, err := s.Services("/a"); err != nil || !slices.Equal(got, want) {
		t.Fatalf("%v, %v", got, err)
	}
	if err := s.SetServices("/a", append(want, Service{Name: "db", Command: "docker compose up", On: true})); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Services("/a"); err != nil || len(got) != 2 {
		t.Fatalf("after saving: %v, %v", got, err)
	}
	if got, err := s.Services("/b"); err != nil || len(got) != 1 || got[0].Command != "cargo run" { // The others stay.
		t.Fatalf("the other folder: %v, %v", got, err)
	}
}

func TestBrokenFileIsntReplaced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "directories.toml")
	if err := os.WriteFile(path, []byte("[[broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := NewSaved(path)
	if _, err := s.Services("/a"); err == nil {
		t.Fatal("no error reading")
	}
	if err := s.SetServices("/a", []Service{{Name: "x", Command: "x"}}); err == nil {
		t.Fatal("no error writing")
	}
	if got, _ := os.ReadFile(path); string(got) != "[[broken" {
		t.Fatalf("replaced: %q", got)
	}
}

func TestNameFor(t *testing.T) {
	for command, want := range map[string]string{
		"npm run dev": "dev", "pnpm dev": "dev", "make serve": "serve", "go run ./cmd/tool": "tool", "cargo run": "cargo", "go run .": "go",
		"./scripts/start.sh --x": "start.sh", "echo hi; sleep 1": "echo", "": "command", "$X": "command",
	} {
		if got := NameFor(command); got != want {
			t.Errorf("%q: %q, want %q", command, got, want)
		}
	}
}

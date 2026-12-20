package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

func TestExpandSnippet(t *testing.T) {
	for _, tc := range []struct {
		in, out string
		stops   string // Each stop's number and spans, in Tab order.
	}{
		{"for ${1:i} := 0; $1 < ${2:n}; $1++ {\n\t$0\n}", "for i := 0; i < n; i++ {\n\t\n}", "1[[4 5] [12 13] [19 20]] 2[[16 17]] 0[[26 26]]"},
		{"console.log($0);", "console.log();", "0[[12 12]]"},
		{"plain", "plain", "0[[5 5]]"},
		{"fn(${1:a}, ${2:b${3:c}})", "fn(a, bc)", "1[[3 4]] 2[[6 8]] 3[[7 8]] 0[[9 9]]"},
		{"pick ${1|x,y|} \\$5", "pick x $5", "1[[5 6]] 0[[9 9]]"},
		{"$2 then $1", " then ", "1[[6 6]] 2[[0 0]] 0[[6 6]]"},
		{"${TM_FILENAME:file}.go", "file.go", "0[[7 7]]"},
		{"broken ${1:open", "broken open", "1[[7 11]] 0[[11 11]]"},
		{"if ${1:x}:\n\t${0:pass}", "if x:\n\tpass", "1[[3 4]] 0[[7 11]]"},
	} {
		out, stops := expandSnippet(tc.in)
		var got []string
		for _, s := range stops {
			got = append(got, fmt.Sprintf("%d%v", s.n, s.spans))
		}
		if out != tc.out || strings.Join(got, " ") != tc.stops {
			t.Errorf("expandSnippet(%q) = %q, %s; want %q, %s", tc.in, out, strings.Join(got, " "), tc.out, tc.stops)
		}
	}
}

func TestTypingSuggestsAndEnterExpandsTheSnippet(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // No language server: snippets only.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc f() {\n\t\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	u := launch(t, dir)
	u.open("main.go")
	u.key(tcell.KeyDown)
	u.key(tcell.KeyDown)
	u.key(tcell.KeyDown)
	u.key(tcell.KeyEnd)
	u.press("forr")
	u.wait("for range")
	u.key(tcell.KeyEnter)
	u.press("k")
	u.key(tcell.KeyTab) // The next placeholder, v.
	u.press("x")
	u.key(tcell.KeyTab)
	u.key(tcell.KeyBacktab) // Back to x.
	u.press("val")
	u.key(tcell.KeyTab)
	u.key(tcell.KeyTab) // The end, inside the loop: Tab is a plain Tab again after.
	u.press("y")
	u.mod(tcell.KeyCtrlS, tcell.ModCtrl)
	u.waitFile("main.go", "package main\n\nfunc f() {\n\tfor k, val := range items {\n\t\ty\n\t}\n}\n")
}

func TestFuzzyScore(t *testing.T) {
	for _, tc := range []struct {
		pattern, word string
		ok            bool
	}{
		{"", "x", true},
		{"ust", "useState", true},
		{"gEBI", "getElementById", true},
		{"ebi", "getElementById", true}, // e starts a part.
		{"lement", "getElementById", false},
		{"tsu", "useState", false},
		{"./u", "./util", true},
		{"pr", "Println", true},
	} {
		if _, ok := fuzzyScore(tc.pattern, tc.word); ok != tc.ok {
			t.Errorf("fuzzyScore(%q, %q) matched %v", tc.pattern, tc.word, ok)
		}
	}
	better := func(p, x, y string) {
		t.Helper()
		sx, _ := fuzzyScore(p, x)
		sy, _ := fuzzyScore(p, y)
		if sx <= sy {
			t.Errorf("%q: %q scored %d, not above %q's %d", p, x, sx, y, sy)
		}
	}
	better("gebi", "getElementById", "getEmbeddedBits")
	better("set", "setTimeout", "subsetOf")
	better("Pr", "Println", "pretty")
	better("ab", "abc", "a_b")
}

func TestAPlaceholderWrittenTwiceIsTypedInBoth(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc f() {\n\t\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	u := launch(t, dir)
	u.open("main.go")
	for range 3 {
		u.key(tcell.KeyDown)
	}
	u.key(tcell.KeyEnd)
	u.press("for")
	u.wait("for loop")
	u.key(tcell.KeyEnter)
	u.press("j") // i is written three times.
	u.key(tcell.KeyTab)
	u.press("10")
	u.mod(tcell.KeyCtrlS, tcell.ModCtrl)
	u.waitFile("main.go", "package main\n\nfunc f() {\n\tfor j := 0; j < 10; j++ {\n\t\t\n\t}\n}\n")
}

func TestATriggerCharacterAsksAndTheServersRangeIsReplaced(t *testing.T) {
	// The server says what its item replaces: from after the quote, so "./u" becomes "./util".
	item := `{"isIncomplete":false,"items":[{"label":"./util","kind":19,"textEdit":{"newText":"./util",` +
		`"range":{"start":{"line":2,"character":8},"end":{"line":2,"character":10}}}}]}`
	u, log := lspUI(t, fakeLSPConfig{Init: []byte(`{"completionProvider":{"triggerCharacters":["\"","/","."]}}`),
		Completion: []byte(item)}, map[string]string{"main.go": "package main\n\nimport \n"})
	u.open("main.go")
	u.key(tcell.KeyDown)
	u.key(tcell.KeyDown)
	u.key(tcell.KeyEnd)
	u.key(tcell.KeyF12) // Starts the server, so its trigger characters are known.
	waitLog(t, log, "textDocument/definition")
	u.press(`"./`)
	waitLog(t, log, `"triggerCharacter":"/"`)
	u.press("u")
	u.wait("./util")
	u.key(tcell.KeyEnter)
	u.press(`"`)
	u.mod(tcell.KeyCtrlS, tcell.ModCtrl)
	u.waitFile("main.go", "package main\n\nimport \"./util\"\n")
}

func TestAcceptingAddsTheImportTheServerResolves(t *testing.T) {
	items := `{"isIncomplete":true,"items":[{"label":"Println","kind":3,"data":{"id":1}}]}`
	imp := `{"label":"Println","additionalTextEdits":[{"range":{"start":{"line":1,"character":0},"end":{"line":1,"character":0}},"newText":"import \"fmt\"\n"}]}`
	u, log := lspUI(t, fakeLSPConfig{Init: []byte(`{"completionProvider":{"triggerCharacters":["."],"resolveProvider":true}}`),
		Completion: []byte(items), Resolve: []byte(imp)}, map[string]string{"main.go": "package main\n\nfunc f() {\n\t\n}\n"})
	u.open("main.go")
	for range 3 {
		u.key(tcell.KeyDown)
	}
	u.key(tcell.KeyEnd)
	u.press("Pr")
	u.wait("Println")
	u.press("i")
	waitLog(t, log, `"triggerKind":3`) // The list was incomplete, so typing on asked again.
	u.key(tcell.KeyEnter)
	waitLog(t, log, "completionItem/resolve")
	u.mod(tcell.KeyCtrlS, tcell.ModCtrl)
	u.waitFile("main.go", "package main\nimport \"fmt\"\n\nfunc f() {\n\tPrintln\n}\n")
}

func TestFuzzyPositions(t *testing.T) {
	for _, tc := range []struct {
		pattern, word, want string
	}{
		{"gebi", "getElementById", "[0 3 10 12]"},
		{"pri", "Println", "[0 1 2]"},
		{"./u", "./util", "[0 1 2]"},
	} {
		_, pos, ok := fuzzy(tc.pattern, tc.word, true)
		if got := fmt.Sprint(pos); !ok || got != tc.want {
			t.Errorf("fuzzy(%q, %q) at %s, want %s", tc.pattern, tc.word, got, tc.want)
		}
	}
}

// goUI opens main.go at the start of the empty line in its function, with a fake server.
func goUI(t *testing.T, cfg fakeLSPConfig) (*ui, string) {
	t.Helper()
	u, log := lspUI(t, cfg, map[string]string{"main.go": "package main\n\nfunc f() {\n\t\n}\n"})
	u.open("main.go")
	for range 3 {
		u.key(tcell.KeyDown)
	}
	u.key(tcell.KeyEnd)
	return u, log
}

func TestTheListShowsKindsAndTheChosenItemsDocs(t *testing.T) {
	items := `{"isIncomplete":false,"items":[{"label":"Println","kind":3,"detail":"func(a ...any) (n int, err error)","data":1},` +
		`{"label":"Printf","kind":3,"detail":"func(format string, a ...any)","documentation":{"kind":"markdown","value":"Formats **text**."}}]}`
	resolved := `{"label":"Println","detail":"func(a ...any) (n int, err error)","documentation":"Writes operands."}`
	u, log := goUI(t, fakeLSPConfig{Init: []byte(`{"completionProvider":{"resolveProvider":true}}`), Completion: []byte(items), Resolve: []byte(resolved)})
	u.press("Pr")
	u.wait("ƒ Println")
	u.wait("Formats text.") // Printf, chosen first, has its docs already: markdown, drawn.
	u.key(tcell.KeyDown)
	waitLog(t, log, "completionItem/resolve") // Println is filled in, for its docs.
	u.wait("Writes operands.")
	u.clickOn("Println") // A click puts it in.
	u.mod(tcell.KeyCtrlS, tcell.ModCtrl)
	u.waitFile("main.go", "package main\n\nfunc f() {\n\tPrintln\n}\n")
}

func TestPageDownMovesAScreenOfSuggestions(t *testing.T) {
	var items []string
	for i := range 15 {
		items = append(items, fmt.Sprintf(`{"label":"item%02d","sortText":"%02d"}`, i, i))
	}
	u, _ := goUI(t, fakeLSPConfig{Completion: []byte("[" + strings.Join(items, ",") + "]")})
	u.press("it")
	u.wait("item00")
	u.key(tcell.KeyPgDn)
	u.key(tcell.KeyEnter)
	u.mod(tcell.KeyCtrlS, tcell.ModCtrl)
	u.waitFile("main.go", "package main\n\nfunc f() {\n\titem10\n}\n")
}

func TestParameterHintsFollowTheCall(t *testing.T) {
	sig := `{"signatures":[{"label":"Repeat(s string, count int) string","documentation":"Repeat returns s, count times.",` +
		`"parameters":[{"label":"s string"},{"label":[17,26]}]}],"activeSignature":0,"activeParameter":0}`
	u, log := goUI(t, fakeLSPConfig{Init: []byte(`{"signatureHelpProvider":{"triggerCharacters":["(",","]}}`), Signature: []byte(sig)})
	u.press("x") // Starts the server, through completion.
	waitLog(t, log, "textDocument/completion")
	u.press("(")
	waitLog(t, log, "textDocument/signatureHelp")
	u.wait("Repeat(s string, count int) string")
	u.wait("Repeat returns s, count times.")
	u.key(tcell.KeyEsc)
	u.waitGone("Repeat returns s")
}

func TestScanWordsAndStrings(t *testing.T) {
	if got := fmt.Sprint(scanWords([]byte("x := alpha.beta(alpha, 42, b2, é_ñ)"))); got != "[alpha beta b2 é_ñ]" {
		t.Errorf("scanWords: %s", got)
	}
	for _, tc := range []struct {
		line  string
		start int
		in    bool
	}{
		{`import x from "./co`, 15, true},
		{`f("done") + `, 0, false},
		{`s = 'it\'s ./`, 5, true},
		{"x = `a`, \"b", 10, true},
	} {
		start, in := stringAt([]byte(tc.line), len(tc.line))
		if in != tc.in || in && start != tc.start {
			t.Errorf("stringAt(%q) = %d, %v", tc.line, start, in)
		}
	}
	if !pathLike(`#include "`, "") || !pathLike(`x = "`, "../") || pathLike(`x = "`, "hello") {
		t.Error("pathLike")
	}
}

func TestWordsFromOpenFilesWithoutAServer(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	u := start(t, map[string]string{"a.sh": "alphabet=soup\n", "b.sh": "zebracorn=1\n", "c.py": "zebrafish = 2\n"})
	u.open("b.sh")
	u.open("c.py")
	u.open("a.sh")
	u.key(tcell.KeyDown)
	u.press("alp")
	u.wait("≡ alphabet") // From this file.
	u.key(tcell.KeyEsc)
	u.press(" zeb")
	u.wait("≡ zebracorn") // From another open file of its kind, and not the Python one.
	if strings.Contains(u.text(), "zebrafish") {
		t.Error("a Python file's words were offered in a shell script")
	}
	u.key(tcell.KeyEnter)
	u.press(` "#" alp`) // A # in a string starts no comment.
	u.wait("≡ alphabet")
	u.key(tcell.KeyEsc)
	u.press(" # alp") // In a comment, nothing opens by itself.
	time.Sleep(100 * time.Millisecond)
	if strings.Contains(u.text(), "≡ alphabet") {
		t.Error("suggestions opened in a comment")
	}
	u.key(tcell.KeyEnter)
	u.mod(tcell.KeyCtrlS, tcell.ModCtrl)
	u.waitFile("a.sh", "alphabet=soup\nalp zebracorn \"#\" alp # alp\n")
}

func TestProseOpensNoListByItself(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	u := start(t, map[string]string{"notes.md": "alphabet soup\n"})
	u.open("notes.md")
	u.key(tcell.KeyDown)
	u.press("alp")
	time.Sleep(100 * time.Millisecond)
	u.key(tcell.KeyEnter) // A new line, not a word.
	u.mod(tcell.KeyCtrlS, tcell.ModCtrl)
	u.waitFile("notes.md", "alphabet soup\nalp\n")
	u.press("alp")
	u.alt('/') // Asked for, it shows.
	u.wait("≡ alphabet")
}

func TestPathsInAStringCompleteToFiles(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // No TypeScript server: the files come from LazyCode.
	u := start(t, map[string]string{"app.ts": "\n"})
	if err := os.MkdirAll(filepath.Join(u.dir, "components", ".hidden"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(u.dir, "components", "Button.tsx"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	u.open("app.ts")
	u.press(`import B from "./co`)
	u.wait("▸ components")
	u.key(tcell.KeyEnter) // A folder: its files show next.
	u.wait("▤ Button.tsx")
	if strings.Contains(u.text(), ".hidden") {
		t.Error("a hidden folder showed before a . was typed")
	}
	u.key(tcell.KeyEnter)
	u.press(`";`)
	u.mod(tcell.KeyCtrlS, tcell.ModCtrl)
	u.waitFile("app.ts", "import B from \"./components/Button\";\n") // An import leaves out .tsx.

	u.key(tcell.KeyLeft)
	u.key(tcell.KeyLeft)
	u.key(tcell.KeyLeft)
	u.key(tcell.KeyF12) // On the path: its file, no server needed.
	u.wait("Button.tsx ×")
}

func TestEverySnippetExpands(t *testing.T) {
	for lang, list := range snippets {
		for _, s := range list {
			if out, _ := expandSnippet(s.text); strings.Contains(out, "${") || strings.Contains(out, `\$`) {
				t.Errorf("%s %s: %q", lang, s.label, out)
			}
		}
	}
	if out, _ := expandSnippet(snippets["php"][1].text); !strings.HasPrefix(out, "foreach ($items as $item)") {
		t.Errorf("php foreach: %q", out)
	}
}

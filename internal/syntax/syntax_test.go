package syntax

import (
	"github.com/Juan17la/lazycode/internal/textrules"
	"math/rand"
	"slices"
	"strings"
	"testing"
)

func TestDefaultLanguagesParse(t *testing.T) {
	for _, tc := range []struct{ language, good, bad string }{
		{"go", "package a\nfunc b() {}\n", "package a\nfunc {{{\n"},
		{"javascript", "function a() { return 1; }\n", "function ((( {\n"},
		{"python", "def a():\n    return 1\n", "def (((:\n"},
		{"typescript", "function a(b: number): number { return b; }\n", "function a(b: : { \n"},
		{"jsx", "const a = <b id=\"x\">hi</b>;\n", "const a = <b id=>;\n"},
		{"tsx", "const a = (b: number) => <div>{b}</div>;\n", "const a = (b: : ) => <div>;\n"},
		{"rust", "fn a() -> i32 { 1 }\n", "fn a( -> {\n"},
		{"c", "int a(void) { return 1; }\n", "int a( { return\n"},
		{"cpp", "class A { public: int b() { return 1; } };\n", "class A { public: int b( { };\n"},
		{"csharp", "class A { int B() { return 1; } }\n", "class A { int B( { }\n"},
		{"java", "class A { int b() { return 1; } }\n", "class A { int b( { }\n"},
		{"php", "<?php\nfunction a() { return 1; }\n", "<?php\nfunction a( { return\n"},
		{"ruby", "def a\n  1\nend\n", "def a(\n  1\n"},
		{"lua", "local function a() return 1 end\n", "local function a( return\n"},
		{"json", "{\"a\": [1, true, null]}\n", "{\"a\": [1,, }\n"},
		{"yaml", "a: 1\nb:\n  - c\n", "a: [1\n"},
		{"toml", "[a]\nb = 1\n", "[a\nb = = 1\n"},
		{"bash", "if [ -n \"$a\" ]; then echo a; fi\n", "if then fi fi\n"},
		{"html", "<div class=\"a\">b</div>\n", "<div class=\"a\n"},
		{"css", "a { color: red; }\n", "a { color: red; \n"},
	} {
		if hasErrors, err := Check(tc.language, []byte(tc.good)); err != nil || hasErrors {
			t.Errorf("%s valid code: hasErrors=%v err=%v", tc.language, hasErrors, err)
		}
		if hasErrors, err := Check(tc.language, []byte(tc.bad)); err != nil || !hasErrors {
			t.Errorf("%s broken code: hasErrors=%v err=%v", tc.language, hasErrors, err)
		}
	}
}

func TestUnknownLanguageIsAnError(t *testing.T) {
	if _, err := Check("cobol", nil); err == nil {
		t.Error("want an error")
	}
}

func TestEveryQueryCompiles(t *testing.T) {
	for _, l := range All() {
		h, err := NewHighlighter(l)
		if err != nil {
			t.Errorf("%s: %v", l.Name, err)
			continue
		}
		h.Close()
		h.Close() // Twice is fine.
	}
}

func TestForPath(t *testing.T) {
	for path, want := range map[string]string{
		"a.go": "Go", "a.PY": "Python", "x/a.js": "JavaScript", "a.mjs": "JavaScript", "a.cjs": "JavaScript",
		"a.jsx": "JSX", "a.ts": "TypeScript", "a.tsx": "TSX", "a.txt": "", "Makefile": "", "go": "", ".go": "Go",
		"a.hpp": "C++", "a.cs": "C#", "A.java": "Java", "a.php": "PHP", "a.rb": "Ruby", "a.lua": "Lua", "a.yml": "YAML", "Cargo.toml": "TOML",
		"a.jsonc": "JSON", "a.scss": "CSS", "a.less": "CSS",
	} {
		got := ""
		if l := ForPath(path); l != nil {
			got = l.Name
		}
		if got != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
}

// classes returns the class of each word in src, for the spans of one language.
func classesOf(t *testing.T, path, src string) map[string]Class {
	t.Helper()
	h, err := NewHighlighter(ForPath(path))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	spans, err := h.Update([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]Class{}
	for _, s := range spans {
		out[src[s.Start:s.End]] = s.Class
	}
	return out
}

func TestSpansPerLanguage(t *testing.T) {
	for _, tc := range []struct {
		path, src string
		want      map[string]Class
	}{
		{"a.go", "package a\n// hi\nfunc Add(x int) string { return \"s\" + 1 }\n", map[string]Class{"package": Keyword, "// hi": Comment, "func": Keyword, "Add": Name, "int": Name, "\"s\"": Literal, "1": Literal, "return": Keyword}},
		{"a.py", "def f(x):\n    # c\n    return 'a'\n", map[string]Class{"def": Keyword, "f": Name, "# c": Comment, "return": Keyword, "'a'": Literal}},
		{"a.js", "function f() { return 42 } // c\n", map[string]Class{"function": Keyword, "f": Name, "42": Literal, "// c": Comment}},
		{"a.ts", "interface A { b: string }\nconst x: number = 1\n", map[string]Class{"interface": Keyword, "const": Keyword, "1": Literal}},
		{"a.tsx", "const a = <div className=\"x\">hi</div>\n", map[string]Class{"const": Keyword, "\"x\"": Literal}},
		{"a.jsx", "const a = <b id=\"x\">hi</b>\n", map[string]Class{"const": Keyword, "\"x\"": Literal}},
		{"a.cpp", "class A {};\n// c\nint f() { return 1; }\n", map[string]Class{"class": Keyword, "// c": Comment, "return": Keyword, "1": Literal}},
		{"a.cs", "class A { int F() { return 1; } } // c\n", map[string]Class{"class": Keyword, "return": Keyword, "1": Literal, "// c": Comment}},
		{"A.java", "class A { int f() { return 1; } } // c\n", map[string]Class{"class": Keyword, "return": Keyword, "1": Literal, "// c": Comment}},
		{"a.php", "<?php\nfunction f() { return 'a'; } // c\n", map[string]Class{"function": Keyword, "return": Keyword, "'a'": Literal, "// c": Comment}},
		{"a.rb", "def f\n  'a' # c\nend\n", map[string]Class{"def": Keyword, "end": Keyword, "'a'": Literal, "# c": Comment}},
		{"a.lua", "local function f() return 1 end -- c\n", map[string]Class{"local": Keyword, "function": Keyword, "1": Literal, "-- c": Comment}},
		{"a.yaml", "key: 1 # c\n", map[string]Class{"1": Literal, "# c": Comment}},
		{"a.toml", "key = \"v\" # c\n", map[string]Class{"\"v\"": Literal, "# c": Comment}},
	} {
		got := classesOf(t, tc.path, tc.src)
		for word, class := range tc.want {
			if family(got[word]) != class {
				t.Errorf("%s: %q is class %d, want %d (all: %v)", tc.path, word, got[word], class, got)
			}
		}
	}
}

func TestNarrowerAndLaterCapturesWin(t *testing.T) {
	// "len" is a call (function) and a builtin, which is a later pattern.
	got := classesOf(t, "a.go", "package a\nvar n = len(\"x\")\n")
	if got["len"] != Function {
		t.Errorf("len is %d", got["len"])
	}
}

func TestEmptyInvalidAndBrokenText(t *testing.T) {
	for _, l := range All() {
		h, err := NewHighlighter(l)
		if err != nil {
			t.Fatal(err)
		}
		for _, src := range []string{"", "\xff\xfe\x00 é\xc3", "func (((( {{ \"unterminated", strings.Repeat("(", 5000), "\r\n\r\n"} {
			if _, err := h.Update([]byte(src)); err != nil {
				t.Errorf("%s %q: %v", l.Name, src, err)
			}
		}
		h.Drop()
		if _, err := h.Update([]byte("x")); err != nil { // After Drop, it starts over.
			t.Error(err)
		}
		h.Close()
		if _, err := h.Update(nil); err == nil {
			t.Error("a closed highlighter parsed")
		}
	}
}

// code is valid Go, so that each edit in the test starts from sensible text.
const code = `package main

import "fmt"

// Greeting is shown first. héllo 你好 🙂
type Greeting struct {
	Text string
	N    int
}

func (g Greeting) Say(n int) string {
	if n > 3 {
		return "many 🙂 " + g.Text
	}
	return fmt.Sprintf("%s %d", g.Text, n) // done
}

func main() {
	g := Greeting{Text: "hi 你好", N: 2}
	for i := 0; i < 3; i++ {
		fmt.Println(g.Say(i))
	}
}
`

// Reparsing an edited tree has to colour the text as a fresh parse does, however the text changed.
func TestIncrementalMatchesFreshParse(t *testing.T) {
	inserts := []string{"x", "\n", "\t", "é", "你", "🙂", "// c\n", "\"s\"", "func f() {}\n", "{", "}", "(", ")", "/*", "*/", "`", "\r\n", ""}
	rng := rand.New(rand.NewSource(1))
	inc, _ := NewHighlighter(ForPath("a.go"))
	defer inc.Close()
	text := []byte(code)
	if _, err := inc.Update(text); err != nil {
		t.Fatal(err)
	}
	mismatched := 0
	for i := range 400 {
		a := rng.Intn(len(text) + 1)
		b := min(len(text), a+rng.Intn(6))
		next := slices.Concat(text[:a], []byte(inserts[rng.Intn(len(inserts))]), text[b:])
		if i%50 == 49 {
			next = []byte(code) // Back to valid text now and then, so that edits aren't all on broken code.
		}
		got, err := inc.Update(next)
		if err != nil {
			t.Fatal(err)
		}
		fresh, _ := NewHighlighter(ForPath("a.go"))
		want, _ := fresh.Update(next)
		fresh.Close()
		if !slices.Equal(got, want) {
			mismatched++
			if !hasError(t, next) { // On valid code the two must agree.
				t.Fatalf("edit %d changed %q to %q: incremental and fresh spans differ", i, text, next)
			}
		}
		text = next
	}
	t.Logf("%d of 400 edits on broken code coloured differently from a fresh parse", mismatched)
}

func hasError(t *testing.T, src []byte) bool {
	t.Helper()
	bad, err := Check("go", src)
	if err != nil {
		t.Fatal(err)
	}
	return bad
}

// Edits that keep the code valid must agree exactly, including after multi-byte text.
func TestIncrementalOnValidEdits(t *testing.T) {
	steps := []struct{ old, new string }{
		{"Greeting is shown", "Greeting 你好🙂 is shown"},
		{"many 🙂", "many"},
		{"n > 3", "n > 30"},
		{"// done", "// done é\n\t// more"},
		{"Say(n int)", "Say(n, m int)"},
		{"\"hi 你好\"", "\"\""},
	}
	inc, _ := NewHighlighter(ForPath("a.go"))
	defer inc.Close()
	text := code
	inc.Update([]byte(text)) //nolint:errcheck // Checked below.
	for _, s := range steps {
		if !strings.Contains(text, s.old) {
			t.Fatalf("%q isn't in the text", s.old)
		}
		text = strings.Replace(text, s.old, s.new, 1)
		got, err := inc.Update([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		fresh, _ := NewHighlighter(ForPath("a.go"))
		want, _ := fresh.Update([]byte(text))
		fresh.Close()
		if !slices.Equal(got, want) {
			t.Fatalf("after %q -> %q the spans differ", s.old, s.new)
		}
	}
}

func TestDiffPoints(t *testing.T) {
	e := diff([]byte("ab\ncd\nef"), []byte("ab\ncXd\nef"))
	if e.StartByte != 4 || e.OldEndByte != 4 || e.NewEndByte != 5 || e.StartPosition.Row != 1 || e.StartPosition.Column != 1 || e.NewEndPosition.Column != 2 {
		t.Errorf("%+v", e)
	}
	e = diff([]byte("a\nb"), []byte("a"))
	if e.StartByte != 1 || e.OldEndByte != 3 || e.NewEndByte != 1 || e.OldEndPosition.Row != 1 || e.OldEndPosition.Column != 1 {
		t.Errorf("%+v", e)
	}
	diff(nil, nil)
}

func TestCursor(t *testing.T) {
	spans := []Span{{2, 4, Keyword}, {6, 7, Comment}, {10, 12, Name}}
	c := NewCursor(spans)
	for off, want := range map[int]Class{0: None, 2: Keyword, 3: Keyword, 4: None, 6: Comment, 8: None, 11: Name, 50: None} {
		if got := c.At(off); got != want {
			t.Errorf("At(%d) = %d, want %d", off, got, want)
		}
	}
	if NewCursor(nil).At(3) != None {
		t.Error("no spans")
	}
}

func BenchmarkUpdateOneMiB(b *testing.B) {
	src := []byte(strings.Repeat(code[strings.Index(code, "type"):], 1<<20/len(code)))
	h, _ := NewHighlighter(ForPath("a.go"))
	defer h.Close()
	b.Run("first parse", func(b *testing.B) {
		for range b.N {
			h.Drop()
			h.Update(src) //nolint:errcheck // Benchmark.
		}
	})
	b.Run("one keystroke", func(b *testing.B) {
		h.Update(src) //nolint:errcheck // Benchmark.
		edited := slices.Concat(src[:len(src)/2], []byte("x"), src[len(src)/2:])
		for i := range b.N {
			if i%2 == 0 {
				h.Update(edited) //nolint:errcheck // Benchmark.
			} else {
				h.Update(src) //nolint:errcheck // Benchmark.
			}
		}
	})
}

// Literal and Name stand for groups of classes in the highlighting table.
const (
	Literal Class = 200 + iota
	Name
)

func family(c Class) Class {
	switch c {
	case String, Number, Constant:
		return Literal
	case Function, Type:
		return Name
	}
	return c
}

func TestClassesAreTellableApart(t *testing.T) {
	got := classesOf(t, "a.go", "package a\ntype T int\nfunc F() { _ = \"s\"; _ = 1 }\n")
	if got["T"] != Type || got["F"] != Function || got["\"s\""] != String || got["1"] != Number {
		t.Errorf("all: %v", got)
	}
}

func TestNewLanguagesAreColoured(t *testing.T) {
	for _, tc := range []struct {
		path, src, word string
		want            Class
	}{
		{"a.rs", "fn main() { let x = 1; }\n", "let", Keyword},
		{"a.c", "int main(void) { return 0; } // c\n", "return", Keyword},
		{"a.json", "{\"a\": 1}\n", "1", Number},
		{"a.sh", "if true; then echo hi; fi # c\n", "if", Keyword},
		{"a.html", "<!-- c --><p id=\"x\">hi</p>\n", "<!-- c -->", Comment},
		{"a.css", "/* c */ a { color: red; }\n", "/* c */", Comment},
	} {
		if got := classesOf(t, tc.path, tc.src); got[tc.word] != tc.want {
			t.Errorf("%s: %q is %d, want %d (all: %v)", tc.path, tc.word, got[tc.word], tc.want, got)
		}
	}
}

func TestPackRulesColourItsFilesAndNotBuiltIns(t *testing.T) {
	set, err := textrules.Compile([]textrules.Rule{{Class: "keyword", Pattern: `\bwhen\b`}, {Class: "comment", Pattern: `#.*$`}})
	if err != nil {
		t.Fatal(err)
	}
	SetPacks([]Pack{{Name: "Toy", Extensions: []string{"toy", ".GO"}, Rules: set}})
	defer SetPacks(nil)
	if ForPath("a.go").Name != "Go" {
		t.Error("a pack replaced a built-in grammar")
	}
	l := ForPath("a.TOY")
	if l == nil || l.Name != "Toy" {
		t.Fatalf("got %+v", l)
	}
	h, err := NewHighlighter(l)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	spans, err := h.Update([]byte("when x # c\n"))
	if err != nil || len(spans) != 2 || spans[0].Class != Keyword || spans[1].Class != Comment {
		t.Fatalf("%v, %v", spans, err)
	}
	h.Drop() // Must be safe without a tree.
}

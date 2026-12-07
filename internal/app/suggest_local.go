package app

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Juan17la/lazycode/internal/buffer"
	"github.com/Juan17la/lazycode/internal/editor"
	"github.com/Juan17la/lazycode/internal/lsp"
	"github.com/Juan17la/lazycode/internal/syntax"
)

// Suggestions that need no server, as VS Code makes: the words in open files of the same kind,
// and the files a path in a string can name.

const (
	maxWordFile = 1 << 20 // Bigger files give no words.
	maxWords    = 5000
	maxPathList = 500
)

// wordsAt are a file's words, for the text they were taken from.
type wordsAt struct {
	snap  buffer.Snapshot
	words []string
}

// wordItems are the words of the file being typed in, but the one at the cursor, and of the other
// open files of its language, as suggestions. skip are labels already offered, such as snippets.
func (a *app) wordItems(it *tabItem, start, end int, skip []compItem) []compItem {
	f := it.ed.File
	seen := map[string]bool{}
	for _, x := range skip {
		seen[x.Label] = true
	}
	var out []compItem
	add := func(words []string) {
		for _, w := range words {
			if len(out) >= maxWords {
				return
			}
			if !seen[w] {
				seen[w] = true
				out = append(out, compItem{lsp.CompletionItem{Label: w, Text: w, Filter: w, Kind: 1, Resolved: true}, -1, -1, 0})
			}
		}
	}
	if f.Len() <= maxWordFile {
		add(scanWords(f.Slice(0, start)))
		add(scanWords(f.Slice(end, f.Len())))
	}
	cache := map[*buffer.File]wordsAt{} // Only open files stay in it.
	for other := range a.openFiles() {
		if other == f || other.Len() > maxWordFile || !sameLanguage(f.Path, other.Path) {
			continue
		}
		w, ok := a.wordCache[other]
		if !ok || !w.snap.Same(other.Snapshot) {
			w = wordsAt{other.Snapshot, scanWords(other.Slice(0, other.Len()))}
		}
		cache[other] = w
		add(w.words)
	}
	a.wordCache = cache
	return out
}

// scanWords returns text's words of two or more letters, each once, in order. A number isn't one.
func scanWords(text []byte) []string {
	var out []string
	seen := map[string]bool{}
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRune(text[i:])
		if !isWordRune(r) {
			i += size
			continue
		}
		j := i
		for j < len(text) {
			r, size := utf8.DecodeRune(text[j:])
			if !isWordRune(r) {
				break
			}
			j += size
		}
		first, _ := utf8.DecodeRune(text[i:])
		if w := string(text[i:j]); utf8.RuneCountInString(w) >= 2 && !unicode.IsDigit(first) && !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
		i = j
	}
	return out
}

// sameLanguage says whether two files share a language, so one's words suit the other.
func sameLanguage(x, y string) bool {
	_, lx, okx := lsp.ForPath(x)
	_, ly, oky := lsp.ForPath(y)
	if okx && oky {
		return snippetFamily(lx) == snippetFamily(ly)
	}
	return strings.EqualFold(filepath.Ext(x), filepath.Ext(y))
}

// quietAt says whether typing at offset opens no list by itself, as in VS Code: in a comment, and
// in prose such as Markdown, where Enter is for new lines. Alt+/ still asks.
func (a *app) quietAt(f *buffer.File, offset int) bool {
	ext := strings.ToLower(filepath.Ext(f.Path))
	switch ext {
	case ".md", ".markdown", ".txt", ".rst":
		return true
	}
	// Colours come a moment after typing, so a comment just typed is found on its line too.
	if offset > 0 && syntax.NewCursor(a.highlightSpans(f)).At(offset-1) == syntax.Comment {
		return true
	}
	marker := lineComments[ext]
	if marker == "" {
		return false
	}
	line := f.Slice(f.LineStart(f.LineOf(offset)), offset)
	for i := 0; ; {
		at := bytes.Index(line[i:], []byte(marker))
		if at < 0 {
			return false
		}
		if _, in := stringAt(line, i+at); !in {
			return true
		}
		i += at + len(marker)
	}
}

// lineComments are what starts a comment that runs to the end of the line, by extension.
var lineComments = map[string]string{}

func init() {
	for marker, exts := range map[string]string{
		"//": ".go .js .jsx .ts .tsx .mjs .cjs .rs .c .h .cc .cpp .hpp .java .kt .swift .cs .scss .dart .php .zig",
		"#":  ".py .sh .bash .zsh .yaml .yml .toml .rb .pl .r .ps1 .nix .tf .conf",
		"--": ".lua .sql .hs .elm",
	} {
		for _, ext := range strings.Fields(exts) {
			lineComments[ext] = marker
		}
	}
}

// stringAt finds the string the cursor is in on its line: the offset in line where its text starts,
// and whether it's in one at all. Quotes are ", ' and `, and a backslash escapes.
func stringAt(line []byte, col int) (start int, ok bool) {
	var quote byte
	for i := 0; i < col && i < len(line); i++ {
		switch ch := line[i]; {
		case quote == 0 && (ch == '"' || ch == '\'' || ch == '`'):
			quote, start = ch, i+1
		case quote != 0 && ch == '\\':
			i++
		case ch == quote:
			quote = 0
		}
	}
	return start, quote != 0
}

// pathLike says whether a string's text before the cursor is a file path: it starts as one, or
// what comes before the string takes a path, such as #include or src=.
func pathLike(before, text string) bool {
	for _, p := range []string{"./", "../", "/", "~/"} {
		if strings.HasPrefix(text, p) {
			return true
		}
	}
	if text == "." || text == ".." {
		return true
	}
	before = strings.ToLower(strings.TrimSpace(before[:len(before)-1])) // Without the quote.
	for _, s := range []string{"#include", "@import", "src=", "href=", "url("} {
		if strings.HasSuffix(before, s) {
			return true
		}
	}
	return false
}

// pathAt says, inside a string that's a path, which folder it's naming and where in the file the
// last part of the path, the one being typed, starts.
func pathAt(e *editor.Editor) (dir string, from int, ok bool) {
	f := e.File
	cur := e.CursorOffset()
	lineStart := f.LineStart(f.LineOf(cur))
	line := f.Slice(lineStart, cur)
	start, in := stringAt(line, len(line))
	if !in {
		return "", 0, false
	}
	text := string(line[start:])
	if !pathLike(string(line[:start]), text) {
		return "", 0, false
	}
	slash := strings.LastIndexByte(text, '/')
	return resolvePath(f.Path, text[:slash+1]), lineStart + start + slash + 1, true
}

// resolvePath is where a path written in file points: from the file's folder unless it's absolute
// or starts at the home folder.
func resolvePath(file, path string) string {
	switch {
	case strings.HasPrefix(path, "~/"):
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		return filepath.Join(home, path[2:])
	case filepath.IsAbs(path):
		return filepath.Clean(path)
	}
	return filepath.Join(filepath.Dir(file), path)
}

// jsLike are the extensions an import in JavaScript or TypeScript leaves out.
var jsLike = []string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs"}

// pathItems are the entries of dir as suggestions for the part of a path that starts at from:
// folders end in / and open the list again, and hidden ones show once a . is typed. An import in
// JavaScript or TypeScript leaves out the file's extension, as it's written there.
func pathItems(file, dir string, from int, typed string) []compItem {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	_, lang, _ := lsp.ForPath(file)
	dropExt := snippetFamily(lang) == "js"
	var out []compItem
	for _, en := range entries {
		name := en.Name()
		if strings.HasPrefix(name, ".") && !strings.HasPrefix(typed, ".") {
			continue
		}
		x := compItem{lsp.CompletionItem{Label: name, Text: name, Filter: name, Kind: 17, Resolved: true}, from, -1, 0}
		if en.IsDir() {
			x.Kind, x.Text = 19, name+"/"
		} else if ext := filepath.Ext(name); dropExt && slices.Contains(jsLike, ext) {
			x.Text = strings.TrimSuffix(strings.TrimSuffix(name, ext), ".d")
		}
		out = append(out, x)
		if len(out) == maxPathList {
			break
		}
	}
	return out
}

// importTarget is the file that the path in the string under the cursor names, trying the
// extensions an import leaves out and a folder's index file, or "" if it names none.
func importTarget(e *editor.Editor) string {
	f := e.File
	cur := e.CursorOffset()
	lineStart := f.LineStart(f.LineOf(cur))
	line := f.Line(f.LineOf(cur))
	start, in := stringAt(line, cur-lineStart)
	if !in {
		return ""
	}
	end := start + bytes.IndexByte(line[start:], line[start-1])
	if end < start {
		return ""
	}
	text := string(line[start:end])
	if text == "" || strings.ContainsAny(text, "\n:*?<>|") && !filepath.IsAbs(text) {
		return ""
	}
	base := resolvePath(f.Path, text)
	if base == "" {
		return ""
	}
	tries := []string{base}
	for _, ext := range slices.Concat(jsLike, []string{".d.ts", ".py", ".css", ".scss", ".json"}) {
		tries = append(tries, base+ext)
	}
	for _, ext := range jsLike {
		tries = append(tries, filepath.Join(base, "index"+ext))
	}
	for _, p := range tries {
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

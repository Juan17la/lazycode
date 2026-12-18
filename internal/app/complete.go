package app

import (
	"bytes"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Juan17la/lazycode/internal/editor"
	"github.com/Juan17la/lazycode/internal/lsp"
	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

// completionRows is how many suggestions show at once.
const completionRows = 10

// compItem is a suggestion: a snippet, or what a server sent. from and to are what it replaces, in
// the text the server was asked about, or -1 for the word being typed.
type compItem struct {
	lsp.CompletionItem
	from, to int
	score    int
}

// completion is the suggestion list under the cursor, as VS Code shows while typing: the
// language's snippets, plus what its server suggests.
type completion struct {
	it        *tabItem
	start     int // Where the word being completed starts.
	trigger   string
	snips     []compItem
	items     []compItem // The server's latest answer.
	local     []compItem // Without a server's answer: the files a path names, or words.
	inPath    bool
	wordsDone bool // local holds the words.
	shown     []compItem
	sel, top  int
	asked     bool    // The server was asked for this word.
	asking    bool    // An answer is on its way.
	again     bool    // Typing went on while it was: ask again when it comes.
	more      bool    // The server's list was incomplete, so typing on asks again.
	req       request // The text the server's items refer to.
	lc        *lspClient
	resolved  map[string]lsp.CompletionItem // Items the server filled in, by key.
	resolving bool
	docKey    string // The docs panel's item and width, and its lines, laid out once.
	docLines  []chatLine
}

func (x compItem) key() string { return x.Label + "\x00" + x.Text }

// item is x with what the server filled in since, if it has.
func (c *completion) item(x compItem) compItem {
	if r, ok := c.resolved[x.key()]; ok {
		x.CompletionItem = r
	}
	return x
}

// afterEditorKey opens, narrows or closes the list after a key went to a file.
func (a *app) afterEditorKey(it *tabItem, ev *tcell.EventKey, before *completion) {
	if it == nil || it.ed == nil {
		a.complete = nil
		return
	}
	typed := ev.Key() == tcell.KeyRune && ev.Modifiers()&(tcell.ModCtrl|tcell.ModAlt) == 0
	back := ev.Key() == tcell.KeyBackspace || ev.Key() == tcell.KeyBackspace2
	switch {
	case typed: // A word letter or a trigger character opens it. Anything else closes it.
		a.suggest(it, false)
	case back && a.complete != nil:
		a.suggest(it, false)
	case a.complete == before: // Any other key closes it, unless the key itself opened it.
		a.complete = nil
	}
}

func isWordRune(r rune) bool {
	return r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// suggestCommand is Alt+/: suggest here even with nothing typed, starting the server if need be.
func (a *app) suggestCommand() {
	if it := a.currentFile(); it != nil {
		a.suggest(it, true)
		if a.complete != nil && len(a.complete.shown) == 0 && !a.complete.asked {
			a.message = "No suggestions here."
		}
	}
}

func (a *app) suggest(it *tabItem, explicit bool) {
	e := it.ed
	if e.CursorCount() > 1 {
		a.complete = nil
		return
	}
	cur := e.CursorOffset()
	start, _ := e.WordAtCursor()
	start = min(start, cur)
	trigger := ""
	dir, pathFrom, inPath := pathAt(e)
	if !explicit && !inPath && a.quietAt(e.File, start) {
		a.complete = nil
		return
	}
	if start == cur {
		trigger = a.triggerAt(e.File.Path, e.File.Slice(max(0, cur-4), cur))
		if trigger == "" && !explicit && !inPath {
			a.complete = nil
			return
		}
	}
	c := a.complete
	if c == nil || c.it != it || c.start != start {
		c = &completion{it: it, start: start, trigger: trigger, inPath: inPath}
		if inPath {
			c.local = pathItems(e.File.Path, dir, pathFrom, string(e.File.Slice(pathFrom, cur)))
		} else if trigger == "" {
			_, lang, _ := lsp.ForPath(e.File.Path)
			for _, x := range snippets[snippetFamily(lang)] {
				c.snips = append(c.snips, compItem{lsp.CompletionItem{Label: x.label, Detail: x.detail, Text: x.text,
					Filter: x.label, Snippet: true, Resolved: true}, -1, -1, 0})
			}
		}
		a.complete = c
	}
	switch {
	case !c.asked && (explicit || a.serverUsable(e.File.Path)):
		c.asked = true
		a.withServer(e.File.Path, func(lc *lspClient, languageID string) {
			// While the server started, the word may have changed: what's typed now is what's asked.
			if now := a.complete; now != nil && now.it == it {
				now.asked = true
				kind := lsp.Invoked
				if now.trigger != "" && it.ed.CursorOffset() == now.start {
					kind = lsp.Triggered
				}
				a.askCompletion(lc, languageID, now, kind)
			}
		})
	case c.asked && c.more && c.lc != nil:
		_, languageID, _ := lsp.ForPath(e.File.Path)
		a.askCompletion(c.lc, languageID, c, lsp.Incomplete)
	}
	a.filterCompletion()
}

// triggerAt says which trigger character ends before, if one does: the running server's own, or
// "." and "::" until it runs.
func (a *app) triggerAt(path string, before []byte) string {
	r, _ := utf8.DecodeLastRune(before)
	if r == utf8.RuneError {
		return ""
	}
	if lc := a.runningServer(path); lc != nil && lc.Triggers != "" {
		if strings.ContainsRune(lc.Triggers, r) {
			return string(r)
		}
		return ""
	}
	if r == '.' || bytes.HasSuffix(before, []byte("::")) {
		return string(r)
	}
	return ""
}

// runningServer is the file's server if it's running, else nil.
func (a *app) runningServer(path string) *lspClient {
	srv, _, ok := lsp.ForPath(path)
	if !ok {
		return nil
	}
	return a.lang.clients[srv.Name+"\x00"+lsp.Root(srv, path, a.dirPath())]
}

// serverUsable says whether typing may ask the file's server, starting it, without a message
// on every key about why it can't.
func (a *app) serverUsable(path string) bool {
	srv, _, ok := lsp.ForPath(path)
	if !ok {
		return false
	}
	l := &a.lang
	key := srv.Name + "\x00" + lsp.Root(srv, path, a.dirPath())
	if l.clients[key] != nil {
		return true
	}
	if l.starting[key] || l.crashes[key] >= maxServerCrashes {
		return false
	}
	_, err := exec.LookPath(srv.Command)
	return err == nil
}

// askCompletion asks the server on a goroutine, one question at a time: typing while it answers asks
// again after, if the answer was incomplete. A failure says nothing: the list keeps what it has. An
// answer for a word no longer being typed is dropped.
func (a *app) askCompletion(lc *lspClient, languageID string, c *completion, kind int) {
	if a.complete != c {
		return
	}
	if c.asking {
		c.again = true
		return
	}
	c.asking = true
	r := a.newRequest(c.it)
	go func() {
		doc := lsp.NewDoc(r.text)
		err := lc.Sync(r.file.Path, languageID, r.text)
		var items []lsp.CompletionItem
		more := false
		if err == nil {
			items, more, err = lc.Completion(r.file.Path, doc.Position(r.off), kind, c.trigger)
		}
		a.post(func() {
			c.asking = false
			if err != nil || a.complete != c {
				return
			}
			c.items, c.more, c.req, c.lc = c.items[:0], more, r, lc
			for _, x := range items {
				from, to := -1, -1
				if x.Range != nil {
					from, to = doc.Offset(x.Range.Start), doc.Offset(x.Range.End)
				}
				c.items = append(c.items, compItem{x, from, to, 0})
			}
			if c.again && c.more {
				c.again = false
				a.askCompletion(lc, languageID, c, lsp.Incomplete)
			}
			c.again = false
			a.filterCompletion()
		})
	}()
}

// filterCompletion keeps what matches what's typed, best match first. Each item is matched against
// the text it would replace, which for a server's item can start before the word, as a path does.
func (a *app) filterCompletion() {
	c := a.complete
	f := c.it.ed.File
	cur := c.it.ed.CursorOffset()
	if cur < c.start || f.LineOf(cur) != f.LineOf(c.start) {
		a.complete = nil
		return
	}
	lineStart := f.LineStart(f.LineOf(cur))
	seen := map[string]bool{}
	c.shown = nil
	all := slices.Concat(c.snips, c.items)
	if len(c.items) == 0 && !c.asking { // Until the server answers, or when it has nothing.
		if !c.inPath && !c.wordsDone {
			_, end := c.it.ed.WordAtCursor()
			c.local, c.wordsDone = a.wordItems(c.it, c.start, max(end, cur), c.snips), true
		}
		all = append(all, c.local...)
	}
	for _, x := range all {
		from := c.start
		if x.from >= 0 {
			from = x.from
		}
		if from > cur || from < lineStart {
			continue
		}
		key := x.key()
		if score, ok := fuzzyScore(string(f.Slice(from, cur)), x.Filter); ok && !seen[key] {
			seen[key] = true
			x.score = score
			c.shown = append(c.shown, x)
		}
	}
	slices.SortStableFunc(c.shown, func(x, y compItem) int { return y.score - x.score })
	c.sel, c.top = 0, 0
	a.resolveSelected()
}

// resolveSelected asks the server to fill in the chosen item, for its documentation and the import
// it brings, one item at a time.
func (a *app) resolveSelected() {
	c := a.complete
	if c == nil || len(c.shown) == 0 || c.lc == nil || c.resolving {
		return
	}
	x := c.item(c.shown[c.sel])
	if x.Resolved {
		return
	}
	c.resolving = true
	lc := c.lc
	go func() {
		item, err := lc.Resolve(x.CompletionItem)
		a.post(func() {
			c.resolving = false
			item.Resolved = true // A failure isn't asked again.
			if c.resolved == nil {
				c.resolved = map[string]lsp.CompletionItem{}
			}
			if err != nil {
				item = x.CompletionItem
				item.Resolved = true
			}
			c.resolved[x.key()] = item
			if a.complete == c {
				a.resolveSelected()
			}
		})
	}()
}

// fuzzyScore says whether every letter of pattern is in word, in order and ignoring case, with the
// first at the start of word or of a part of it, as VS Code matches suggestions. Higher scores are
// better: letters at the starts of parts (gEBI for getElementById), letters in a row, the same case.
func fuzzyScore(pattern, word string) (int, bool) {
	score, _, ok := fuzzy(pattern, word, false)
	return score, ok
}

// fuzzy is fuzzyScore, and with positions, which runes of word the best match uses.
func fuzzy(pattern, word string, positions bool) (int, []int, bool) {
	if pattern == "" {
		return 0, nil, true
	}
	p, w := []rune(pattern), []rune(word)
	if len(p) > len(w) {
		return 0, nil, false
	}
	const none = -1 << 30
	prev, cur := make([]int, len(w)), make([]int, len(w)) // Best score with p[i] at w[j].
	var from [][]int                                      // Where p[i-1] was, for that best.
	for i := range p {
		if positions {
			from = append(from, make([]int, len(w)))
		}
		best, bestAt := none, -1 // The best of prev before j-1: a gap before this letter.
		for j := range w {
			if i > 0 && j >= 2 && prev[j-2] > best {
				best, bestAt = prev[j-2], j-2
			}
			cur[j] = none
			if unicode.ToLower(p[i]) != unicode.ToLower(w[j]) {
				continue
			}
			s := 1
			if p[i] == w[j] {
				s++
			}
			partStart := j == 0 || !isWordRune(w[j-1]) || w[j-1] == '_' || unicode.IsUpper(w[j]) && !unicode.IsUpper(w[j-1])
			if partStart {
				s += 6
			}
			if j == 0 {
				s += 4
			}
			at := -1
			switch {
			case i == 0 && partStart:
				cur[j] = s
			case i == 0:
			default:
				if j > 0 && prev[j-1] > none {
					cur[j], at = prev[j-1]+s+3, j-1
				}
				if best > none && best+s > cur[j] {
					cur[j], at = best+s, bestAt
				}
			}
			if positions {
				from[i][j] = at
			}
		}
		prev, cur = cur, prev
	}
	end := 0
	for j := range prev {
		if prev[j] > prev[end] {
			end = j
		}
	}
	best := prev[end]
	if best <= none {
		return 0, nil, false
	}
	if strings.HasPrefix(strings.ToLower(word), strings.ToLower(pattern)) {
		best += 20 // What's typed so far, exactly.
	}
	var pos []int
	if positions {
		pos = make([]int, len(p))
		for i, j := len(p)-1, end; i >= 0; i-- {
			pos[i] = j
			j = from[i][j]
		}
	}
	return best, pos, true
}

// completeKey takes the keys the list uses while it shows. Others go on to the file.
func (a *app) completeKey(it *tabItem, ev *tcell.EventKey) bool {
	c := a.complete
	if c.it != it || len(c.shown) == 0 || ev.Modifiers()&(tcell.ModCtrl|tcell.ModAlt) != 0 {
		return false
	}
	switch ev.Key() {
	case tcell.KeyUp:
		c.sel = (c.sel + len(c.shown) - 1) % len(c.shown)
	case tcell.KeyDown:
		c.sel = (c.sel + 1) % len(c.shown)
	case tcell.KeyPgUp:
		c.sel = max(0, c.sel-completionRows)
	case tcell.KeyPgDn:
		c.sel = min(len(c.shown)-1, c.sel+completionRows)
	case tcell.KeyEnter, tcell.KeyTab:
		a.acceptCompletion()
		return true
	case tcell.KeyEsc:
		a.complete = nil
		return true
	default:
		return false
	}
	a.resolveSelected()
	return true
}

// acceptCompletion puts the chosen suggestion in place of what it replaces, with the edits it
// brings such as an import, as one undo step. A snippet's placeholders are selected in turn by Tab.
func (a *app) acceptCompletion() {
	c := a.complete
	a.complete = nil
	x := c.item(c.shown[c.sel])
	e := c.it.ed
	f := e.File
	cur := e.CursorOffset()
	from, end := c.start, cur
	if x.from >= 0 { // The server's range, moved on by what was typed since it was asked.
		from, end = x.from, min(f.Len(), cur+max(0, x.to-c.req.off))
	}
	text := x.Text
	stops := []tabStop{{0, [][2]int{{len(text), len(text)}}}}
	if x.Snippet {
		text, stops = expandSnippet(text)
	}
	lineStart := f.LineStart(f.LineOf(from))
	line := f.Slice(lineStart, from)
	indent := string(line[:len(line)-len(bytes.TrimLeft(line, " \t"))])
	crlf := firstBreakIsCRLF(f.Slice(lineStart, f.Len()))
	fit := func(s string) string { // Later lines take this line's indent, and the file's indent unit.
		s = strings.ReplaceAll(s, "\n", "\n"+indent)
		return lineEndings(strings.ReplaceAll(s, "\t", e.IndentUnit()), crlf)
	}
	at := func(i int) int { return from + len(fit(text[:i])) }
	for _, s := range stops {
		for k, sp := range s.spans {
			s.spans[k] = [2]int{at(sp[0]), at(sp[1])}
		}
	}
	extra := a.extraEdits(c, x.Edits, from)
	shift := 0 // What an import added above moves the snippet by.
	for _, ed := range extra {
		shift += len(ed.Text) - (ed.End - ed.Start)
	}
	snap := f.Snapshot
	a.editWith(c.it, func() error {
		return e.ApplyEdits(append([]editor.Edit{{Start: from, End: end, Old: string(f.Slice(from, end)), Text: fit(text)}}, extra...))
	})
	if f.Snapshot.Same(snap) {
		return // editWith said why.
	}
	run := &snippetRun{it: c.it, stops: stops}
	run.shift(shift)
	run.show() // The first placeholder, or the end when there's none.
	if len(stops) > 1 {
		a.snippet = run
	}
	if !x.Resolved && c.lc != nil {
		a.resolveCompletion(c, x, from)
	}
	if x.Kind == 19 && strings.HasSuffix(text, "/") { // A folder: its files next.
		a.suggest(c.it, false)
	}
}

// extraEdits are an item's edits that come before what it replaces and still find the text they
// expect, as byte offsets in the file. Others are left out rather than fail the whole completion.
// shortcut: edits after the completion, which servers rarely send, are dropped.
func (a *app) extraEdits(c *completion, edits []lsp.TextEdit, before int) []editor.Edit {
	if len(edits) == 0 || c.req.text == nil {
		return nil
	}
	es, err := editsFor(c.req.text, edits)
	if err != nil {
		return nil
	}
	f := c.it.ed.File
	var out []editor.Edit
	for _, e := range es {
		if e.End <= before && bytes.Equal(f.Slice(e.Start, e.End), []byte(e.Old)) {
			out = append(out, e)
		}
	}
	return out
}

// resolveCompletion asks the server for what an accepted item brings, such as an import, and adds
// it as its own undo step.
func (a *app) resolveCompletion(c *completion, x compItem, before int) {
	f := c.it.ed.File
	go func() {
		item, err := c.lc.Resolve(x.CompletionItem)
		a.post(func() {
			if err != nil || len(item.Edits) == 0 || !a.isOpen(f) {
				return
			}
			edits := a.extraEdits(c, item.Edits, before)
			if len(edits) == 0 {
				return
			}
			size := f.Len()
			a.editWith(c.it, func() error { return c.it.ed.ApplyEdits(edits) })
			if s := a.snippet; s != nil && s.it == c.it {
				s.shift(f.Len() - size)
			}
		})
	}()
}

// tabStop is a snippet placeholder: its number, 0 for where the cursor ends, and where it's written.
type tabStop struct {
	n     int
	spans [][2]int
}

// snippetRun is a snippet being filled in: Tab and Shift+Tab select its placeholders in turn.
type snippetRun struct {
	it    *tabItem
	stops []tabStop
	i     int
	size  int // The file's length when stop i was selected.
}

// show selects the current placeholder, everywhere it's written, and ends the run on the last.
func (s *snippetRun) show() {
	s.it.ed.SelectRanges(s.stops[s.i].spans)
	s.size = s.it.ed.File.Len()
}

// shift moves every placeholder by n, for text added above the snippet.
func (s *snippetRun) shift(n int) {
	for _, st := range s.stops {
		for k := range st.spans {
			st.spans[k][0] += n
			st.spans[k][1] += n
		}
	}
	s.size += n
}

// sync moves the placeholders on by what was typed into the current one, which grew by the same
// amount everywhere it's written. It's false once the edits were anywhere else.
// shortcut: placeholders inside the one typed over keep their old places; VS Code drops them.
func (s *snippetRun) sync() bool {
	e := s.it.ed
	cur := s.stops[s.i].spans
	delta := e.File.Len() - s.size
	if delta%len(cur) != 0 {
		return false
	}
	d := delta / len(cur)
	moved := func(at int) int {
		n := 0
		for _, sp := range cur {
			if sp[1] <= at {
				n++
			}
		}
		return at + n*d
	}
	for k, st := range s.stops {
		if k == s.i {
			continue
		}
		for j, sp := range st.spans {
			st.spans[j] = [2]int{moved(sp[0]), moved(sp[1])}
		}
	}
	for j, sp := range cur {
		cur[j] = [2]int{sp[0] + j*d, sp[1] + (j+1)*d}
	}
	s.size = e.File.Len()
	at := e.CursorOffset()
	return cur[0][0] <= at && at <= cur[0][1]
}

// snippetKey is Tab and Shift+Tab while a snippet is filled in. Anything else, or edits away from
// the placeholder, end it, and the key does what it always does.
func (a *app) snippetKey(it *tabItem, ev *tcell.EventKey) bool {
	s := a.snippet
	if s == nil || s.it != it || it.ed == nil {
		return false
	}
	step := 0
	switch ev.Key() {
	case tcell.KeyTab:
		step = 1
	case tcell.KeyBacktab:
		step = -1
	case tcell.KeyEsc:
		a.snippet = nil
		return false
	default:
		return false
	}
	if !s.sync() {
		a.snippet = nil
		return false
	}
	s.i = max(0, s.i+step)
	s.show()
	if s.i == len(s.stops)-1 {
		a.snippet = nil
	}
	return true
}

// expandSnippet turns LSP snippet syntax into plain text, and says where each placeholder is
// written, in the order Tab reaches them: by number, then $0, which is the end if it isn't given. A
// repeated $1 repeats its text.
func expandSnippet(s string) (text string, stops []tabStop) {
	var b strings.Builder
	values := map[int]string{}
	spans := map[int][][2]int{}
	var walk func(i int, inBrace bool) int
	walk = func(i int, inBrace bool) int {
		for i < len(s) {
			ch := s[i]
			switch {
			case ch == '\\' && i+1 < len(s) && strings.IndexByte(`$}\`, s[i+1]) >= 0:
				b.WriteByte(s[i+1])
				i += 2
			case ch == '}' && inBrace:
				return i + 1
			case ch == '$' && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9':
				j := i + 1
				for j < len(s) && s[j] >= '0' && s[j] <= '9' {
					j++
				}
				n, _ := strconv.Atoi(s[i+1 : j])
				from := b.Len()
				b.WriteString(values[n])
				spans[n] = append(spans[n], [2]int{from, b.Len()})
				i = j
			case ch == '$' && i+1 < len(s) && s[i+1] == '{':
				j := i + 2
				for j < len(s) && (s[j] == '_' || s[j] >= '0' && s[j] <= '9' || unicode.IsLetter(rune(s[j]))) {
					j++
				}
				n, err := strconv.Atoi(s[i+2 : j])
				if err != nil {
					n = -1 // A variable such as ${TM_FILENAME}: only its default is kept.
				}
				from := b.Len()
				switch {
				case j >= len(s):
					i = j
				case s[j] == ':':
					i = walk(j+1, true)
				case s[j] == '|': // A choice: the first one.
					k := strings.IndexAny(s[j+1:], ",|")
					if k < 0 {
						return len(s)
					}
					b.WriteString(s[j+1 : j+1+k])
					if close := strings.Index(s[j+1:], "|}"); close >= 0 {
						i = j + 1 + close + 2
					} else {
						i = len(s)
					}
				default: // '}', or something unexpected, skipped.
					i = j + 1
				}
				if n >= 0 {
					if _, ok := values[n]; !ok {
						values[n] = b.String()[from:]
					}
					spans[n] = append(spans[n], [2]int{from, b.Len()})
				}
			default:
				b.WriteByte(ch)
				i++
			}
		}
		return i
	}
	walk(0, false)
	out := b.String()
	for n, sp := range spans {
		if n > 0 {
			stops = append(stops, tabStop{n, sp})
		}
	}
	slices.SortFunc(stops, func(x, y tabStop) int { return x.n - y.n })
	end := [][2]int{{len(out), len(out)}}
	if sp, ok := spans[0]; ok {
		end = sp[:1]
	}
	return out, append(stops, tabStop{0, end})
}

// drawCompletion draws the list under the cursor, or over it near the bottom, with the chosen
// item's documentation beside it.
func (a *app) drawCompletion(w, h int) {
	c := a.complete
	if c == nil || len(c.shown) == 0 || !a.caretOn || c.it != a.tab() || !a.tabFocused || !a.overlayFree() {
		return
	}
	rows := min(completionRows, len(c.shown))
	if c.sel < c.top {
		c.top = c.sel
	} else if c.sel >= c.top+rows {
		c.top = c.sel - rows + 1
	}
	labelW, detailW := 0, 0
	for _, x := range c.shown[c.top : c.top+rows] {
		labelW = max(labelW, runewidth.StringWidth(x.Label))
		detailW = max(detailW, runewidth.StringWidth(c.item(x).Detail))
	}
	bw := min(labelW+min(detailW, 30)+8, 80, w)
	bh := rows + 2
	e := c.it.ed
	cur := e.CursorOffset()
	typed := runewidth.StringWidth(string(e.File.Slice(c.start, cur)))
	x0 := max(0, min(a.caretX-typed-3, w-bw)) // The labels line up with the word.
	y0 := a.caretY + 1
	if y0+bh > h-1 {
		y0 = max(0, a.caretY-bh)
	}
	a.frame(rect{x0, y0, bw, bh}, a.th.border)
	maxX := x0 + bw - 1
	a.hits = append(a.hits, hit{area: rect{x0, y0, bw, bh}, wheel: func(delta int) {
		c.sel = max(0, min(len(c.shown)-1, c.sel+delta))
		a.resolveSelected()
	}})
	for row := range rows {
		i := c.top + row
		x, y := c.item(c.shown[i]), y0+1+row
		style, detail := a.th.primary, a.th.muted
		match := a.th.accent.Bold(true)
		if i == c.sel {
			style, detail, match = a.th.active, a.th.active, a.th.active.Bold(true)
			for cx := x0 + 1; cx < maxX; cx++ {
				a.screen.SetContent(cx, y, ' ', nil, a.th.active)
			}
		}
		icon, colour := kindIcon(x.Kind, x.Snippet)
		iconStyle := a.th.icon[colour]
		if i == c.sel {
			iconStyle = a.th.active
		}
		a.put(x0+2, y, maxX, icon, iconStyle)
		from := c.start
		if x.from >= 0 {
			from = x.from
		}
		var hot []int
		if from <= cur {
			_, hot, _ = fuzzy(string(e.File.Slice(from, cur)), x.Label, true)
		}
		lx := x0 + 4
		for k, r := range []rune(x.Label) {
			st := style
			if slices.Contains(hot, k) {
				st = match
			}
			lx = a.put(lx, y, maxX, string(r), st)
		}
		if x.Detail != "" && detailW > 0 {
			from := max(x0+labelW+6, lx+2)
			d := runewidth.Truncate(detailLine(x.Detail), maxX-1-from, "…")
			a.put(max(from, maxX-1-runewidth.StringWidth(d)), y, maxX-1, d, detail)
		}
		a.hits = append(a.hits, hit{area: rect{x0 + 1, y, bw - 2, 1}, click: func(int, int, tcell.ModMask) {
			a.complete, c.sel = c, i // The press closed the list, as any press does.
			a.acceptCompletion()
		}})
	}
	a.drawCompletionDocs(c, x0, y0, bw, bh, w, h)
}

// drawCompletionDocs draws the chosen item's signature and documentation beside the list, on
// whichever side has more room, if either has enough.
func (a *app) drawCompletionDocs(c *completion, x0, y0, bw, bh, w, h int) {
	x := c.item(c.shown[c.sel])
	if x.Doc == "" && (x.Detail == "" || x.Detail == detailLine(x.Detail) && runewidth.StringWidth(x.Detail) <= 30) {
		return
	}
	right, left := w-(x0+bw), x0
	dw := min(60, max(right, left))
	if dw < 24 {
		return
	}
	dx := x0 + bw
	if right < left {
		dx = x0 - dw
	}
	width := dw - 2 - chatGutter - 1 // Inside the frame, after the gutter, short of the edge.
	if key := x.key() + "\x00" + x.Detail + "\x00" + x.Doc + "\x00" + strconv.Itoa(width); key != c.docKey {
		c.docKey, c.docLines = key, nil
		if x.Detail != "" {
			for _, line := range strings.Split(x.Detail, "\n") {
				var s styled
				s.add(line, a.th.accent)
				for _, l := range wrapStyled(s, width) {
					c.docLines = append(c.docLines, chatLine{text: string(l.text), styles: l.styles})
				}
			}
		}
		if x.Doc != "" {
			if c.docLines != nil {
				c.docLines = append(c.docLines, chatLine{})
			}
			c.docLines = append(c.docLines, a.markdown(&chatItem{text: x.Doc}, width)...)
		}
		for i := range c.docLines {
			c.docLines[i].mark = "" // A chat's mark for the start of an answer.
		}
	}
	dh := min(len(c.docLines)+2, max(bh, 14), h-1-y0)
	if dh < 3 {
		return
	}
	a.frame(rect{dx, y0, dw, dh}, a.th.border)
	a.drawChatLines(c.docLines, rect{dx + 1, y0 + 1, dw - 2, dh - 2}, 0)
}

func detailLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// kindIcon is a suggestion's kind as a symbol most fonts have, and its colour, after VS Code's:
// functions purple, variables and fields blue, types orange.
func kindIcon(kind int, snippet bool) (icon, colour string) {
	if snippet && kind == 0 {
		return "✂", "muted"
	}
	switch kind {
	case 1: // Text
		return "≡", "muted"
	case 2, 3: // Method, Function
		return "ƒ", "purple"
	case 4: // Constructor
		return "ƒ", "yellow"
	case 5, 10: // Field, Property
		return "◇", "blue"
	case 6, 12: // Variable, Value
		return "◆", "blue"
	case 7, 22: // Class, Struct
		return "■", "orange"
	case 8: // Interface
		return "□", "blue"
	case 9: // Module
		return "▣", "cyan"
	case 11: // Unit
		return "#", "muted"
	case 13: // Enum
		return "■", "yellow"
	case 14: // Keyword
		return "▪", "muted"
	case 15: // Snippet
		return "✂", "muted"
	case 16: // Color
		return "●", "red"
	case 17: // File
		return "▤", "muted"
	case 18: // Reference
		return "↗", "muted"
	case 19: // Folder
		return "▸", "blue"
	case 20: // EnumMember
		return "◆", "yellow"
	case 21: // Constant
		return "π", "blue"
	case 23: // Event
		return "↯", "yellow"
	case 24: // Operator
		return "±", "muted"
	case 25: // TypeParameter
		return "τ", "blue"
	}
	return "·", "muted"
}

// snippetFamily groups the language IDs that share snippets.
func snippetFamily(languageID string) string {
	switch languageID {
	case "typescript", "typescriptreact", "javascript", "javascriptreact":
		return "js"
	case "c", "cpp":
		return "c"
	case "css", "scss", "less":
		return "css"
	}
	return languageID
}

// snippets are the structures offered by keyword, as VS Code does. \t is one indent level.
type snippet struct{ label, detail, text string }

var snippets = map[string][]snippet{
	"go": {
		{"for", "for loop", "for ${1:i} := 0; $1 < ${2:n}; $1++ {\n\t$0\n}"},
		{"forr", "for range", "for ${1:_}, ${2:v} := range ${3:items} {\n\t$0\n}"},
		{"if", "if statement", "if ${1:cond} {\n\t$0\n}"},
		{"iferr", "if err != nil", "if err != nil {\n\treturn ${1:err}\n}"},
		{"func", "function", "func ${1:name}(${2}) ${3}{\n\t$0\n}"},
		{"switch", "switch statement", "switch ${1:x} {\ncase ${2:v}:\n\t$0\n}"},
		{"struct", "struct type", "type ${1:Name} struct {\n\t$0\n}"},
		{"main", "main function", "func main() {\n\t$0\n}"},
	},
	"python": {
		{"for", "for loop", "for ${1:item} in ${2:items}:\n\t${0:pass}"},
		{"forr", "for range", "for ${1:i} in range(${2:n}):\n\t${0:pass}"},
		{"if", "if statement", "if ${1:cond}:\n\t${0:pass}"},
		{"while", "while loop", "while ${1:cond}:\n\t${0:pass}"},
		{"def", "function", "def ${1:name}(${2}):\n\t${0:pass}"},
		{"class", "class", "class ${1:Name}:\n\tdef __init__(self${2}):\n\t\t${0:pass}"},
		{"try", "try/except", "try:\n\t${1:pass}\nexcept ${2:Exception} as ${3:e}:\n\t${0:raise}"},
		{"with", "with statement", "with ${1:expr} as ${2:name}:\n\t${0:pass}"},
		{"main", "if __name__ == \"__main__\"", "if __name__ == \"__main__\":\n\t${0:main()}"},
	},
	"js": {
		{"for", "for loop", "for (let ${1:i} = 0; $1 < ${2:n}; $1++) {\n\t$0\n}"},
		{"forof", "for...of", "for (const ${1:item} of ${2:items}) {\n\t$0\n}"},
		{"forin", "for...in", "for (const ${1:key} in ${2:object}) {\n\t$0\n}"},
		{"if", "if statement", "if (${1:cond}) {\n\t$0\n}"},
		{"function", "function", "function ${1:name}(${2}) {\n\t$0\n}"},
		{"arrow", "arrow function", "const ${1:name} = (${2}) => {\n\t$0\n};"},
		{"class", "class", "class ${1:Name} {\n\tconstructor(${2}) {\n\t\t$0\n\t}\n}"},
		{"switch", "switch statement", "switch (${1:x}) {\n\tcase ${2:v}:\n\t\t$0\n\t\tbreak;\n}"},
		{"try", "try/catch", "try {\n\t$1\n} catch (${2:err}) {\n\t$0\n}"},
		{"import", "import", "import { $2 } from \"${1:module}\";"},
		{"log", "console.log", "console.log($0);"},
		{"useState", "React state hook", "const [${1:value}, set${2:Value}] = useState(${3});"},
		{"useEffect", "React effect hook", "useEffect(() => {\n\t$0\n}, [${1}]);"},
	},
	"c": {
		{"for", "for loop", "for (${1:int} ${2:i} = 0; $2 < ${3:n}; $2++) {\n\t$0\n}"},
		{"if", "if statement", "if (${1:cond}) {\n\t$0\n}"},
		{"while", "while loop", "while (${1:cond}) {\n\t$0\n}"},
		{"switch", "switch statement", "switch (${1:x}) {\ncase ${2:v}:\n\t$0\n\tbreak;\n}"},
		{"struct", "struct", "struct ${1:name} {\n\t$0\n};"},
		{"main", "main function", "int main(int argc, char *argv[]) {\n\t$0\n\treturn 0;\n}"},
		{"inc", "#include", "#include <${1:stdio.h}>"},
		{"printf", "printf", "printf(\"${1:%s}\\n\"${2});"},
	},
	"html": {
		{"html5", "HTML page", "<!DOCTYPE html>\n<html lang=\"${1:en}\">\n<head>\n\t<meta charset=\"UTF-8\">\n\t<meta name=\"viewport\" content=\"width=device-width, initial-scale=1.0\">\n\t<title>${2:Document}</title>\n</head>\n<body>\n\t$0\n</body>\n</html>"},
		{"link", "stylesheet", "<link rel=\"stylesheet\" href=\"${1:style.css}\">"},
		{"script", "script", "<script src=\"${1:main.js}\"></script>"},
		{"div", "div", "<div class=\"$1\">$0</div>"},
		{"a", "link", "<a href=\"$1\">$0</a>"},
		{"img", "image", "<img src=\"$1\" alt=\"$2\">"},
	},
	"css": {
		{"media", "media query", "@media (${1:max-width: 600px}) {\n\t$0\n}"},
		{"flex", "flex centre", "display: flex;\njustify-content: ${1:center};\nalign-items: ${2:center};"},
		{"grid", "grid", "display: grid;\ngrid-template-columns: ${1:repeat(3, 1fr)};\ngap: ${2:1rem};"},
		{"keyframes", "keyframes", "@keyframes ${1:name} {\n\tfrom { $2 }\n\tto { $0 }\n}"},
	},
	"shellscript": {
		{"if", "if statement", "if [ ${1:cond} ]; then\n\t$0\nfi"},
		{"for", "for loop", "for ${1:item} in ${2:items}; do\n\t$0\ndone"},
		{"while", "while loop", "while ${1:cond}; do\n\t$0\ndone"},
		{"case", "case statement", "case \"\\$${1:x}\" in\n\t${2:pattern})\n\t\t$0\n\t\t;;\nesac"},
		{"func", "function", "${1:name}() {\n\t$0\n}"},
		{"shebang", "#!/usr/bin/env bash", "#!/usr/bin/env bash\nset -euo pipefail\n\n$0"},
	},
	"rust": {
		{"for", "for loop", "for ${1:item} in ${2:items} {\n\t$0\n}"},
		{"if", "if statement", "if ${1:cond} {\n\t$0\n}"},
		{"iflet", "if let", "if let ${1:Some(x)} = ${2:value} {\n\t$0\n}"},
		{"while", "while loop", "while ${1:cond} {\n\t$0\n}"},
		{"loop", "loop", "loop {\n\t$0\n}"},
		{"fn", "function", "fn ${1:name}(${2}) {\n\t$0\n}"},
		{"match", "match", "match ${1:value} {\n\t${2:_} => $0,\n}"},
		{"struct", "struct", "struct ${1:Name} {\n\t$0\n}"},
		{"impl", "impl block", "impl ${1:Name} {\n\t$0\n}"},
		{"test", "test function", "#[test]\nfn ${1:name}() {\n\t$0\n}"},
	},
	"java": {
		{"for", "for loop", "for (int ${1:i} = 0; $1 < ${2:n}; $1++) {\n\t$0\n}"},
		{"foreach", "for each", "for (${1:var} ${2:item} : ${3:items}) {\n\t$0\n}"},
		{"if", "if statement", "if (${1:cond}) {\n\t$0\n}"},
		{"while", "while loop", "while (${1:cond}) {\n\t$0\n}"},
		{"try", "try/catch", "try {\n\t$1\n} catch (${2:Exception} ${3:e}) {\n\t$0\n}"},
		{"class", "class", "public class ${1:Name} {\n\t$0\n}"},
		{"main", "main method", "public static void main(String[] args) {\n\t$0\n}"},
		{"sout", "System.out.println", "System.out.println($0);"},
	},
	"csharp": {
		{"for", "for loop", "for (int ${1:i} = 0; $1 < ${2:n}; $1++)\n{\n\t$0\n}"},
		{"foreach", "foreach loop", "foreach (var ${1:item} in ${2:items})\n{\n\t$0\n}"},
		{"if", "if statement", "if (${1:cond})\n{\n\t$0\n}"},
		{"while", "while loop", "while (${1:cond})\n{\n\t$0\n}"},
		{"try", "try/catch", "try\n{\n\t$1\n}\ncatch (${2:Exception} ${3:e})\n{\n\t$0\n}"},
		{"class", "class", "public class ${1:Name}\n{\n\t$0\n}"},
		{"prop", "property", "public ${1:int} ${2:Name} { get; set; }"},
		{"cw", "Console.WriteLine", "Console.WriteLine($0);"},
	},
	"php": {
		{"for", "for loop", "for (\\$${1:i} = 0; \\$$1 < ${2:n}; \\$$1++) {\n\t$0\n}"},
		{"foreach", "foreach loop", "foreach (\\$${1:items} as \\$${2:item}) {\n\t$0\n}"},
		{"if", "if statement", "if (${1:cond}) {\n\t$0\n}"},
		{"function", "function", "function ${1:name}(${2}) {\n\t$0\n}"},
		{"class", "class", "class ${1:Name}\n{\n\t$0\n}"},
		{"try", "try/catch", "try {\n\t$1\n} catch (${2:Exception} \\$${3:e}) {\n\t$0\n}"},
	},
	"ruby": {
		{"def", "method", "def ${1:name}${2}\n\t$0\nend"},
		{"class", "class", "class ${1:Name}\n\t$0\nend"},
		{"module", "module", "module ${1:Name}\n\t$0\nend"},
		{"if", "if statement", "if ${1:cond}\n\t$0\nend"},
		{"each", "each block", "${1:items}.each do |${2:item}|\n\t$0\nend"},
		{"begin", "begin/rescue", "begin\n\t$1\nrescue ${2:StandardError} => ${3:e}\n\t$0\nend"},
	},
	"lua": {
		{"for", "numeric for", "for ${1:i} = ${2:1}, ${3:n} do\n\t$0\nend"},
		{"forp", "for pairs", "for ${1:k}, ${2:v} in pairs(${3:t}) do\n\t$0\nend"},
		{"fori", "for ipairs", "for ${1:i}, ${2:v} in ipairs(${3:t}) do\n\t$0\nend"},
		{"if", "if statement", "if ${1:cond} then\n\t$0\nend"},
		{"function", "function", "function ${1:name}(${2})\n\t$0\nend"},
		{"local", "local function", "local function ${1:name}(${2})\n\t$0\nend"},
	},
}

package app

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/Juan17la/lazycode/internal/editor"
	"github.com/Juan17la/lazycode/internal/syntax"
	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

// How an agent's answer reads in a chat: prose in the text colour, **bold** and *italics* as they
// are, `code` and commands on code's shade in their own colour, lists with bullets and a hanging
// indent, quotes behind a bar, tables lined up, and fenced code as a block with its language over it.
// Each kind keeps a colour too, so it still reads where bold, italics or shades don't show.

// styled is text with a style for each of its runes.
type styled struct {
	text   []rune
	styles []tcell.Style
}

func (s *styled) add(text string, style tcell.Style) {
	for _, r := range text {
		s.text = append(s.text, r)
		s.styles = append(s.styles, style)
	}
}

func (s *styled) width() int { return runewidth.StringWidth(string(s.text)) }

// mdStyles are the inline kinds' styles, worked out from the theme.
type mdStyles struct {
	text, bold, italic, both, strike, code, link tcell.Style
	shaded                                       bool // Code has its shade, so a space each side sets it apart.
}

func (a *app) mdStyles(base tcell.Style) mdStyles {
	plain := a.cfg.UI.TextStyle == "plain"
	s := mdStyles{text: base, bold: base.Bold(true), italic: base.Italic(true), both: base.Bold(true).Italic(true),
		strike: base.StrikeThrough(true), link: a.th.icon["blue"].Underline(true)}
	if plain { // Without bold and italics, colour says it.
		s.bold, s.italic, s.both = a.th.icon["yellow"], a.th.icon["cyan"], a.th.icon["yellow"]
	}
	s.code = a.th.icon["orange"]
	if !a.lowColour() {
		s.code, s.shaded = s.code.Background(a.th.code), true
	}
	return s
}

// inline parses a line's inline markdown: `code`, **bold**, __bold__, *italic*, _italic_,
// ***both***, ~~struck~~ and [links](url), which show their text.
func inline(line string, st mdStyles) styled {
	var out styled
	rs := []rune(line)
	bold, italic, strike := false, false, false
	cur := func() tcell.Style {
		switch {
		case bold && italic:
			return st.both
		case bold:
			return st.bold
		case italic:
			return st.italic
		case strike:
			return st.strike
		}
		return st.text
	}
	// closes reports whether marker comes again later on the line, so a lone * or _ stays as it is.
	closes := func(from int, marker string) bool {
		return strings.Contains(string(rs[min(from, len(rs)):]), marker)
	}
	word := func(i int) bool { return i >= 0 && i < len(rs) && (unicode.IsLetter(rs[i]) || unicode.IsDigit(rs[i])) }
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		rest := string(rs[i:])
		switch {
		case r == '\\' && i+1 < len(rs) && strings.ContainsRune("\\`*_~[]()#>-|", rs[i+1]):
			out.add(string(rs[i+1]), cur())
			i++
		case r == '`':
			n := 1
			for i+n < len(rs) && rs[i+n] == '`' {
				n++
			}
			fence := strings.Repeat("`", n)
			end := strings.Index(string(rs[i+n:]), fence)
			if end < 0 {
				out.add(fence, cur())
				i += n - 1
				continue
			}
			body := []rune(string(rs[i+n:])[:end])
			code := strings.TrimSpace(string(body))
			out.add(either(st.shaded, " "+code+" ", code), st.code)
			i += n + len(body) + n - 1
		case strings.HasPrefix(rest, "***") && (bold && italic || closes(i+3, "***")):
			bold, italic = !(bold && italic), !(bold && italic)
			i += 2
		case (strings.HasPrefix(rest, "**") || strings.HasPrefix(rest, "__")) && (bold || closes(i+2, rest[:2])):
			if r == '_' && !bold && word(i-1) {
				out.add("__", cur())
				i++
				continue
			}
			bold = !bold
			i++
		case strings.HasPrefix(rest, "~~") && (strike || closes(i+2, "~~")):
			strike = !strike
			i++
		case (r == '*' || r == '_') && (italic || closes(i+1, string(r))):
			// An opening one comes before a word, and an underscore inside a word (snake_case) is a letter.
			if !italic && (i+1 >= len(rs) || rs[i+1] == ' ' || r == '_' && word(i-1)) {
				out.add(string(r), cur())
				continue
			}
			if italic && r == '_' && word(i+1) {
				out.add(string(r), cur())
				continue
			}
			italic = !italic
		case r == '[':
			// [label](url): find runs over runes, so the indices stay rune indices.
			find := func(from int, sub string) int {
				for j := from; j+len([]rune(sub)) <= len(rs); j++ {
					if string(rs[j:j+len([]rune(sub))]) == sub {
						return j
					}
				}
				return -1
			}
			mid := find(i+1, "](")
			end := -1
			if mid >= 0 {
				end = find(mid+2, ")")
			}
			if end < 0 {
				out.add("[", cur())
				continue
			}
			text := string(rs[i+1 : mid])
			if text == "" {
				text = string(rs[mid+2 : end])
			}
			out.add(text, st.link)
			i = end
		default:
			out.add(string(r), cur())
		}
	}
	return out
}

// wrapStyled wraps s into lines of width columns, at spaces where it can.
func wrapStyled(s styled, width int) []styled {
	width = max(1, width)
	var lines []styled
	var line styled
	used, space := 0, -1
	for i, r := range s.text {
		w := runewidth.RuneWidth(r)
		if used+w > width && len(line.text) > 0 {
			if r == ' ' { // The break falls on a space: it goes, and the line ends there.
				lines = append(lines, line)
				line, used, space = styled{}, 0, -1
				continue
			}
			var rest styled
			if space >= 0 {
				rest = styled{append([]rune{}, line.text[space+1:]...), append([]tcell.Style{}, line.styles[space+1:]...)}
				line = styled{line.text[:space], line.styles[:space]}
			}
			lines = append(lines, line)
			line, used, space = rest, rest.width(), -1
			if len(line.text) == 0 && r == ' ' {
				continue
			}
		}
		if r == ' ' {
			space = len(line.text)
		}
		line.text = append(line.text, r)
		line.styles = append(line.styles, s.styles[i])
		used += w
	}
	return append(lines, line)
}

// mdLines lays out a line of prose at width, the first line after lead and the rest after as many
// spaces, so a list item's words line up under its first word.
func (a *app) mdLines(lead styled, text string, st mdStyles, width int) []chatLine {
	pad := lead.width()
	var out []chatLine
	for i, part := range wrapStyled(inline(text, st), width-pad) {
		var l styled
		if i == 0 {
			l = styled{append([]rune{}, lead.text...), append([]tcell.Style{}, lead.styles...)}
		} else {
			l.add(strings.Repeat(" ", pad), st.text)
		}
		l.text, l.styles = append(l.text, part.text...), append(l.styles, part.styles...)
		out = append(out, chatLine{text: string(l.text), styles: l.styles, style: st.text})
	}
	return out
}

// listItem reports whether a line is a list item: how far it's indented, its marker as drawn, and
// what follows it.
func listItem(line string) (depth int, marker, rest string, ok bool) {
	trimmed := strings.TrimLeft(line, " \t")
	depth = (len(line) - len(trimmed)) / 2
	for _, b := range []string{"- ", "* ", "+ "} {
		if body, found := strings.CutPrefix(trimmed, b); found {
			switch {
			case strings.HasPrefix(body, "[ ] "):
				return depth, "☐ ", body[4:], true
			case strings.HasPrefix(body, "[x] "), strings.HasPrefix(body, "[X] "):
				return depth, "☑ ", body[4:], true
			}
			return depth, []string{"• ", "◦ ", "▪ "}[depth%3], body, true
		}
	}
	n := 0
	for n < len(trimmed) && trimmed[n] >= '0' && trimmed[n] <= '9' {
		n++
	}
	if n > 0 && n < 4 && len(trimmed) > n+1 && (trimmed[n] == '.' || trimmed[n] == ')') && trimmed[n+1] == ' ' {
		return depth, trimmed[:n+1] + " ", trimmed[n+2:], true
	}
	return 0, "", "", false
}

// rule reports whether a line is a horizontal rule: ---, *** or ___.
func rule(trimmed string) bool {
	s := strings.ReplaceAll(trimmed, " ", "")
	return len(s) >= 3 && (strings.Trim(s, "-") == "" || strings.Trim(s, "*") == "" || strings.Trim(s, "_") == "")
}

// tableCells are a table row's cells, or nil if the line isn't one.
func tableCells(trimmed string) []string {
	if !strings.HasPrefix(trimmed, "|") || len(trimmed) < 2 {
		return nil
	}
	cells := strings.Split(strings.Trim(trimmed, "|"), "|")
	for i := range cells {
		cells[i] = strings.TrimSpace(cells[i])
	}
	return cells
}

// tableDivider reports whether a table row is the line under its header: |---|:---:|.
func tableDivider(cells []string) bool {
	for _, c := range cells {
		if strings.Trim(c, "-: ") != "" || !strings.Contains(c, "-") {
			return false
		}
	}
	return len(cells) > 0
}

// table lines up a table's rows in columns, its header in bold, if it fits in width. It doesn't
// fit, and returns nil, when its columns are wider than the chat.
func (a *app) table(rows [][]string, st mdStyles, width int) []chatLine {
	cols := 0
	for _, r := range rows {
		cols = max(cols, len(r))
	}
	cells := make([][]styled, len(rows))
	widths := make([]int, cols)
	head := st
	head.text = st.bold
	for i, r := range rows {
		for j := 0; j < cols; j++ {
			text := ""
			if j < len(r) {
				text = r[j]
			}
			s := inline(text, pick(i == 0, head, st))
			cells[i] = append(cells[i], s)
			widths[j] = max(widths[j], s.width())
		}
	}
	total := 3*(cols-1) + 2
	for _, w := range widths {
		total += w
	}
	if total > width {
		return nil
	}
	sep := a.th.muted
	var out []chatLine
	for i, r := range cells {
		var l styled
		l.add(" ", st.text)
		for j, c := range r {
			if j > 0 {
				l.add(" │ ", sep)
			}
			l.text, l.styles = append(l.text, c.text...), append(l.styles, c.styles...)
			l.add(strings.Repeat(" ", widths[j]-c.width()), st.text)
		}
		out = append(out, chatLine{text: string(l.text), styles: l.styles, style: st.text})
		if i == 0 {
			parts := make([]string, cols)
			for j, w := range widths {
				parts[j] = strings.Repeat("─", w)
			}
			out = append(out, chatLine{text: " " + strings.Join(parts, "─┼─"), style: sep})
		}
	}
	return out
}

// highlight works out the classes of an answer's fenced code, once, by each block's language.
func highlight(it *chatItem, lines []string) {
	it.code = make([][]syntax.Class, len(lines))
	for i := 0; i < len(lines); i++ {
		lang, ok := strings.CutPrefix(strings.TrimSpace(lines[i]), "```")
		if !ok {
			continue
		}
		end := i + 1
		for end < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[end]), "```") {
			end++
		}
		lang = codeLang(lang)
		if l := syntax.ForPath("x." + lang); l != nil && lang != "" {
			if hl, err := syntax.NewHighlighter(l); err == nil {
				spans, _ := hl.Update([]byte(strings.Join(lines[i+1:end], "\n")))
				hl.Close()
				cur := syntax.NewCursor(spans)
				offset := 0
				for j := i + 1; j < end; j++ {
					var classes []syntax.Class
					for _, r := range lines[j] {
						classes = append(classes, cur.At(offset))
						offset += len(string(r))
					}
					offset++ // The line break.
					it.code[j] = classes
				}
			}
		}
		i = end
	}
}

// codeLang is a fence's language as a file extension: ```python is .py's.
func codeLang(lang string) string {
	lang, _, _ = strings.Cut(strings.TrimSpace(lang), " ")
	switch strings.ToLower(lang) {
	case "python":
		return "py"
	case "javascript", "node":
		return "js"
	case "typescript":
		return "ts"
	case "golang":
		return "go"
	case "rust":
		return "rs"
	case "ruby":
		return "rb"
	case "shell", "bash", "zsh", "console", "shellscript", "sh":
		return "sh"
	case "markdown":
		return "md"
	case "yml":
		return "yaml"
	}
	return strings.ToLower(lang)
}

// shellLang reports whether a fence's language is a shell's, whose lines are commands.
func shellLang(lang string) bool {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "sh", "bash", "zsh", "shell", "console", "shellscript", "fish", "powershell", "ps1", "cmd", "bat":
		return true
	}
	return false
}

// markdown draws an answer as markdown: see the top of this file.
func (a *app) markdown(it *chatItem, width int) []chatLine {
	lines := strings.Split(it.text, "\n")
	if it.code == nil || len(it.code) != len(lines) {
		highlight(it, lines)
	}
	st := a.mdStyles(a.th.primary)
	quote := a.mdStyles(a.th.muted.Italic(!(a.cfg.UI.TextStyle == "plain")))
	var out []chatLine
	inCode, shell := false, false
	first := true
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		at := len(out)
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "```"): // The fence becomes the block's top, with its language, and its bottom.
			inCode = !inCode
			label := ""
			if inCode {
				lang := strings.TrimSpace(strings.TrimPrefix(trimmed, "```"))
				shell = shellLang(lang)
				label = " " + either(lang == "", "code", lang) + either(shell, " · commands", "")
			}
			out = append(out, chatLine{text: label, style: a.th.muted.Bold(true), fill: a.th.code, inset: true})
		case inCode:
			l := chatLine{text: " " + line, style: a.th.primary, fill: a.th.code, inset: true}
			if shell && trimmed != "" && !strings.HasPrefix(trimmed, "#") {
				l.text = " $ " + line
				l.styles = append([]tcell.Style{a.th.primary, a.th.icon["green"].Bold(true), a.th.primary}, make([]tcell.Style, len([]rune(line)))...)
				for j := range []rune(line) {
					l.styles[3+j] = a.th.primary
					if j < len(it.code[i]) && it.code[i][j] != syntax.None {
						l.styles[3+j] = a.cellStyle(editor.Cell{}, it.code[i][j])
					}
				}
			} else if it.code[i] != nil {
				l.classes = append([]syntax.Class{syntax.None}, it.code[i]...)
			}
			out = append(out, l)
		case trimmed == "":
			out = append(out, chatLine{})
		case strings.HasPrefix(trimmed, "#") && strings.TrimLeft(trimmed, "#") != "" && strings.HasPrefix(strings.TrimLeft(trimmed, "#"), " "):
			level := len(trimmed) - len(strings.TrimLeft(trimmed, "#"))
			text := strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
			hs := st
			switch level {
			case 1:
				hs.text = a.th.accent.Bold(true).Underline(true)
			case 2:
				hs.text = a.th.accent.Bold(true)
			default:
				hs.text = a.th.primary.Bold(true)
			}
			hs.bold, hs.italic = hs.text, hs.text.Italic(true)
			if level == 1 && at > 0 && out[at-1].text != "" { // Room above a title.
				out = append(out, chatLine{})
				at++
			}
			out = append(out, a.mdLines(styled{}, text, hs, width)...)
		case rule(trimmed) && !strings.HasPrefix(trimmed, "* ") && !strings.HasPrefix(trimmed, "- "):
			out = append(out, chatLine{text: strings.Repeat("─", width), style: a.th.muted})
		case strings.HasPrefix(trimmed, ">"):
			var lead styled
			lead.add("▎ ", a.th.accent)
			out = append(out, a.mdLines(lead, strings.TrimSpace(strings.TrimLeft(trimmed, ">")), quote, width)...)
		case tableCells(trimmed) != nil:
			var rows [][]string
			end := i
			for ; end < len(lines); end++ {
				cells := tableCells(strings.TrimSpace(lines[end]))
				if cells == nil {
					break
				}
				if !tableDivider(cells) {
					rows = append(rows, cells)
				}
			}
			if t := a.table(rows, st, width); t != nil {
				out = append(out, t...)
				i = end - 1
				break
			}
			out = append(out, a.mdLines(styled{}, line, st, width)...)
		default:
			if depth, marker, rest, ok := listItem(line); ok {
				var lead styled
				lead.add(strings.Repeat("  ", depth+1), st.text)
				lead.add(marker, a.th.accent.Bold(true))
				out = append(out, a.mdLines(lead, rest, st, width)...)
				break
			}
			out = append(out, a.mdLines(styled{}, line, st, width)...)
		}
		if first && len(out) > at {
			out[at].mark, out[at].markStyle, first = "●", a.th.accent, false
		}
	}
	return out
}

// toolKind sorts a tool call into what it does, for its colour: running a command, reading,
// changing files, the web, another agent, or anything else.
func toolKind(tool string) string {
	t := strings.ToLower(tool)
	switch {
	case t == "bash" || t == "shell" || t == "exec" || t == "local_shell" || t == "command" || strings.HasSuffix(t, "bashoutput") || t == "run":
		return "command"
	case t == "read" || t == "glob" || t == "grep" || t == "ls" || t == "list" || t == "view" || t == "search" || t == "find":
		return "read"
	case strings.Contains(t, "edit") || t == "write" || t == "patch" || t == "apply_patch" || t == "multiedit" || t == "create":
		return "change"
	case strings.HasPrefix(t, "web") || t == "fetch":
		return "web"
	case t == "task" || t == "agent" || strings.HasPrefix(t, "todo"):
		return "agent"
	}
	return ""
}

// toolLine is a tool call's line: ▸ and what it is, with a command as `$ command`, on code's shade,
// and other tools by name, in their kind's colour, then what they work on.
func (a *app) toolLine(it *chatItem, open bool) chatLine {
	var s styled
	muted := a.th.muted
	s.add(pick(open, "▾ ", "▸ "), muted)
	in := oneLine(it.input)
	kind := toolKind(it.tool)
	code, prompt := a.th.primary, a.th.icon["green"].Bold(true)
	if !a.lowColour() {
		code, prompt = code.Background(a.th.code), prompt.Background(a.th.code)
	}
	switch {
	case it.failed:
		s.add(it.tool, a.th.err.Bold(true))
		if in != "" {
			s.add("  "+in, a.th.err)
		}
	case kind == "command":
		s.add(" $ ", prompt)
		s.add(either(in == "", it.tool, in)+" ", code)
	default:
		colour := map[string]string{"read": "blue", "change": "yellow", "web": "purple", "agent": "cyan"}[kind]
		name := a.th.accent.Bold(true)
		if colour != "" {
			name = a.th.icon[colour].Bold(true)
		}
		s.add(it.tool, name)
		if in != "" {
			s.add("  ", muted)
			s.add(in, pick(kind == "read" || kind == "change", a.th.primary, muted))
		}
	}
	return chatLine{text: string(s.text), styles: s.styles, style: muted}
}

// outputLines are a tool's output, on code's shade under a label: a diff's lines in green and red.
func (a *app) outputLines(it *chatItem) []chatLine {
	lines := strings.Split(strings.TrimRight(it.result, "\n"), "\n")
	diff := false
	for _, l := range lines {
		if strings.HasPrefix(l, "@@") || strings.HasPrefix(l, "diff --git") {
			diff = true
			break
		}
	}
	label := either(it.failed, " error", either(toolKind(it.tool) == "command", " output", " result"))
	out := []chatLine{{text: label, style: pick(it.failed, a.th.err.Bold(true), a.th.muted.Bold(true)), fill: a.th.code, inset: true}}
	for i, line := range lines {
		if i == 20 {
			out = append(out, chatLine{text: fmt.Sprintf(" … %d more lines", len(lines)-20), style: a.th.muted, fill: a.th.code, inset: true})
			break
		}
		style := pick(it.failed, a.th.err, a.th.primary)
		if diff {
			switch {
			case strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "---"), strings.HasPrefix(line, "diff "):
				style = a.th.primary.Bold(true)
			case strings.HasPrefix(line, "@@"):
				style = a.th.icon["cyan"]
			case strings.HasPrefix(line, "+"):
				style = a.th.icon["green"]
			case strings.HasPrefix(line, "-"):
				style = a.th.icon["red"]
			}
		}
		out = append(out, chatLine{text: " " + line, style: style, fill: a.th.code, inset: true})
	}
	return append(out, chatLine{fill: a.th.code, inset: true})
}

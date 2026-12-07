package run

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"
)

const (
	logLines   = 1000 // Kept for each service.
	lineLimit  = 2000 // Bytes of one line.
	controlMax = 4096 // Bytes of a control string, so that one without an end can't swallow the rest.
)

// lineCount orders the lines of every log, so that they can be merged.
var lineCount atomic.Int64

// Line is a line of output, without its colours and any other control characters.
type Line struct {
	Seq  int64 // Its place among every log's lines.
	Text string
}

// Log keeps the last lines that a service printed, as plain text, and where it can be reached.
// It's written by the goroutine that reads the service, and read by the UI's.
type Log struct {
	mu    sync.Mutex
	lines []Line
	cur   []byte
	seq   int64 // cur's, once it has anything.
	home  bool  // A carriage return came: what's next replaces cur, unless it's a line feed.
	alt   bool  // A full-screen program is drawing, which isn't lines.
	state logState
	seqs  []byte // The control sequence being read.
	sure  bool   // url came from a URL, and not from a port.
	url   string
}

type logState byte

const (
	inText logState = iota
	inEsc
	inCSI
	inString
	inStringEsc
)

// Write takes output as it comes: a sequence or a character can end in the next write.
func (l *Log) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, b := range p {
		l.take(b)
	}
	return len(p), nil
}

func (l *Log) take(b byte) {
	if b == 0x18 || b == 0x1a { // Cancels a sequence.
		l.state = inText
		return
	}
	switch l.state {
	case inEsc:
		switch {
		case b == '[':
			l.state, l.seqs = inCSI, l.seqs[:0]
		case strings.IndexByte("]PX^_", b) >= 0:
			l.state, l.seqs = inString, l.seqs[:0]
		case b >= 0x20 && b <= 0x2f: // Something comes before its last byte.
		default:
			l.state = inText
		}
	case inCSI:
		switch {
		case b == 0x1b:
			l.state = inEsc
		case b >= 0x40 && b <= 0x7e:
			l.state = inText
			l.control(string(l.seqs), b)
		case len(l.seqs) < 64:
			l.seqs = append(l.seqs, b)
		default:
			l.state = inText
		}
	case inString:
		l.seqs = append(l.seqs, b)
		switch {
		case b == 0x1b:
			l.state = inStringEsc
		case b == 0x07 || len(l.seqs) > controlMax:
			l.state = inText
		}
	case inStringEsc:
		l.state = inText
		if b != '\\' {
			l.state = inEsc
			l.take(b)
		}
	default:
		l.text(b)
	}
}

func (l *Log) text(b byte) {
	switch {
	case b == 0x1b:
		l.state = inEsc
	case b == '\n':
		l.endLine()
	case b == '\r':
		l.home = true
	case b == '\b':
		_, size := utf8.DecodeLastRune(l.cur)
		l.cur = l.cur[:len(l.cur)-size]
	case b < 0x20 && b != '\t' || b == 0x7f:
	default:
		if l.home {
			l.home, l.cur = false, l.cur[:0]
		}
		if len(l.cur) == 0 {
			l.seq = lineCount.Add(1)
		}
		if len(l.cur) < lineLimit {
			l.cur = append(l.cur, b)
		}
	}
}

// control acts on the control sequences that move between lines: Windows draws with them.
func (l *Log) control(params string, final byte) {
	switch final {
	case 'H', 'f':
		l.endLine()
	case 'C': // Over a space.
		if !l.home && len(l.cur) > 0 {
			l.text(' ')
		}
	case 'h', 'l':
		if params == "?1049" || params == "?1047" || params == "?47" {
			l.alt, l.cur = final == 'h', l.cur[:0]
		}
	}
}

func (l *Log) endLine() {
	text := plain(l.cur)
	l.home, l.cur = false, l.cur[:0]
	if l.alt || text == "" {
		return
	}
	if len(l.lines) >= 2*logLines {
		l.lines = slices.Clone(l.lines[logLines:])
	}
	l.lines = append(l.lines, Line{l.seq, text})
	if l.sure {
		return
	}
	if u, ok := LocalURL(text); ok {
		l.url, l.sure = u, true
	} else if l.url == "" {
		if m := openPort.FindStringSubmatch(text); m != nil {
			l.url = "http://localhost:" + m[1]
		}
	}
}

// plain is a line as text that's safe to show.
func plain(line []byte) string {
	text := strings.Map(func(r rune) rune {
		switch {
		case r == '\t':
			return ' '
		case r == utf8.RuneError || !unicode.IsPrint(r):
			return -1
		}
		return r
	}, string(line))
	return strings.TrimRight(text, " ")
}

// Last returns the last n lines that contain match, whatever its case, the oldest first.
func (l *Log) Last(n int, match string) []Line {
	l.mu.Lock()
	defer l.mu.Unlock()
	match = strings.ToLower(match)
	var out []Line
	keep := func(line Line) {
		if line.Text != "" && len(out) < n && (match == "" || strings.Contains(strings.ToLower(line.Text), match)) {
			out = append(out, line)
		}
	}
	if !l.alt {
		keep(Line{l.seq, plain(l.cur)}) // What's still being written, such as a question.
	}
	for i := len(l.lines) - 1; i >= max(0, len(l.lines)-logLines) && len(out) < n; i-- {
		keep(l.lines[i])
	}
	slices.Reverse(out)
	return out
}

// Empty reports whether nothing has been printed.
func (l *Log) Empty() bool { return len(l.Last(1, "")) == 0 }

// Clear forgets the lines, and not the URL.
func (l *Log) Clear() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines, l.cur = nil, l.cur[:0]
}

// URL is where the service said it can be reached on this machine, or empty.
func (l *Log) URL() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.url
}

var (
	localURL = regexp.MustCompile(`(?i)\bhttps?://(?:localhost|127\.0\.0\.1|0\.0\.0\.0|\[::1?\])(?::\d{1,5})?(?:[/?#][^\s"'<>` + "`" + `]*)?`)
	openPort = regexp.MustCompile(`(?i)\b(?:listening|serving|started|running|ready)\b.*?(?:\bport[ :=]+|(?:localhost|127\.0\.0\.1|0\.0\.0\.0|\[::1?\]|\*|\s):)(\d{2,5})\b`)
)

// LocalURL finds the first URL of this machine in a line.
func LocalURL(text string) (string, bool) {
	found := localURL.FindString(text)
	if found == "" {
		return "", false
	}
	u, err := url.Parse(strings.TrimRight(found, ".,;:!)]}>|"))
	if strings.HasSuffix(found, "]") && err != nil { // All of it was [::1].
		u, err = url.Parse(found)
	}
	if err != nil || !localHost(u) {
		return "", false
	}
	if u.Path == "/" && u.RawQuery == "" && u.Fragment == "" {
		u.Path = ""
	}
	return u.String(), true
}

func localHost(u *url.URL) bool {
	return u != nil && u.User == nil && (u.Scheme == "http" || u.Scheme == "https") &&
		slices.Contains([]string{"localhost", "127.0.0.1", "0.0.0.0", "::1", "::"}, u.Hostname())
}

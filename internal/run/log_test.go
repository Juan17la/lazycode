package run

import (
	"fmt"
	"strings"
	"testing"
)

func logText(l *Log, n int, match string) string {
	var out []string
	for _, line := range l.Last(n, match) {
		out = append(out, line.Text)
	}
	return strings.Join(out, "|")
}

func TestLogIsPlainText(t *testing.T) {
	for in, want := range map[string]string{
		"one\r\ntwo\n":                           "one|two",
		"\x1b[32mgreen\x1b[0m\n":                 "green",
		"a\x1b]0;title\x07b\n":                   "ab",
		"a\x1b]8;;http://x\x1b\\link\n":          "alink",
		"10%\r20%\r30%\n":                        "30%",
		"\n\n  \nx\n":                            "x",
		"\x1b(Bx\n":                              "x",
		"bell\a\b!\n":                            "bel!",
		"\xff\xfebad\n":                          "bad",
		"c1 \xc2\x9b31mx\n":                      "c1 31mx",
		"rtl \u202eevil\n":                       "rtl evil",
		"\x1b[?1049hfull screen\n\x1b[?1049lx\n": "x",
		"one\x1b[2;1Htwo\n":                      "one|two",
		"a\tb\n":                                 "a b",
		"unfinished?":                            "unfinished?",
		"cut \x1b[3\x18short\n":                  "cut short",
		"日本語\n":                                  "日本語",
	} {
		var whole, pieces Log
		whole.Write([]byte(in))
		for _, b := range []byte(in) {
			pieces.Write([]byte{b})
		}
		if got := logText(&whole, 100, ""); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
		if got := logText(&pieces, 100, ""); got != want {
			t.Errorf("%q in pieces: %q, want %q", in, got, want)
		}
	}
}

func TestLogIsBounded(t *testing.T) {
	var l Log
	for i := range 5 * logLines {
		fmt.Fprintf(&l, "line %d\n", i)
	}
	if n := len(l.lines); n > 2*logLines {
		t.Fatalf("%d lines kept", n)
	}
	if got := logText(&l, 2, ""); got != fmt.Sprintf("line %d|line %d", 5*logLines-2, 5*logLines-1) {
		t.Fatalf("got %s", got)
	}
	if got := len(l.Last(1<<30, "")); got != logLines {
		t.Fatalf("%d lines given", got)
	}
	if got := logText(&l, 9, "LINE 4998"); got != "line 4998" {
		t.Fatalf("filtered: %s", got)
	}
	l.Write([]byte(strings.Repeat("x", 1<<20)))
	if len(l.cur) > lineLimit {
		t.Fatalf("a line of %d bytes", len(l.cur))
	}
	l.Clear()
	if !l.Empty() {
		t.Fatal("not cleared")
	}
	l.Write([]byte("\x1b]0;" + strings.Repeat("x", 2*controlMax) + "\nafter\n")) // Without its end.
	if got := logText(&l, 1, ""); got != "after" {
		t.Fatalf("swallowed: %q", got)
	}
}

func TestLogFindsTheURL(t *testing.T) {
	for in, want := range map[string]string{
		"  ➜  Local:   http://localhost:\x1b[1m5173\x1b[22m/\n  ➜  Network: http://192.168.1.4:5173/\n": "http://localhost:5173",
		"Starting development server at http://127.0.0.1:8000/\n":                                       "http://127.0.0.1:8000",
		"on http://0.0.0.0:3000 (Press CTRL+C to quit)\n":                                               "http://0.0.0.0:3000",
		"ready at (https://localhost:8443/app?x=1).\n":                                                  "https://localhost:8443/app?x=1",
		"http://[::1]:4000/\n":                                        "http://[::1]:4000",
		"Listening on :8080\n":                                        "http://localhost:8080",
		"Server started on port 3000\n":                               "http://localhost:3000",
		"Listening on port 1234\nvisit http://localhost:9999/docs\n":  "http://localhost:9999/docs",
		"http://localhost:1\nhttp://localhost:2\n":                    "http://localhost:1",
		"see https://example.com:8080/ and http://10.0.0.1:3000\n":    "",
		"started at 12:30:15\n":                                       "",
		"file:///etc/passwd javascript:alert(1) ftp://localhost:21\n": "",
	} {
		var l Log
		l.Write([]byte(in))
		if got := l.URL(); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestBrowseOnlyOpensThisMachine(t *testing.T) {
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	for _, u := range []string{"https://example.com", "file:///etc/passwd", "javascript:x", "http://localhost@evil.com", "http://user@localhost", "-x", ""} {
		if err := Browse(u); err == nil || !strings.Contains(err.Error(), "this machine") {
			t.Errorf("%q: %v", u, err)
		}
	}
}

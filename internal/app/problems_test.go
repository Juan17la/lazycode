package app

import (
	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestProblemsShowAndF8AndHoverGoThroughThem(t *testing.T) {
	problems := `[{"range":{"start":{"line":2,"character":5},"end":{"line":2,"character":9}},"severity":1,"message":"undefined: main2","source":"compiler"},
		{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":7}},"severity":2,"message":"package comment"}]`
	hover := `{"contents":{"kind":"markdown","value":"` + "```go\\nfunc main()\\n```" + `\nThe entry point."}}`
	log := withFakeGopls(t, fakeLSPConfig{Problems: []byte(problems), Hover: []byte(hover)})
	u, screen := launchStyled(t, map[string]string{"main.go": lspMain})
	u.open("main.go")
	u.key(tcell.KeyF12) // Starts the server, which checks the file.
	u.wait("No definition found.")
	u.key(tcell.KeyRight) // Clears that message, for the status bar.
	u.wait("✖ 1 ⚠ 1")
	u.wait("⚠ package comment") // The problem on the cursor's line, where the hints go.
	screen.waitStyle(u, "main() {", func(st tcell.Style) bool { return st.GetUnderlineStyle() == tcell.UnderlineStyleCurly }, "underlined")
	waitLog(t, log, `"usePlaceholders":true`) // Its settings went with it.

	u.key(tcell.KeyF8)
	u.wait("✖ undefined: main2 (compiler)  (2 of 2)")
	u.key(tcell.KeyF8) // Round to the first.
	u.wait("⚠ package comment  (1 of 2)")
	u.mod(tcell.KeyF8, tcell.ModShift)
	u.wait("(2 of 2)")

	u.alt('i') // The problem here and the docs, together.
	u.wait("The entry point.")
	u.wait("✖ undefined: main2 (compiler)")
	u.key(tcell.KeyRight)
	u.waitGone("The entry point.")

	u.press(" ") // No request goes with a space, so this is the pause after typing.
	waitLog(t, log, "textDocument/didChange")
}

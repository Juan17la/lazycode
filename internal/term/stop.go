package term

import (
	"fmt"
	"strings"
	"time"
)

// termWait is how long a command has to end once it's been told to, after being interrupted.
const termWait = 3 * time.Second

// Stop ends the command and everything it started, and waits for it: interrupting it as Ctrl+C does,
// and after grace by force. It can take a while, so it doesn't run on the UI goroutine. What the
// command prints as it stops still arrives.
func (t *Tab) Stop(grace time.Duration) {
	t.halt.Do(func() {
		t.stopTree(grace)
		t.Close()
	})
}

// Force makes a Stop that's waiting stop waiting. Without one, the next won't wait.
func (t *Tab) Force() { t.hurry.Do(func() { close(t.force) }) }

// Clear empties the screen, down to the line with the cursor, and what's scrolled off it.
func (t *Tab) Clear() {
	t.mu.Lock()
	defer t.mu.Unlock()
	defer survive()
	t.viewBack = 0
	if t.emu.IsAltScreen() { // The program draws it, and would leave it empty.
		return
	}
	if at := t.emu.CursorPosition(); at.Y > 0 {
		fmt.Fprintf(t.emu, "\x1b[H\x1b[%dM\x1b[1;%dH", at.Y, at.X+1) //nolint:errcheck // As in writePiece.
	}
	t.emu.ClearScrollback()
}

// ScrollView moves the view back by lines through what's been kept, or forward if they're negative.
func (t *Tab) ScrollView(lines int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.scroll(lines)
}

// ResizeKeeping is Resize for a terminal whose last lines matter most, such as a log: the emulator
// drops what's below a smaller screen, so what's at the top is scrolled off first, as a terminal does.
func (t *Tab) ResizeKeeping(width, height int) {
	t.scrollOff(height)
	t.Resize(width, height)
}

func (t *Tab) scrollOff(height int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	defer survive()
	at := t.emu.CursorPosition()
	if lines := at.Y - height + 1; lines > 0 && height > 0 && !t.emu.IsAltScreen() {
		fmt.Fprintf(t.emu, "\x1b[%d;1H%s\x1b[%d;%dH", t.emu.Height(), strings.Repeat("\n", lines), height, at.X+1) //nolint:errcheck // As in writePiece.
	}
}

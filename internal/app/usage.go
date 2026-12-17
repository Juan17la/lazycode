package app

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/gdamore/tcell/v2"
)

// usage.json, next to the saved threads, is LazyCode's own usage log. Chats wrote it; the Usage page
// still reads what's there.

func (a *app) usagePath() string {
	if a.sessions.path == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(a.sessions.path), "usage.json")
}

// Drawing.

// count is a number as it reads short: 950, 12.4K, 3.1M.
func count(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 10_000:
		return fmt.Sprintf("%.0fK", float64(n)/1e3)
	case n >= 1000:
		return fmt.Sprintf("%.1fK", float64(n)/1e3)
	}
	return fmt.Sprint(n)
}

func money(v float64) string {
	if v > 0 && v < 0.01 {
		return "<$0.01"
	}
	return fmt.Sprintf("$%.2f", v)
}

// meter draws a bar of cells cells, pct full, and returns where it ends.
func (a *app) meter(x, y, maxX, cells, pct int, style tcell.Style) int {
	full := min(cells, (pct*cells+50)/100)
	x = a.put(x, y, maxX, strings.Repeat("━", full), style)
	return a.put(x, y, maxX, strings.Repeat("─", cells-full), a.th.muted)
}

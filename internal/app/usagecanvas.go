package app

import (
	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

// A canvas is a block of the Usage page drawn off screen, so that the page can put blocks side by
// side and scroll them. Rows grow as they're drawn on.

type vcell struct {
	r  rune // 0 is the second half of a wide character.
	st tcell.Style
}

type canvas struct {
	w    int
	rows [][]vcell
}

func newCanvas(w int) *canvas { return &canvas{w: w} }

func (c *canvas) h() int { return len(c.rows) }

// put draws text at x on row y, cut at the canvas's width, and returns the next column.
func (c *canvas) put(x, y int, text string, st tcell.Style) int {
	for len(c.rows) <= y {
		c.rows = append(c.rows, nil)
	}
	for _, r := range text {
		if r < ' ' {
			r = '?'
		}
		w := runewidth.RuneWidth(r)
		if w == 0 {
			continue
		}
		if x < 0 || x+w > c.w {
			break
		}
		for len(c.rows[y]) < x+w {
			c.rows[y] = append(c.rows[y], vcell{' ', tcell.StyleDefault})
		}
		c.rows[y][x] = vcell{r, st}
		if w == 2 {
			c.rows[y][x+1] = vcell{0, st}
		}
		x += w
	}
	return x
}

// blit draws rows from..from+h of the canvas on the screen at x, y.
func (a *app) blit(c *canvas, x, y, from, h int) {
	for i := 0; i < h && from+i < len(c.rows); i++ {
		for dx, cell := range c.rows[from+i] {
			if cell.r != 0 {
				a.screen.SetContent(x+dx, y+i, cell.r, nil, cell.st)
			}
		}
	}
}

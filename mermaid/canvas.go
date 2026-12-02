package mermaid

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/mattn/go-runewidth"
)

// Box-drawing direction bitmask for automatic line junction merging.
const (
	dirUp uint8 = 1 << iota
	dirDown
	dirLeft
	dirRight
)

type cell struct {
	r       rune
	width   int    // 1 for normal, 2 for wide (CJK), 0 for continuation of wide rune
	style   string // ANSI SGR prefix (empty in plain/notty mode)
	boxMask uint8  // non-zero when cell contains a mergeable light box-drawing line
}

// Canvas is a CJK-aware 2D terminal character grid with ANSI color and
// automatic box-drawing junction merging.
type Canvas struct {
	width  int
	height int
	cells  [][]cell
}

// NewCanvas creates a canvas of width x height filled with spaces.
func NewCanvas(width, height int) *Canvas {
	if width < 1 {
		width = 1
	}
	if height < 1 {
		height = 1
	}
	cells := make([][]cell, height)
	for y := range cells {
		row := make([]cell, width)
		for x := range row {
			row[x] = cell{r: ' ', width: 1}
		}
		cells[y] = row
	}
	return &Canvas{
		width:  width,
		height: height,
		cells:  cells,
	}
}

// Width returns the canvas width in terminal columns.
func (c *Canvas) Width() int { return c.width }

// Height returns the canvas height in terminal rows.
func (c *Canvas) Height() int { return c.height }

// EnsureSize grows the canvas if needed to accommodate (w, h).
func (c *Canvas) EnsureSize(w, h int) {
	if h > c.height {
		for y := c.height; y < h; y++ {
			row := make([]cell, max(c.width, w))
			for x := range row {
				row[x] = cell{r: ' ', width: 1}
			}
			c.cells = append(c.cells, row)
		}
		c.height = h
	}
	if w > c.width {
		for y := 0; y < c.height; y++ {
			if len(c.cells[y]) < w {
				extra := make([]cell, w-len(c.cells[y]))
				for x := range extra {
					extra[x] = cell{r: ' ', width: 1}
				}
				c.cells[y] = append(c.cells[y], extra...)
			}
		}
		c.width = w
	}
}

// clearWideOverlap clears any wide character that overlaps column x.
func (c *Canvas) clearWideOverlap(x, y int) {
	if y < 0 || y >= c.height || x < 0 || x >= c.width {
		return
	}
	cur := c.cells[y][x]
	if cur.width == 0 && x > 0 {
		// x is the trailing half of a wide rune at x-1
		c.cells[y][x-1] = cell{r: ' ', width: 1}
		c.cells[y][x] = cell{r: ' ', width: 1}
	} else if cur.width == 2 && x+1 < c.width {
		c.cells[y][x] = cell{r: ' ', width: 1}
		c.cells[y][x+1] = cell{r: ' ', width: 1}
	}
}

// Set places a single rune at (x, y) with the given ANSI style.
func (c *Canvas) Set(x, y int, r rune, style string) {
	if x < 0 || y < 0 || y >= c.height || x >= c.width {
		return
	}
	rw := runeDisplayWidth(r)
	if rw == 0 {
		return
	}
	if rw == 2 && x+1 >= c.width {
		return
	}
	c.clearWideOverlap(x, y)
	if rw == 2 {
		c.clearWideOverlap(x+1, y)
	}
	c.cells[y][x] = cell{
		r:       r,
		width:   rw,
		style:   style,
		boxMask: runeToBoxMask(r),
	}
	if rw == 2 {
		c.cells[y][x+1] = cell{r: 0, width: 0, style: style}
	}
}

// GetRune returns the rune at (x, y), or ' ' if out of bounds.
func (c *Canvas) GetRune(x, y int) rune {
	if x < 0 || y < 0 || y >= c.height || x >= c.width {
		return ' '
	}
	return c.cells[y][x].r
}

// MergeLine adds box-drawing directions to cell (x, y), merging cleanly with
// any existing box-drawing line at that position.
func (c *Canvas) MergeLine(x, y int, mask uint8, style string) {
	if x < 0 || y < 0 || y >= c.height || x >= c.width {
		return
	}
	cur := c.cells[y][x]
	if cur.boxMask != 0 {
		combined := cur.boxMask | mask
		if r := boxMaskToRune(combined); r != 0 {
			st := cur.style
			if st == "" {
				st = style
			}
			c.cells[y][x] = cell{r: r, width: 1, style: st, boxMask: combined}
			return
		}
	}
	if cur.r == ' ' || cur.r == 0 {
		if r := boxMaskToRune(mask); r != 0 {
			c.cells[y][x] = cell{r: r, width: 1, style: style, boxMask: mask}
		}
	}
}

// DrawHLine draws a horizontal line from x1 to x2 at row y.
func (c *Canvas) DrawHLine(x1, x2, y int, ch rune, style string, merge bool) {
	if x1 > x2 {
		x1, x2 = x2, x1
	}
	for x := x1; x <= x2; x++ {
		if merge && ch == '─' {
			c.MergeLine(x, y, dirLeft|dirRight, style)
		} else {
			c.Set(x, y, ch, style)
		}
	}
}

// DrawVLine draws a vertical line from y1 to y2 at column x.
func (c *Canvas) DrawVLine(x, y1, y2 int, ch rune, style string, merge bool) {
	if y1 > y2 {
		y1, y2 = y2, y1
	}
	for y := y1; y <= y2; y++ {
		if merge && ch == '│' {
			c.MergeLine(x, y, dirUp|dirDown, style)
		} else {
			c.Set(x, y, ch, style)
		}
	}
}

// WriteText writes text starting at (x, y), clipped to maxCols (or canvas width if <= 0).
func (c *Canvas) WriteText(x, y int, text string, style string, maxCols int) {
	if y < 0 || y >= c.height {
		return
	}
	limit := c.width
	if maxCols > 0 && x+maxCols < limit {
		limit = x + maxCols
	}
	col := x
	for _, r := range text {
		rw := runeDisplayWidth(r)
		if rw == 0 {
			continue
		}
		if col+rw > limit {
			break
		}
		if col >= 0 {
			c.Set(col, y, r, style)
		}
		col += rw
	}
}

// WriteTextCentered writes text centered within [x, x+width) at row y.
func (c *Canvas) WriteTextCentered(x, y, width int, text string, style string) {
	tw := StringWidth(text)
	if tw > width {
		text = TruncateWidth(text, width)
		tw = StringWidth(text)
	}
	start := x + (width-tw)/2
	c.WriteText(start, y, text, style, width)
}

// BoxStyle configures how a rectangle box is drawn on a Canvas.
type BoxStyle struct {
	TL, TR, BL, BR rune
	H, V           rune
	BorderStyle    string
	FillStyle      string
	ClearInterior  bool
}

// RoundedBox returns a rounded Unicode box style.
func RoundedBox(borderStyle string) BoxStyle {
	return BoxStyle{
		TL: '╭', TR: '╮', BL: '╰', BR: '╯',
		H: '─', V: '│',
		BorderStyle:   borderStyle,
		ClearInterior: true,
	}
}

// SquareBox returns a sharp-cornered Unicode box style.
func SquareBox(borderStyle string) BoxStyle {
	return BoxStyle{
		TL: '┌', TR: '┐', BL: '└', BR: '┘',
		H: '─', V: '│',
		BorderStyle:   borderStyle,
		ClearInterior: true,
	}
}

// DoubleBox returns a double-line Unicode box style.
func DoubleBox(borderStyle string) BoxStyle {
	return BoxStyle{
		TL: '╔', TR: '╗', BL: '╚', BR: '╝',
		H: '═', V: '║',
		BorderStyle:   borderStyle,
		ClearInterior: true,
	}
}

// HeavyBox returns a heavy-line Unicode box style.
func HeavyBox(borderStyle string) BoxStyle {
	return BoxStyle{
		TL: '┏', TR: '┓', BL: '┗', BR: '┛',
		H: '━', V: '┃',
		BorderStyle:   borderStyle,
		ClearInterior: true,
	}
}

// DashedBox returns a dashed Unicode box style.
func DashedBox(borderStyle string) BoxStyle {
	return BoxStyle{
		TL: '┌', TR: '┐', BL: '└', BR: '┘',
		H: '┄', V: '┆',
		BorderStyle:   borderStyle,
		ClearInterior: true,
	}
}

// ASCIIBox returns a pure ASCII box style.
func ASCIIBox(borderStyle string) BoxStyle {
	return BoxStyle{
		TL: '+', TR: '+', BL: '+', BR: '+',
		H: '-', V: '|',
		BorderStyle:   borderStyle,
		ClearInterior: true,
	}
}

// DrawBox draws a bordered rectangle at (x, y) of size (w, h).
func (c *Canvas) DrawBox(x, y, w, h int, bs BoxStyle) {
	if w < 2 || h < 2 {
		return
	}
	if bs.ClearInterior {
		for ry := y + 1; ry < y+h-1; ry++ {
			for rx := x + 1; rx < x+w-1; rx++ {
				c.Set(rx, ry, ' ', bs.FillStyle)
			}
		}
	}
	c.Set(x, y, bs.TL, bs.BorderStyle)
	c.Set(x+w-1, y, bs.TR, bs.BorderStyle)
	c.Set(x, y+h-1, bs.BL, bs.BorderStyle)
	c.Set(x+w-1, y+h-1, bs.BR, bs.BorderStyle)

	for rx := x + 1; rx < x+w-1; rx++ {
		c.Set(rx, y, bs.H, bs.BorderStyle)
		c.Set(rx, y+h-1, bs.H, bs.BorderStyle)
	}
	for ry := y + 1; ry < y+h-1; ry++ {
		c.Set(x, ry, bs.V, bs.BorderStyle)
		c.Set(x+w-1, ry, bs.V, bs.BorderStyle)
	}
}

// DrawBoxWithTitle draws a box with a styled title embedded in the top border.
func (c *Canvas) DrawBoxWithTitle(x, y, w, h int, title string, bs BoxStyle, titleStyle string) {
	c.DrawBox(x, y, w, h, bs)
	if title == "" || w < 6 {
		return
	}
	maxTitleW := w - 4
	display := TruncateWidth(title, maxTitleW)
	c.WriteText(x+2, y, " "+display+" ", titleStyle, maxTitleW+2)
}

// Render converts the canvas into a multi-line ANSI string with trailing spaces trimmed.
func (c *Canvas) Render() string {
	// Trim trailing completely empty rows
	lastNonEmpty := len(c.cells) - 1
	for lastNonEmpty >= 0 {
		empty := true
		for _, cl := range c.cells[lastNonEmpty] {
			if cl.r != ' ' && cl.r != 0 {
				empty = false
				break
			}
		}
		if !empty {
			break
		}
		lastNonEmpty--
	}
	if lastNonEmpty < 0 {
		return ""
	}

	var b strings.Builder
	for y := 0; y <= lastNonEmpty; y++ {
		row := c.cells[y]
		// Find last visible column
		lastCol := len(row) - 1
		for lastCol >= 0 {
			cl := row[lastCol]
			if (cl.r != ' ' && cl.r != 0) || cl.width == 0 {
				break
			}
			lastCol--
		}
		activeStyle := ""
		for x := 0; x <= lastCol; x++ {
			cl := row[x]
			if cl.width == 0 {
				continue
			}
			if cl.style != activeStyle {
				if activeStyle != "" {
					b.WriteString("\x1b[0m")
				}
				if cl.style != "" {
					b.WriteString(cl.style)
				}
				activeStyle = cl.style
			}
			if cl.r == 0 {
				b.WriteRune(' ')
			} else {
				b.WriteRune(cl.r)
			}
		}
		if activeStyle != "" {
			b.WriteString("\x1b[0m")
		}
		if y < lastNonEmpty {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func runeToBoxMask(r rune) uint8 {
	switch r {
	case '─':
		return dirLeft | dirRight
	case '│':
		return dirUp | dirDown
	case '┌', '╭':
		return dirDown | dirRight
	case '┐', '╮':
		return dirDown | dirLeft
	case '└', '╰':
		return dirUp | dirRight
	case '┘', '╯':
		return dirUp | dirLeft
	case '├':
		return dirUp | dirDown | dirRight
	case '┤':
		return dirUp | dirDown | dirLeft
	case '┬':
		return dirDown | dirLeft | dirRight
	case '┴':
		return dirUp | dirLeft | dirRight
	case '┼':
		return dirUp | dirDown | dirLeft | dirRight
	default:
		return 0
	}
}

func boxMaskToRune(m uint8) rune {
	switch m {
	case dirLeft | dirRight, dirLeft, dirRight:
		return '─'
	case dirUp | dirDown, dirUp, dirDown:
		return '│'
	case dirDown | dirRight:
		return '┌'
	case dirDown | dirLeft:
		return '┐'
	case dirUp | dirRight:
		return '└'
	case dirUp | dirLeft:
		return '┘'
	case dirUp | dirDown | dirRight:
		return '├'
	case dirUp | dirDown | dirLeft:
		return '┤'
	case dirDown | dirLeft | dirRight:
		return '┬'
	case dirUp | dirLeft | dirRight:
		return '┴'
	case dirUp | dirDown | dirLeft | dirRight:
		return '┼'
	default:
		return 0
	}
}

// runeDisplayWidth returns the display width (0, 1, or 2) of a rune in a terminal.
func runeDisplayWidth(r rune) int {
	if r < 0x20 || r == 0x7f {
		return 0
	}
	// Ensure common diagram symbols are always single-width (matching standard terminals)
	switch {
	case r >= 0x2500 && r <= 0x259F: // Box drawing & block elements
		return 1
	case r >= 0x2190 && r <= 0x21FF: // Arrows
		return 1
	case r == '▶' || r == '◀' || r == '▲' || r == '▼' || r == '◆' || r == '◇' || r == '●' || r == '○' || r == '◉' || r == '◎' || r == '✕' || r == '×' || r == '›' || r == '‹' || r == '▣':
		return 1
	}
	w := runewidth.RuneWidth(r)
	if w < 0 {
		return 0
	}
	return w
}

// StringWidth returns the exact terminal column width of s.
func StringWidth(s string) int {
	total := 0
	for _, r := range s {
		total += runeDisplayWidth(r)
	}
	return total
}

// TruncateWidth truncates s to fit within maxWidth display columns, adding "…" if cut.
func TruncateWidth(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	if StringWidth(s) <= maxWidth {
		return s
	}
	if maxWidth == 1 {
		return "…"
	}
	var b strings.Builder
	w := 0
	for _, r := range s {
		rw := runeDisplayWidth(r)
		if w+rw > maxWidth-1 {
			break
		}
		b.WriteRune(r)
		w += rw
	}
	b.WriteRune('…')
	return b.String()
}

// WrapText wraps text into lines that each fit strictly within maxWidth display columns.
// Supports explicit newlines, HTML <br>/<br/> tags, CJK double-width characters, and
// clean word/punctuation breaking.
func WrapText(text string, maxWidth int) []string {
	if maxWidth < 4 {
		maxWidth = 4
	}
	// Normalize explicit line breaks
	text = strings.ReplaceAll(text, "<br/>", "\n")
	text = strings.ReplaceAll(text, "<br />", "\n")
	text = strings.ReplaceAll(text, "<br>", "\n")
	text = strings.ReplaceAll(text, "\\n", "\n")

	paragraphs := strings.Split(text, "\n")
	var out []string

	for _, para := range paragraphs {
		para = strings.TrimSpace(para)
		if para == "" {
			if len(paragraphs) > 1 {
				out = append(out, "")
			}
			continue
		}
		if StringWidth(para) <= maxWidth {
			out = append(out, para)
			continue
		}
		out = append(out, wrapParagraph(para, maxWidth)...)
	}

	if len(out) == 0 {
		return []string{""}
	}
	return out
}

func wrapParagraph(s string, maxWidth int) []string {
	// Tokenize into words/breakable units:
	// - ASCII word sequences stay together when possible (broken on space, '/', ',', ':', ';', '+', '|')
	// - CJK / wide runes are individually breakable!
	type token struct {
		text      string
		width     int
		isSpace   bool
		breakable bool // true if we can break right after this token without needing a space
	}

	var tokens []token
	runes := []rune(s)
	i := 0
	for i < len(runes) {
		r := runes[i]
		if unicode.IsSpace(r) {
			j := i + 1
			for j < len(runes) && unicode.IsSpace(runes[j]) {
				j++
			}
			tokens = append(tokens, token{text: " ", width: 1, isSpace: true})
			i = j
			continue
		}
		rw := runeDisplayWidth(r)
		if rw == 2 {
			tokens = append(tokens, token{text: string(r), width: 2, breakable: true})
			i++
			continue
		}
		// Collect contiguous narrow non-space characters up to a clean break char
		j := i + 1
		w := rw
		for j < len(runes) {
			nr := runes[j]
			if unicode.IsSpace(nr) || runeDisplayWidth(nr) == 2 {
				break
			}
			w += runeDisplayWidth(nr)
			j++
			if nr == '/' || nr == ',' || nr == ';' || nr == '、' || nr == '，' {
				break
			}
		}
		tokens = append(tokens, token{text: string(runes[i:j]), width: w})
		i = j
	}

	var lines []string
	var cur strings.Builder
	curW := 0

	flush := func() {
		line := strings.TrimRight(cur.String(), " ")
		lines = append(lines, line)
		cur.Reset()
		curW = 0
	}

	for _, tok := range tokens {
		if tok.isSpace {
			if curW == 0 {
				continue
			}
			if curW+1 <= maxWidth {
				cur.WriteByte(' ')
				curW++
			} else {
				flush()
			}
			continue
		}

		if curW+tok.width <= maxWidth {
			cur.WriteString(tok.text)
			curW += tok.width
			continue
		}

		// Token doesn't fit on current line
		if curW > 0 {
			flush()
		}

		// If the token itself fits on a fresh line
		if tok.width <= maxWidth {
			cur.WriteString(tok.text)
			curW = tok.width
			continue
		}

		// Hard-split oversized token by rune width
		for _, r := range tok.text {
			rw := runeDisplayWidth(r)
			if curW+rw > maxWidth && curW > 0 {
				flush()
			}
			cur.WriteRune(r)
			curW += rw
		}
	}
	if curW > 0 {
		flush()
	}
	return lines
}

// fg24 formats a 24-bit ANSI foreground escape sequence.
func fg24(r, g, b uint8) string {
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm", r, g, b)
}

// fg24Bold formats a bold 24-bit ANSI foreground escape sequence.
func fg24Bold(r, g, b uint8) string {
	return fmt.Sprintf("\x1b[1;38;2;%d;%d;%dm", r, g, b)
}

// fg24Italic formats an italic 24-bit ANSI foreground escape sequence.
func fg24Italic(r, g, b uint8) string {
	return fmt.Sprintf("\x1b[3;38;2;%d;%d;%dm", r, g, b)
}

// Package pager implements a less-compatible interactive terminal pager that
// natively renders viewport-clipped Sixel, Kitty, and iTerm2 pixel graphics
// alongside ANSI-styled text and Mermaid diagrams.
package pager

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"charm.land/glow/v3/media"
	"charm.land/glow/v3/mermaid"
	"github.com/muesli/cancelreader"
	"golang.org/x/term"
)

// Options configures a graphics-aware pager session.
type Options struct {
	Title      string
	Content    string
	Placements []*media.PixelPlacement
	Style      string
	Protocol   media.ImageProtocol
}

type searchDir int

const (
	searchForward searchDir = iota
	searchBackward
)

type pagerState struct {
	title      string
	lines      []string
	plainLines []string // ANSI-stripped lowercase lines for fast / and ? search
	placements []*media.PixelPlacement
	protocol   media.ImageProtocol
	style      string

	top     int
	cols    int
	rows    int
	showHlp bool

	// Search state
	inSearch   bool
	searchDir  searchDir
	searchBuf  string
	lastQuery  string
	matches    []int
	matchIdx   int
	statusNote string
}

var reStripANSI = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)

func newPagerState(opts Options, cols, rows int) *pagerState {
	rawLines := strings.Split(opts.Content, "\n")
	plain := make([]string, len(rawLines))
	for i, ln := range rawLines {
		plain[i] = strings.ToLower(reStripANSI.ReplaceAllString(ln, ""))
	}
	if cols < 20 {
		cols = 80
	}
	if rows < 4 {
		rows = 24
	}
	return &pagerState{
		title:      opts.Title,
		lines:      rawLines,
		plainLines: plain,
		placements: opts.Placements,
		protocol:   opts.Protocol,
		style:      opts.Style,
		cols:       cols,
		rows:       rows,
		matchIdx:   -1,
	}
}

func (s *pagerState) viewHeight() int {
	return max(1, s.rows-1)
}

func (s *pagerState) maxTop() int {
	m := len(s.lines) - s.viewHeight()
	if m < 0 {
		return 0
	}
	return m
}

func (s *pagerState) scrollTo(line int) {
	if line < 0 {
		line = 0
	}
	if m := s.maxTop(); line > m {
		line = m
	}
	s.top = line
}

func (s *pagerState) scrollBy(delta int) {
	s.scrollTo(s.top + delta)
}

func (s *pagerState) executeSearch(query string, dir searchDir) {
	query = strings.TrimSpace(query)
	s.lastQuery = query
	s.matches = nil
	s.matchIdx = -1
	s.statusNote = ""
	if query == "" {
		return
	}
	needle := strings.ToLower(query)
	for i, pl := range s.plainLines {
		if strings.Contains(pl, needle) {
			s.matches = append(s.matches, i)
		}
	}
	if len(s.matches) == 0 {
		s.statusNote = fmt.Sprintf("Pattern not found: %s", query)
		return
	}
	if dir == searchForward {
		for i, ln := range s.matches {
			if ln >= s.top {
				s.matchIdx = i
				s.scrollTo(ln)
				return
			}
		}
		// Wrap around to first match
		s.matchIdx = 0
		s.scrollTo(s.matches[0])
	} else {
		for i := len(s.matches) - 1; i >= 0; i-- {
			if s.matches[i] <= s.top {
				s.matchIdx = i
				s.scrollTo(s.matches[i])
				return
			}
		}
		s.matchIdx = len(s.matches) - 1
		s.scrollTo(s.matches[s.matchIdx])
	}
}

func (s *pagerState) jumpMatch(forward bool) {
	if len(s.matches) == 0 {
		if s.lastQuery != "" {
			s.statusNote = fmt.Sprintf("Pattern not found: %s", s.lastQuery)
		}
		return
	}
	if forward {
		s.matchIdx = (s.matchIdx + 1) % len(s.matches)
	} else {
		s.matchIdx = (s.matchIdx - 1 + len(s.matches)) % len(s.matches)
	}
	s.statusNote = ""
	s.scrollTo(s.matches[s.matchIdx])
}

type keyEvent struct {
	kind keyKind
	ch   rune
}

type keyKind int

const (
	keyRune keyKind = iota
	keyUp
	keyDown
	keyPageUp
	keyPageDown
	keyHome
	keyEnd
	keyEnter
	keyBackspace
	keyEscape
	keyCtrlC
	keyCtrlD
	keyCtrlU
	keyCtrlF
	keyCtrlB
	keyCtrlN
	keyCtrlP
)

// handleKey processes one keyEvent and returns quit=true if the user requested exit.
func (s *pagerState) handleKey(ev keyEvent) (quit bool) {
	if ev.kind == keyCtrlC {
		return true
	}

	if s.inSearch {
		switch ev.kind {
		case keyEscape:
			s.inSearch = false
			s.searchBuf = ""
			s.statusNote = ""
		case keyEnter:
			s.inSearch = false
			q := s.searchBuf
			s.searchBuf = ""
			s.executeSearch(q, s.searchDir)
		case keyBackspace:
			if len(s.searchBuf) > 0 {
				_, size := utf8.DecodeLastRuneInString(s.searchBuf)
				s.searchBuf = s.searchBuf[:len(s.searchBuf)-size]
			} else {
				s.inSearch = false
			}
		case keyRune:
			s.searchBuf += string(ev.ch)
		case keyUp, keyDown, keyPageUp, keyPageDown, keyHome, keyEnd,
			keyCtrlC, keyCtrlD, keyCtrlU, keyCtrlF, keyCtrlB, keyCtrlN, keyCtrlP:
			// Navigation keys are ignored while typing a search pattern.
		}
		return false
	}

	s.statusNote = ""
	switch ev.kind {
	case keyDown, keyEnter, keyCtrlN:
		s.scrollBy(1)
	case keyUp, keyCtrlP:
		s.scrollBy(-1)
	case keyPageDown, keyCtrlF:
		s.scrollBy(max(1, s.viewHeight()-1))
	case keyPageUp, keyCtrlB:
		s.scrollBy(-max(1, s.viewHeight()-1))
	case keyCtrlD:
		s.scrollBy(max(1, s.viewHeight()/2))
	case keyCtrlU:
		s.scrollBy(-max(1, s.viewHeight()/2))
	case keyHome:
		s.scrollTo(0)
	case keyEnd:
		s.scrollTo(s.maxTop())
	case keyEscape:
		s.showHlp = false
	case keyBackspace, keyCtrlC:
		// Handled above or ignored outside search prompt.
	case keyRune:
		switch ev.ch {
		case 'q', 'Q':
			return true
		case 'j', 'e':
			s.scrollBy(1)
		case 'k', 'y':
			s.scrollBy(-1)
		case ' ', 'f':
			s.scrollBy(max(1, s.viewHeight()-1))
		case 'b':
			s.scrollBy(-max(1, s.viewHeight()-1))
		case 'd':
			s.scrollBy(max(1, s.viewHeight()/2))
		case 'u':
			s.scrollBy(-max(1, s.viewHeight()/2))
		case 'g', '<':
			s.scrollTo(0)
		case 'G', '>':
			s.scrollTo(s.maxTop())
		case '/':
			s.inSearch = true
			s.searchDir = searchForward
			s.searchBuf = ""
		case '?':
			s.inSearch = true
			s.searchDir = searchBackward
			s.searchBuf = ""
		case 'n':
			s.jumpMatch(s.searchDir == searchForward)
		case 'N':
			s.jumpMatch(s.searchDir != searchForward)
		case 'h', 'H':
			s.showHlp = !s.showHlp
		}
	}
	return false
}

// renderFrame renders the complete synchronized terminal frame for the current
// viewport, including text lines, viewport-clipped native pixel graphics, and
// the bottom status bar.
func (s *pagerState) renderFrame() string {
	viewH := s.viewHeight()
	hasKitty := false
	for _, p := range s.placements {
		if p.Protocol == media.ProtocolKitty {
			hasKitty = true
			break
		}
	}

	var b strings.Builder
	b.Grow(16384)

	// Begin synchronized update -> zero tearing / flicker on Windows Terminal, Kitty, WezTerm, Ghostty, Foot
	b.WriteString("\x1b[?2026h")
	if !s.inSearch {
		b.WriteString("\x1b[?25l")
	}
	if hasKitty {
		// Clear all previous Kitty graphics placements silently (q=2)
		b.WriteString("\x1b_Ga=d,d=A,q=2\x1b\\")
	}
	// Reset attributes, disable auto-wrap during frame paint (prevents narrowed
	// windows from wrapping lines and shifting image rows), home cursor, clear screen.
	b.WriteString("\x1b[0m\x1b[?7l\x1b[H\x1b[2J")

	// 1. Draw visible text lines (rows 1..viewH)
	activeMatchLine := -1
	if s.matchIdx >= 0 && s.matchIdx < len(s.matches) {
		activeMatchLine = s.matches[s.matchIdx]
	}
	for r := 0; r < viewH; r++ {
		docIdx := s.top + r
		if docIdx >= len(s.lines) {
			break
		}
		fmt.Fprintf(&b, "\x1b[%d;1H", r+1)
		if docIdx == activeMatchLine {
			b.WriteString("\x1b[38;2;224;175;104m▸\x1b[0m")
			// Replace first leading space if present so alignment stays exact
			ln := s.lines[docIdx]
			if strings.HasPrefix(ln, " ") {
				b.WriteString(ln[1:])
			} else {
				b.WriteString(ln)
			}
		} else {
			b.WriteString(s.lines[docIdx])
		}
		b.WriteString("\x1b[0m")
	}

	// 2. Draw visible viewport-clipped native pixel images!
	for _, p := range s.placements {
		imgStart := p.StartLine
		imgEnd := p.StartLine + p.Rows // exclusive
		visStart := max(imgStart, s.top)
		visEnd := min(imgEnd, s.top+viewH)
		if visStart >= visEnd {
			continue
		}

		skipTopRows := visStart - imgStart
		visRows := visEnd - visStart

		// Guard against bottom-row scrolling: ensure graphic stays strictly within rows 1..viewH
		screenRow := (visStart - s.top) + 1
		if screenRow+visRows-1 > viewH {
			visRows = viewH - screenRow + 1
		}
		if visRows <= 0 {
			continue
		}

		cropTopPx := skipTopRows * p.CellH
		cropBotPx := min(p.PxH, cropTopPx+visRows*p.CellH)
		if cropTopPx >= cropBotPx {
			continue
		}

		screenCol := p.ColOffset + 1
		availCols := max(1, s.cols-p.ColOffset)
		maxPxW := availCols * p.CellW

		sliceSeq := p.EncodeSlice(cropTopPx, cropBotPx, maxPxW)
		if sliceSeq == "" {
			continue
		}
		fmt.Fprintf(&b, "\x1b[%d;%dH", screenRow, screenCol)
		b.WriteString(sliceSeq)
	}

	// 3. Draw bottom status bar on row s.rows
	fmt.Fprintf(&b, "\x1b[0m\x1b[%d;1H\x1b[2K", s.rows)
	b.WriteString(s.renderStatusBar())

	if s.inSearch {
		promptLen := 1 + mermaid.StringWidth(s.searchBuf)
		fmt.Fprintf(&b, "\x1b[%d;%dH\x1b[?25h", s.rows, min(s.cols, promptLen+1))
	}

	// End synchronized update
	b.WriteString("\x1b[?2026l")
	return b.String()
}

func (s *pagerState) renderStatusBar() string {
	barBg := "\x1b[38;2;192;202;245;48;2;36;40;59m"
	badgeStyle := "\x1b[1;38;2;26;27;38;48;2;122;162;247m"
	protoStyle := "\x1b[1;38;2;26;27;38;48;2;158;206;106m"
	warnStyle := "\x1b[1;38;2;26;27;38;48;2;247;118;142m"
	if strings.EqualFold(s.style, "light") {
		barBg = "\x1b[38;2;15;23;42;48;2;226;232;240m"
		badgeStyle = "\x1b[1;38;2;255;255;255;48;2;37;99;235m"
		protoStyle = "\x1b[1;38;2;255;255;255;48;2;5;150;105m"
	}

	if s.inSearch {
		prefix := "/"
		if s.searchDir == searchBackward {
			prefix = "?"
		}
		prompt := prefix + s.searchBuf
		prompt = mermaid.TruncateWidth(prompt, max(4, s.cols-1))
		pad := max(0, s.cols-mermaid.StringWidth(prompt))
		return barBg + prompt + strings.Repeat(" ", pad) + "\x1b[0m"
	}

	if s.showHlp {
		help := " j/k ↑/↓:scroll  Space/b:page  d/u:half  g/G:top/end  /:search  n/N:match  q:quit "
		help = mermaid.TruncateWidth(help, s.cols)
		pad := max(0, s.cols-mermaid.StringWidth(help))
		return barBg + help + strings.Repeat(" ", pad) + "\x1b[0m"
	}

	if s.statusNote != "" {
		msg := " " + s.statusNote + " "
		msg = mermaid.TruncateWidth(msg, s.cols)
		pad := max(0, s.cols-mermaid.StringWidth(msg))
		return warnStyle + msg + barBg + strings.Repeat(" ", pad) + "\x1b[0m"
	}

	protoTag := strings.ToUpper(string(s.protocol))
	if protoTag == "" {
		protoTag = "HD"
	}
	leftBadge := " GLOW "
	protoBadge := " " + protoTag + " "

	endLine := min(len(s.lines), s.top+s.viewHeight())
	pct := 100
	if s.maxTop() > 0 {
		pct = s.top * 100 / s.maxTop()
	}
	rightInfo := fmt.Sprintf(" %d-%d/%d (%d%%)  /:search  h:help  q:quit ", s.top+1, endLine, len(s.lines), pct)
	if len(s.matches) > 0 && s.matchIdx >= 0 {
		rightInfo = fmt.Sprintf(" [%d/%d] %d-%d/%d (%d%%)  n/N:next  q:quit ",
			s.matchIdx+1, len(s.matches), s.top+1, endLine, len(s.lines), pct)
	}

	usedW := mermaid.StringWidth(leftBadge) + mermaid.StringWidth(protoBadge) + mermaid.StringWidth(rightInfo)
	titleBudget := max(0, s.cols-usedW)
	title := ""
	if titleBudget > 3 {
		title = " " + mermaid.TruncateWidth(s.title, titleBudget-2) + " "
	}
	pad := max(0, s.cols-usedW-mermaid.StringWidth(title))

	return badgeStyle + leftBadge + protoStyle + protoBadge + barBg + title + strings.Repeat(" ", pad) + rightInfo + "\x1b[0m"
}

// Run starts the interactive graphics-aware pager on the controlling terminal
// and blocks until the user exits.
func Run(opts Options) error {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("open /dev/tty: %w", err)
	}
	defer func() { _ = tty.Close() }()

	fd := int(tty.Fd())
	oldState, err := term.MakeRaw(fd)
	if err != nil {
		return fmt.Errorf("enable raw mode: %w", err)
	}
	defer func() {
		_, _ = io.WriteString(tty, "\x1b[0m\x1b[?7h\x1b[?25h\x1b[?1049l")
		_ = term.Restore(fd, oldState)
	}()

	cols, rows, err := term.GetSize(fd)
	if err != nil || cols <= 0 || rows <= 0 {
		cols, rows = 80, 24
	}

	state := newPagerState(opts, cols, rows)

	// Enter alternate screen buffer and hide cursor.
	if _, err := io.WriteString(tty, "\x1b[?1049h\x1b[?25l"); err != nil {
		return fmt.Errorf("enter alternate screen: %w", err)
	}

	// Render initial frame immediately.
	if _, err := io.WriteString(tty, state.renderFrame()); err != nil {
		return fmt.Errorf("render initial pager frame: %w", err)
	}

	reader, err := cancelreader.NewReader(tty)
	if err != nil {
		return fmt.Errorf("create tty reader: %w", err)
	}
	defer func() { _ = reader.Close() }()

	keyCh := make(chan keyEvent, 64)
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		readKeyLoop(reader, keyCh)
	}()
	defer func() {
		reader.Cancel()
		<-readDone
	}()

	winchCh := make(chan os.Signal, 2)
	notifyResize(winchCh)
	defer stopResize(winchCh)

	intCh := make(chan os.Signal, 1)
	notifyInterrupt(intCh)
	defer stopInterrupt(intCh)

	for {
		select {
		case <-intCh:
			return nil

		case <-winchCh:
			if w, h, err := term.GetSize(fd); err == nil && w > 0 && h > 0 {
				state.cols, state.rows = w, h
				state.scrollTo(state.top)
				if _, err := io.WriteString(tty, state.renderFrame()); err != nil {
					return fmt.Errorf("render resized pager frame: %w", err)
				}
			}

		case ev, ok := <-keyCh:
			if !ok {
				return nil
			}
			if state.handleKey(ev) {
				return nil
			}
			// Coalesce any additional already-queued keystrokes before repainting
			// so rapid scroll/wheel bursts stay ultra-responsive.
		drain:
			for {
				select {
				case nextEv, ok := <-keyCh:
					if !ok {
						return nil
					}
					if state.handleKey(nextEv) {
						return nil
					}
				default:
					break drain
				}
			}
			if _, err := io.WriteString(tty, state.renderFrame()); err != nil {
				return fmt.Errorf("render pager frame: %w", err)
			}
		}
	}
}

func readKeyLoop(r io.Reader, out chan<- keyEvent) {
	defer close(out)
	buf := make([]byte, 256)
	var pending []byte

	for {
		n, err := r.Read(buf)
		if n > 0 {
			pending = append(pending, buf[:n]...)
			for len(pending) > 0 {
				ev, consumed, ok := parseKeyEvent(pending)
				if !ok {
					break
				}
				pending = pending[consumed:]
				out <- ev
			}
		}
		if err != nil {
			return
		}
	}
}

// parseKeyEvent decodes one keystroke or ANSI escape sequence from b.
func parseKeyEvent(b []byte) (ev keyEvent, consumed int, ok bool) {
	if len(b) == 0 {
		return keyEvent{}, 0, false
	}

	switch b[0] {
	case 0x03: // Ctrl+C
		return keyEvent{kind: keyCtrlC}, 1, true
	case 0x04: // Ctrl+D
		return keyEvent{kind: keyCtrlD}, 1, true
	case 0x15: // Ctrl+U
		return keyEvent{kind: keyCtrlU}, 1, true
	case 0x06: // Ctrl+F
		return keyEvent{kind: keyCtrlF}, 1, true
	case 0x02: // Ctrl+B
		return keyEvent{kind: keyCtrlB}, 1, true
	case 0x0e: // Ctrl+N
		return keyEvent{kind: keyCtrlN}, 1, true
	case 0x10: // Ctrl+P
		return keyEvent{kind: keyCtrlP}, 1, true
	case '\r', '\n':
		return keyEvent{kind: keyEnter}, 1, true
	case 0x7f, 0x08:
		return keyEvent{kind: keyBackspace}, 1, true
	case 0x1b:
		if len(b) == 1 {
			return keyEvent{kind: keyEscape}, 1, true
		}
		// CSI sequence: \x1b[...
		if b[1] == '[' {
			if len(b) < 3 {
				return keyEvent{kind: keyEscape}, 1, true
			}
			// Find final byte in 0x40..0x7e
			end := 2
			for end < len(b) && (b[end] < 0x40 || b[end] > 0x7e) {
				end++
			}
			if end >= len(b) {
				return keyEvent{kind: keyEscape}, 1, true
			}
			seq := string(b[2 : end+1])
			tot := end + 1
			switch seq {
			case "A":
				return keyEvent{kind: keyUp}, tot, true
			case "B":
				return keyEvent{kind: keyDown}, tot, true
			case "5~":
				return keyEvent{kind: keyPageUp}, tot, true
			case "6~":
				return keyEvent{kind: keyPageDown}, tot, true
			case "H", "1~", "7~":
				return keyEvent{kind: keyHome}, tot, true
			case "F", "4~", "8~":
				return keyEvent{kind: keyEnd}, tot, true
			default:
				// Handle SGR mouse wheel if sent: <64;...M (up), <65;...M (down)
				if strings.HasPrefix(seq, "<64;") {
					return keyEvent{kind: keyUp}, tot, true
				}
				if strings.HasPrefix(seq, "<65;") {
					return keyEvent{kind: keyDown}, tot, true
				}
				// Ignore unknown CSI (e.g. focus events / DA replies)
				return keyEvent{kind: keyRune, ch: 0}, tot, true
			}
		}
		// SS3 sequence: \x1bO... (application cursor keys)
		if b[1] == 'O' && len(b) >= 3 {
			switch b[2] {
			case 'A':
				return keyEvent{kind: keyUp}, 3, true
			case 'B':
				return keyEvent{kind: keyDown}, 3, true
			case 'H':
				return keyEvent{kind: keyHome}, 3, true
			case 'F':
				return keyEvent{kind: keyEnd}, 3, true
			default:
				return keyEvent{kind: keyRune, ch: 0}, 3, true
			}
		}
		// Consume APC / OSC replies cleanly if terminal sends any unsolicited reply
		if b[1] == '_' || b[1] == ']' {
			if st := bytes.Index(b[2:], []byte("\x1b\\")); st >= 0 {
				return keyEvent{kind: keyRune, ch: 0}, 2 + st + 2, true
			}
			if bel := bytes.IndexByte(b[2:], '\a'); bel >= 0 {
				return keyEvent{kind: keyRune, ch: 0}, 2 + bel + 1, true
			}
		}
		return keyEvent{kind: keyEscape}, 1, true
	}

	if !utf8.FullRune(b) {
		return keyEvent{}, 0, false
	}
	r, sz := utf8.DecodeRune(b)
	return keyEvent{kind: keyRune, ch: r}, sz, true
}

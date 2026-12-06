package utils

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"charm.land/glamour/v2/ansi"
	termansi "github.com/charmbracelet/x/ansi"
	"github.com/muesli/cancelreader"
	"github.com/rivo/uniseg"
	"golang.org/x/term"
)

const (
	osc66ST         = "\x1b\\"
	osc66MaxPayload = 4000

	markerPrefix = "\x1b]6666;"
	markerClose  = markerPrefix + "0" + osc66ST
)

var textSizingEnabled = sync.OnceValue(detectTextSizing)

// TextSizingEnabled reports whether the terminal supports kitty's text
// sizing protocol (OSC 66), auto-detecting support on first call and caching
// the result. Set GLOW_TEXT_SIZING to on/off to override detection.
func TextSizingEnabled() bool {
	return textSizingEnabled()
}

func detectTextSizing() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GLOW_TEXT_SIZING"))) {
	case "0", "false", "off", "no":
		return false
	case "1", "true", "on", "yes":
		return true
	}

	if !term.IsTerminal(int(os.Stdout.Fd())) {
		return false
	}
	if termEnv := os.Getenv("TERM"); termEnv == "" || termEnv == "dumb" {
		return false
	}

	if supported, decisive := probeTextSizing(); decisive {
		return supported
	}

	return os.Getenv("KITTY_WINDOW_ID") != "" ||
		os.Getenv("TERM_PROGRAM") == "kitty" ||
		strings.Contains(os.Getenv("TERM"), "kitty")
}

var cprPattern = regexp.MustCompile(`\x1b\[(\d+);(\d+)R`)

func probeTextSizing() (supported, decisive bool) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return false, false
	}
	defer func() { _ = tty.Close() }()

	fd := int(tty.Fd())
	oldState, err := term.MakeRaw(fd)
	if err != nil {
		return false, false
	}
	defer func() { _ = term.Restore(fd, oldState) }()

	reader, err := cancelreader.NewReader(tty)
	if err != nil {
		return false, false
	}
	defer func() { _ = reader.Close() }()

	if _, err := io.WriteString(tty, "\r\x1b[6n\x1b]66;w=2; \a\x1b[6n\r"); err != nil {
		return false, false
	}

	timer := time.AfterFunc(800*time.Millisecond, func() { reader.Cancel() })
	defer timer.Stop()

	var buf []byte
	tmp := make([]byte, 128)
	nextCol := func() (int, bool) {
		for {
			if loc := cprPattern.FindSubmatchIndex(buf); loc != nil {
				col, _ := strconv.Atoi(string(buf[loc[4]:loc[5]]))
				buf = buf[loc[1]:]
				return col, true
			}
			n, rerr := reader.Read(tmp)
			if n > 0 {
				buf = append(buf, tmp[:n]...)
			}
			if rerr != nil {
				return 0, false
			}
		}
	}

	before, ok := nextCol()
	if !ok {
		return false, false
	}
	after, ok := nextCol()
	if !ok {
		return false, true
	}
	return after-before == 2, true
}

func markerOpen(level int) string {
	return markerPrefix + strconv.Itoa(level) + osc66ST
}

func markerLevel(s string) int {
	if !strings.HasPrefix(s, markerPrefix) {
		return -1
	}
	rest := s[len(markerPrefix):]
	if len(rest) < 1+len(osc66ST) || rest[0] < '0' || rest[0] > '9' || !strings.HasPrefix(rest[1:], osc66ST) {
		return -1
	}
	return int(rest[0] - '0')
}

// AddHeadingSizeMarkers marks the heading styles of levels 1 to 3 in the
// given style config so that ApplyTextSizing can find the rendered heading
// text and scale it. Headings with a background color are left unmarked:
// the background does not cover the scaled glyphs and renders broken.
// The style config is modified in place; pass a copy if the original is
// shared.
func AddHeadingSizeMarkers(cfg *ansi.StyleConfig) {
	blocks := []struct {
		level int
		block *ansi.StyleBlock
	}{
		{1, &cfg.H1},
		{2, &cfg.H2},
		{3, &cfg.H3},
	}
	for _, b := range blocks {
		if b.block.BackgroundColor != nil {
			continue
		}
		prefix := b.block.Prefix
		if strings.HasPrefix(prefix, "#") {
			prefix = strings.TrimPrefix(strings.TrimLeft(prefix, "#"), " ")
		}
		b.block.Prefix = markerOpen(b.level) + prefix
		b.block.Suffix += markerClose
	}
}

func headingRows(level int) int {
	if level == 1 {
		return 3
	}
	return 2
}

// ApplyTextSizing replaces the heading markers inserted by
// AddHeadingSizeMarkers with kitty text sizing (OSC 66) sequences: level 1
// headings are scaled 3x, level 2 headings 2x, and level 3 headings 1.5x via
// fractional scaling with a tight width so glyphs keep their natural width.
// A heading stays at normal size if scaling would exceed the available columns.
// A nonpositive column count disables the fit check.
func ApplyTextSizing(s string, columns int) string {
	if !strings.Contains(s, markerPrefix) {
		return s
	}

	var b strings.Builder
	b.Grow(len(s))
	for len(s) > 0 {
		i := strings.Index(s, markerPrefix)
		if i < 0 {
			b.WriteString(s)
			break
		}
		prefix := s[:i]
		b.WriteString(prefix)
		s = s[i:]

		level := markerLevel(s)
		if level < 0 {
			b.WriteString(markerPrefix)
			s = s[len(markerPrefix):]
			continue
		}
		s = s[len(markerOpen(level)):]
		if level < 1 || level > 3 {
			continue
		}

		end := strings.Index(s, markerClose)
		if end < 0 {
			b.WriteString(s)
			break
		}
		span := s[:end]
		s = s[end+len(markerClose):]
		before := prefix[strings.LastIndexByte(prefix, '\n')+1:]

		var sized strings.Builder
		if writeSizedSpan(&sized, level, span, columns, termansi.StringWidth(before)) {
			b.WriteString(sized.String())
			b.WriteString(strings.Repeat("\n", headingRows(level)-1))
		} else {
			b.WriteString(span)
		}
	}
	return b.String()
}

func writeSizedSpan(b *strings.Builder, level int, span string, columns, before int) bool {
	lines := strings.Split(span, "\n")
	for i, ln := range lines {
		if i > 0 {
			b.WriteString(strings.Repeat("\n", headingRows(level)))
		}
		width := writeSizedLine(b, level, ln, i > 0)
		if i == 0 {
			width += before
		}
		if columns > 0 && width > columns {
			return false
		}
	}
	return true
}

type segment struct {
	escape bool
	value  string
}

func writeSizedLine(b *strings.Builder, level int, ln string, continuation bool) int {
	var segs []segment
	for len(ln) > 0 {
		i := strings.IndexByte(ln, '\x1b')
		if i < 0 {
			segs = append(segs, segment{value: ln})
			break
		}
		if i > 0 {
			segs = append(segs, segment{value: ln[:i]})
			ln = ln[i:]
			continue
		}
		seq := scanEscape(ln)
		segs = append(segs, segment{escape: true, value: seq})
		ln = ln[len(seq):]
	}

	firstContent, lastContent := -1, -1
	for i, sg := range segs {
		if !sg.escape && strings.Trim(sg.value, " \t") != "" {
			if firstContent < 0 {
				firstContent = i
			}
			lastContent = i
		}
	}

	width := 0
	for i, sg := range segs {
		if sg.escape {
			b.WriteString(sg.value)
			continue
		}
		text := sg.value
		if firstContent < 0 || (i < firstContent && continuation) || i > lastContent {
			b.WriteString(text)
			width += termansi.StringWidth(text)
			continue
		}
		if i == firstContent && continuation {
			trimmed := strings.TrimLeft(text, " \t")
			pad := text[:len(text)-len(trimmed)]
			b.WriteString(pad)
			width += termansi.StringWidth(pad)
			text = trimmed
		}
		var trail string
		if i == lastContent {
			trimmed := strings.TrimRight(text, " \t")
			trail = text[len(trimmed):]
			text = trimmed
		}
		if text != "" {
			width += writeSizedChunk(b, level, text)
		}
		b.WriteString(trail)
		width += termansi.StringWidth(trail)
	}
	return width
}

func scanEscape(s string) string {
	if len(s) < 2 {
		return s
	}
	switch s[1] {
	case '[':
		for i := 2; i < len(s); i++ {
			if s[i] >= 0x40 && s[i] <= 0x7e {
				return s[:i+1]
			}
		}
		return s
	case ']':
		for i := 2; i < len(s); i++ {
			if s[i] == '\a' {
				return s[:i+1]
			}
			if s[i] == '\x1b' && i+1 < len(s) && s[i+1] == '\\' {
				return s[:i+2]
			}
		}
		return s
	default:
		i := 1
		for i < len(s) && s[i] >= 0x20 && s[i] <= 0x2f {
			i++
		}
		if i < len(s) {
			i++
		}
		return s[:i]
	}
}

func writeSizedChunk(b *strings.Builder, level int, text string) int {
	text = strings.Map(func(r rune) rune {
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
			return -1
		}
		return r
	}, text)
	if text == "" {
		return 0
	}
	switch level {
	case 1:
		osc66Chunks(b, "s=3", text)
		return 3 * uniseg.StringWidth(text)
	case 2:
		osc66Chunks(b, "s=2", text)
		return 2 * uniseg.StringWidth(text)
	default:
		return osc66TightChunks(b, text)
	}
}

func osc66Chunks(b *strings.Builder, meta, text string) {
	var chunk strings.Builder
	g := uniseg.NewGraphemes(text)
	for g.Next() {
		cluster := g.Str()
		if chunk.Len() > 0 && chunk.Len()+len(cluster) > osc66MaxPayload {
			writeOSC66(b, meta, chunk.String())
			chunk.Reset()
		}
		chunk.WriteString(cluster)
	}
	if chunk.Len() > 0 {
		writeOSC66(b, meta, chunk.String())
	}
}

func osc66TightChunks(b *strings.Builder, text string) int {
	var chunk strings.Builder
	width, columns := 0, 0
	flush := func() {
		if chunk.Len() == 0 {
			return
		}
		w := (width*3 + 3) / 4
		writeOSC66(b, fmt.Sprintf("s=2:n=3:d=4:w=%d", w), chunk.String())
		// The terminal advances by s*w cells, even for fractional glyph scaling.
		columns += 2 * w
		chunk.Reset()
		width = 0
	}
	g := uniseg.NewGraphemes(text)
	for g.Next() {
		cluster := g.Str()
		cw := uniseg.StringWidth(cluster)
		if width > 0 && width+cw > 4 {
			flush()
		}
		chunk.WriteString(cluster)
		width += cw
	}
	flush()
	return columns
}

func writeOSC66(b *strings.Builder, meta, text string) {
	b.WriteString("\x1b]66;")
	b.WriteString(meta)
	b.WriteByte(';')
	b.WriteString(text)
	b.WriteString(osc66ST)
}

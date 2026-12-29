package ui

// In-document navigation for the pager: search, go to line and heading jumps.
// All line numbers here are lines of the rendered content.

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"charm.land/glow/v3/utils"
	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
)

const (
	promptSearch = '/'
	promptGoto   = ':'
)

// textSizing matches a kitty OSC 66 sequence. Its payload is visible text that
// ANSI strippers would throw away.
var textSizing = regexp.MustCompile("\x1b\\]66;[^;]*;([^\x1b\x07]*)(?:\x1b\\\\|\x07)")

var headingKeyNoise = strings.NewReplacer(" ", "", "\u00a0", "", "*", "", "_", "", "`", "", "~", "")

type match struct{ line, start, end int } // start and end are cell columns

type heading struct {
	line, level int
	title       string
}

func plainLines(content string) []string {
	return strings.Split(xansi.Strip(textSizing.ReplaceAllString(content, "$1")), "\n")
}

// hasGutter reports whether glamourRender prefixed the lines with numbers.
func (m pagerModel) hasGutter() bool {
	return m.common.cfg.GlamourEnabled &&
		(m.common.cfg.ShowLineNumbers || !utils.IsMarkdownFile(m.currentDocument.Note))
}

// findMatches returns every case-insensitive literal occurrence of the query.
func (m pagerModel) findMatches() []match {
	if m.query == "" {
		return nil
	}
	re := regexp.MustCompile("(?i)" + regexp.QuoteMeta(m.query))
	gutter := 0
	if m.hasGutter() {
		gutter = lineNumberWidth
	}
	var matches []match
	for i, line := range plainLines(m.content) {
		for _, loc := range re.FindAllStringIndex(line, -1) {
			start := xansi.StringWidth(line[:loc[0]])
			if start < gutter {
				continue
			}
			matches = append(matches, match{i, start, start + xansi.StringWidth(line[loc[0]:loc[1]])})
		}
	}
	return matches
}

// highlight puts the content with the current matches highlighted on screen.
func (m *pagerModel) highlight() {
	if len(m.matches) == 0 {
		m.viewport.SetContent(m.content)
		return
	}
	lines := strings.Split(m.content, "\n")
	ranges := map[int][]lipgloss.Range{}
	for i, hit := range m.matches {
		style := lipgloss.NewStyle().Reverse(true)
		if i == m.matchIndex {
			style = style.Foreground(m.common.styles.fuchsia)
		}
		ranges[hit.line] = append(ranges[hit.line], lipgloss.NewRange(hit.start, hit.end, style))
	}
	for i, r := range ranges {
		// shortcut: text-sized headings are jumped to but not highlighted,
		// because StyleRanges would drop their text.
		if !strings.Contains(lines[i], "\x1b]66;") {
			lines[i] = lipgloss.StyleRanges(lines[i], r...)
		}
	}
	m.viewport.SetContent(strings.Join(lines, "\n"))
}

// selectMatch makes the given match current, wrapping around, and scrolls to it.
func (m *pagerModel) selectMatch(i int) {
	if len(m.matches) == 0 {
		return
	}
	m.matchIndex = (i + len(m.matches)) % len(m.matches)
	m.highlight()
	line := m.matches[m.matchIndex].line
	if line < m.viewport.YOffset() || line >= m.viewport.YOffset()+m.viewport.Height() {
		m.viewport.SetYOffset(line)
	}
}

func (m *pagerModel) clearSearch() {
	m.query, m.matches, m.matchIndex = "", nil, 0
	m.highlight()
}

// updatePrompt handles a key pressed while a prompt is open.
func (m *pagerModel) updatePrompt(key, typed string) pagerStatusMessage {
	switch key {
	case keyEsc:
		m.prompt = 0
	case "backspace":
		if r := []rune(m.input); len(r) > 0 {
			m.input = string(r[:len(r)-1])
		} else {
			m.prompt = 0
		}
	case keyEnter:
		prompt := m.prompt
		m.prompt = 0
		if m.input == "" {
			break
		}
		if prompt == promptCopy {
			return m.copyCodeBlock(m.input)
		}
		if prompt == promptGoto {
			if !m.gotoTarget(m.input) {
				return pagerStatusMessage{"Not a line number or percentage: " + m.input, true}
			}
			break
		}
		m.query = m.input
		m.matches = m.findMatches()
		if len(m.matches) == 0 {
			m.clearSearch()
			return pagerStatusMessage{"No matches: " + m.input, true}
		}
		first := 0
		for i, hit := range m.matches {
			if hit.line >= m.viewport.YOffset() {
				first = i
				break
			}
		}
		m.selectMatch(first)
	default:
		m.input += typed
	}
	return pagerStatusMessage{}
}

// gotoTarget scrolls to "42" (a line) or "50%".
func (m *pagerModel) gotoTarget(target string) bool {
	number, percent := strings.CutSuffix(strings.TrimSpace(target), "%")
	n, err := strconv.Atoi(number)
	if err != nil || n < 0 {
		return false
	}
	if percent {
		last := max(0, m.viewport.TotalLineCount()-m.viewport.Height())
		m.viewport.SetYOffset(int(math.Round(float64(min(n, 100)) / 100 * float64(last))))
	} else {
		m.viewport.SetYOffset(max(0, n-1))
	}
	return true
}

// findHeadings returns the document's headings and their rendered lines.
//
// shortcut: headings are found again by their text, so a paragraph that is
// exactly a later heading's text wins. Marking headings in glamour would fix it.
func findHeadings(markdown string, rendered []string, gutter bool) []heading {
	source := []byte(markdown)
	doc := goldmark.New(goldmark.WithExtensions(extension.GFM)).Parser().Parse(text.NewReader(source))

	keys := make([]string, len(rendered))
	for i, line := range rendered {
		if gutter {
			line = xansi.TruncateLeft(line, lineNumberWidth, "")
		}
		line = strings.TrimLeft(strings.TrimSpace(line), "#")
		keys[i] = strings.ToLower(headingKeyNoise.Replace(line))
	}

	var found []heading
	next := 0
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		node, ok := n.(*ast.Heading)
		if !ok || !entering {
			return ast.WalkContinue, nil
		}
		var title strings.Builder
		link := false
		_ = ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
			if !entering {
				return ast.WalkContinue, nil
			}
			switch c := c.(type) {
			case *ast.Text:
				title.Write(c.Segment.Value(source))
			case *ast.String:
				title.Write(c.Value)
			case *ast.Link:
				link = true
			}
			return ast.WalkContinue, nil
		})
		want := strings.ToLower(headingKeyNoise.Replace(title.String()))
		if want == "" {
			return ast.WalkSkipChildren, nil
		}
		for i := next; i < len(keys); i++ {
			if keys[i] == "" {
				continue
			}
			// A long heading wraps over several lines; a link may be
			// followed by its URL.
			joined := keys[i]
			// Text-sized headings leave a blank line between the parts.
			for j := i + 1; j < len(keys) && len(joined) < len(want) && strings.HasPrefix(want, joined); j++ {
				joined += keys[j]
			}
			if joined == want || link && strings.HasPrefix(joined, want) {
				found = append(found, heading{i, node.Level, strings.TrimSpace(title.String())})
				next = i + 1
				break
			}
		}
		return ast.WalkSkipChildren, nil
	})
	return found
}

// jumpHeading scrolls to the next (dir > 0) or previous heading.
func (m *pagerModel) jumpHeading(dir int) {
	lines := make([]int, len(m.headings))
	for i, h := range m.headings {
		lines[i] = h.line
	}
	m.jumpTo(lines, dir)
}

// jumpTo scrolls to the next (dir > 0) or previous of the ascending lines.
func (m *pagerModel) jumpTo(lines []int, dir int) {
	y := m.viewport.YOffset()
	target := -1
	for _, line := range lines {
		if dir > 0 && line > y {
			target = line
			break
		}
		if dir < 0 && line < y {
			target = line
		}
	}
	if target >= 0 {
		m.viewport.SetYOffset(target)
	}
}

package ui

// The table of contents sidebar. It sits to the left of the document so that
// no document line has to be measured, which text-sized headings and image
// placeholders would get wrong.

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/glow/v3/utils"
	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"
)

// tocMinScreenWidth is the narrowest screen that fits the sidebar.
const tocMinScreenWidth = 60

// tocWidth is the number of columns the sidebar takes, 0 when it's not shown.
func (m pagerModel) tocWidth() int {
	if !m.tocOpen || m.common.width < tocMinScreenWidth {
		return 0
	}
	return max(20, min(40, m.common.width/4))
}

// currentHeading is the index of the heading being read.
func (m pagerModel) currentHeading() int {
	current := 0
	for i, h := range m.headings {
		if h.line <= m.viewport.YOffset() {
			current = i
		}
	}
	return current
}

// setTOC opens or closes the sidebar, re-rendering the document to the width
// that is left for it.
func (m *pagerModel) setTOC(open bool) tea.Cmd {
	if open {
		switch {
		case m.common.width < tocMinScreenWidth:
			return m.showStatusMessage(pagerStatusMessage{"Window too narrow for contents", true})
		case len(m.headings) == 0:
			return m.showStatusMessage(pagerStatusMessage{"No headings", true})
		}
		m.tocSelected = m.currentHeading()
	}
	m.tocOpen, m.tocFocus = open, open
	m.setSize(m.common.width, m.common.height)
	m.remoteImagesPass++ // images being fetched for the old width are stale
	return renderWithGlamour(*m, string(utils.RemoveFrontmatter([]byte(m.currentDocument.Body))))
}

// selectHeading scrolls the document to the given heading.
func (m *pagerModel) selectHeading(i int) {
	m.tocSelected = max(0, min(i, len(m.headings)-1))
	if len(m.headings) > 0 {
		m.viewport.SetYOffset(m.headings[m.tocSelected].line)
	}
}

// updateTOC handles the keys of a focused sidebar. Any other key gives the
// focus back to the document and reports false, so the pager handles it.
func (m *pagerModel) updateTOC(key string) bool {
	switch key {
	case "j", keyDown:
		m.selectHeading(m.tocSelected + 1)
	case "k", "up":
		m.selectHeading(m.tocSelected - 1)
	case "g", keyHome:
		m.selectHeading(0)
	case "G", keyEnd:
		m.selectHeading(len(m.headings) - 1)
	case keyEnter:
		m.selectHeading(m.tocSelected)
		m.tocFocus = false
	case keyTab:
		m.tocFocus = false
	default:
		m.tocFocus = false
		return false
	}
	return true
}

// withTOC puts the sidebar next to the document.
func (m pagerModel) withTOC(content string) string {
	width := m.tocWidth()
	if width == 0 {
		return content
	}
	inner := width - 2 // the border and a space before the document
	rows := m.viewport.Height()

	selected := m.currentHeading()
	if m.tocFocus {
		selected = m.tocSelected
	}
	// Scroll the list to keep the selected entry visible, below the title.
	first := max(0, min(selected-(rows-1)/2, len(m.headings)-(rows-1)))

	top := 6
	for _, h := range m.headings {
		top = min(top, h.level)
	}

	lines := strings.Split(content, "\n")
	for row := range lines {
		text, style := "", lipgloss.NewStyle()
		switch i := first + row - 1; {
		case row == 0:
			text, style = " Contents", style.Bold(true).Foreground(m.common.styles.fuchsia)
		case row < rows && i < len(m.headings):
			text = " " + strings.Repeat("  ", m.headings[i].level-top) + m.headings[i].title
			if i == selected {
				style = style.Bold(true).Foreground(m.common.styles.fuchsia).Reverse(m.tocFocus)
			}
		}
		text = xansi.Truncate(text, inner, ellipsis)
		text += strings.Repeat(" ", max(0, inner-xansi.StringWidth(text)))
		lines[row] = style.Render(text) + "│ " + lines[row]
	}
	return strings.Join(lines, "\n")
}

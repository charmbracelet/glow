package ui

import (
	"bytes"
	"sort"
	"strings"
	"unicode"

	"charm.land/bubbles/v2/viewport"
	"github.com/charmbracelet/x/ansi"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
)

const minSplitWidth = 80

type sourcePane struct {
	viewport.Model
	headings []int
}

func (m *pagerModel) activeViewport() *viewport.Model {
	if m.source.Width() > 0 && m.focusSource {
		return &m.source.Model
	}
	return &m.viewport
}

// Mark the start of each rendered heading with a zero-width marker. Matching
// headings by order works even when titles repeat or contain inline markup.
const headingMarker = "\x1b]6667;1\x1b\\"

// Strip markers before the content reaches the terminal.
func renderedHeadings(lines []string) []int {
	var rows []int
	for i, line := range lines {
		if strings.Contains(line, headingMarker) {
			rows = append(rows, i)
			lines[i] = strings.ReplaceAll(line, headingMarker, "")
		}
	}
	return rows
}

// Parse the same block syntax as Glamour so that Setext headings count and
// heading-like lines in fenced code blocks do not.
func sourceHeadings(body []byte) []int {
	md := goldmark.New(goldmark.WithExtensions(extension.Table, extension.DefinitionList))
	doc := md.Parser().Parse(text.NewReader(body))
	var rows []int
	pos, row := 0, 0
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering && n.Kind() == ast.KindHeading && n.Pos() >= pos {
			start := n.Pos()
			row += bytes.Count(body[pos:start], []byte("\n"))
			rows = append(rows, row)
			pos = start
		}
		return ast.WalkContinue, nil
	})
	return rows
}

func newSourcePane(body string, width int) sourcePane {
	s := sourcePane{
		Model:    viewport.New(viewport.WithWidth(width)),
		headings: sourceHeadings([]byte(body)),
	}
	// Show markup as plain text. Never send escape sequences from a file
	// to the terminal, and keep indentation visible when wrapping.
	body = strings.ReplaceAll(body, "\t", "    ")
	body = strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, body)
	lines := make([]string, 0, strings.Count(body, "\n")+1)
	next := 0
	for i, line := range strings.Split(body, "\n") {
		if next < len(s.headings) && i == s.headings[next] {
			s.headings[next] = len(lines)
			next++
		}
		lines = append(lines, strings.Split(ansi.Hardwrap(line, s.Width(), true), "\n")...)
	}
	s.SetContentLines(lines)
	return s
}

func (m *pagerModel) section() int {
	return sort.SearchInts(m.headings, m.viewport.YOffset()+1) - 1
}

func (m *pagerModel) alignSource() {
	if m.source.Width() == 0 {
		return
	}
	if i := m.section(); i >= 0 && i < len(m.source.headings) {
		m.source.SetYOffset(m.source.headings[i])
	} else if len(m.headings) == 0 && !m.viewport.AtTop() {
		// Without headings, approximate the same position in the document.
		m.source.SetYOffset(int(m.viewport.ScrollPercent() * float64(m.source.TotalLineCount()-m.source.Height())))
	} else {
		m.source.GotoTop()
	}
}

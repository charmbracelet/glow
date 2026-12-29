package ui

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func navPager(t *testing.T, body string) pagerModel {
	t.Helper()
	// The first render caches this process-wide; match TestGlamourRenderTextSizing,
	// which also covers navigating text-sized headings.
	t.Setenv("GLOW_TEXT_SIZING", "on")
	common := &commonModel{width: 80, height: 14, styles: newStyles(true)}
	common.cfg.GlamourEnabled = true
	common.cfg.GlamourStyle = "dark"
	common.cfg.GlamourMaxWidth = 80
	m := newPagerModel(common)
	m.setSize(common.width, common.height)
	m.currentDocument = markdown{Note: "a.md", Body: body}
	out, _, err := glamourRender(m, body, false)
	if err != nil {
		t.Fatal(err)
	}
	m.setContent(out)
	return m
}

func press(m pagerModel, keys ...string) pagerModel {
	for _, k := range keys {
		msg := tea.KeyPressMsg{Code: []rune(k)[0], Text: k}
		switch k {
		case keyEnter:
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case keyEsc:
			msg = tea.KeyPressMsg{Code: tea.KeyEsc}
		}
		m, _ = m.update(msg)
	}
	return m
}

func typed(s string) []string { return append(strings.Split(s, ""), keyEnter) }

var navDoc = "# Title\n\nintro Needle\n\n" + strings.Repeat("filler\n\n", 20) +
	"## Second **bold** `code`\n\n中文 needle\n\n" + strings.Repeat("filler\n\n", 20) +
	"## Third\n\n" + strings.Repeat("tail\n\n", 20)

func lineAtTop(m pagerModel) string {
	return strings.TrimSpace(plainLines(m.content)[m.viewport.YOffset()])
}

func TestSearch(t *testing.T) {
	m := press(navPager(t, navDoc), typed("/needle")...)
	if len(m.matches) != 2 || m.matchIndex != 0 {
		t.Fatalf("matches=%v index=%d", m.matches, m.matchIndex)
	}
	m = press(m, "n")
	if m.matchIndex != 1 || !strings.Contains(lineAtTop(m), "中文 needle") {
		t.Fatalf("index=%d top=%q", m.matchIndex, lineAtTop(m))
	}
	// Highlighting must not alter the text, wide runes included.
	if !slices.Equal(plainLines(m.viewport.GetContent()), plainLines(m.content)) {
		t.Fatal("highlighting changed the text")
	}
	if m = press(m, "n"); m.matchIndex != 0 {
		t.Fatalf("no wrap: %d", m.matchIndex)
	}
	m.clearSearch()
	if m.viewport.GetContent() != m.content {
		t.Fatal("highlights not cleared")
	}
	if m = press(m, typed("/absent")...); m.query != "" || !strings.Contains(m.statusMessage, "No matches") {
		t.Fatalf("query=%q status=%q", m.query, m.statusMessage)
	}
}

func TestPromptCancelAndGoto(t *testing.T) {
	m := press(navPager(t, navDoc), "/", "q", keyEsc)
	if m.prompt != 0 || m.query != "" {
		t.Fatalf("prompt=%q query=%q", m.prompt, m.query)
	}
	if m = press(m, typed(":10")...); m.viewport.YOffset() != 9 {
		t.Fatalf("line: %d", m.viewport.YOffset())
	}
	if m = press(m, typed(":100%")...); !m.viewport.AtBottom() {
		t.Fatal("not at bottom")
	}
	if m = press(m, typed(":0")...); !m.viewport.AtTop() {
		t.Fatal("not at top")
	}
	if m = press(m, typed(":x")...); !strings.Contains(m.statusMessage, "Not a line") {
		t.Fatalf("status=%q", m.statusMessage)
	}
}

func TestHeadingJump(t *testing.T) {
	long := "## A very long heading that has to wrap because it is wider than the eighty column viewport for sure"
	m := navPager(t, navDoc+long+"\n\n"+strings.Repeat("end\n\n", 20))
	var tops []string
	for range 4 {
		m = press(m, "]")
		tops = append(tops, lineAtTop(m))
	}
	for i, want := range []string{"Title", "Second", "Third", "A very"} {
		if !strings.Contains(tops[i], want) {
			t.Fatalf("jump %d: %q, want %q", i, tops[i], want)
		}
	}
	if m = press(m, "["); !strings.Contains(lineAtTop(m), "Third") {
		t.Fatalf("back: %q", lineAtTop(m))
	}
}

func TestHelpFitsScreen(t *testing.T) {
	m := navPager(t, navDoc)
	m.common.height = 24
	m.setSize(80, 24)
	m = press(m, "?")
	view := m.View()
	if got := strings.Count(view, "\n") + 1; got != 24 || !strings.Contains(view, "next/prev heading") {
		t.Fatalf("view has %d lines", got)
	}
}

func TestHeadingLines(t *testing.T) {
	doc := "Usage notes\n\n# Usage\n\n## Wrapped heading here\n\n## [Docs](http://x.y)\n\n```sh\n# not a heading\n```\n"
	rendered := []string{"Usage notes", "", " Usage ", "## Wrapped heading", "here", "## Docs http://x.y", "# not a heading"}
	if got := headingLines(doc, rendered, false); !slices.Equal(got, []int{2, 3, 5}) {
		t.Fatalf("got %v", got)
	}
}

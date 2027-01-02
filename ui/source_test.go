package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func sourceTestPager(t *testing.T, body string) pagerModel {
	t.Helper()
	common := &commonModel{
		cfg:    Config{GlamourEnabled: true, GlamourStyle: "dark", GlamourMaxWidth: 100},
		styles: newStyles(true),
		width:  112, height: 12,
	}
	m := newPagerModel(common)
	t.Cleanup(func() {
		if m.watcher != nil {
			_ = m.watcher.Close()
		}
	})
	m.setDocument(markdown{Note: "sample.md", Body: body})
	m.setSize(common.width, common.height)
	m, _ = m.update(renderWithGlamour(m, body)())
	return m
}

func toggleSource(t *testing.T, m pagerModel) pagerModel {
	t.Helper()
	m, cmd := m.update(tea.KeyPressMsg{Code: 's', Text: "s"})
	if cmd == nil {
		t.Fatal("s did not reflow the document")
	}
	msg := cmd()
	if _, ok := msg.(contentRenderedMsg); !ok {
		t.Fatalf("expected rendered document, got %T", msg)
	}
	m, _ = m.update(msg)
	return m
}

func TestPagerToggleSource(t *testing.T) {
	const body = "# First\n\nA **bright** day.\n\n- a list\n"
	m := sourceTestPager(t, body)
	original := ansi.Strip(m.View())
	if strings.Contains(original, "**bright**") || !strings.Contains(original, "A bright day.") {
		t.Fatalf("expected rendered preview by default, got %q", original)
	}
	m = toggleSource(t, m)
	view := ansi.Strip(m.View())
	if !strings.Contains(view, "A **bright** day.") || !strings.Contains(view, "A bright day.") {
		t.Fatalf("expected both source and preview, got %q", view)
	}
	m = toggleSource(t, m)
	if ansi.Strip(m.View()) != original || m.currentDocument.Body != body {
		t.Fatal("toggling source changed the document or the original view")
	}
}

func TestSourceSection(t *testing.T) {
	const title = "Repeated *title*"
	// The document reflows when the pane opens. Titles alone are ambiguous,
	// and the heading inside the fence must not count.
	body := "# " + title + "\n\n~~~\n## a code example\n~~~\n\n" +
		strings.Repeat("中文 and a long line that has to wrap in a smaller terminal.\n\n", 8) +
		title + "\n---\n\n| color | fruit |\n| --- | --- |\n| red | apple |\n\n" +
		strings.Repeat("Details.\n\n", 12) + "### Next\n\n" + strings.Repeat("Text.\n\n", 12)
	m := sourceTestPager(t, body)
	if len(m.headings) != 3 {
		t.Fatalf("got rendered headings %v", m.headings)
	}
	if strings.Contains(m.View(), headingMarker) {
		t.Fatal("heading marker leaked to the terminal")
	}
	atTable := m.headings[1] + 2
	m.viewport.SetYOffset(atTable)
	m = toggleSource(t, m)
	if m.viewport.YOffset() != m.headings[1]+2 {
		t.Fatalf("lost reading position after reflow: %d, headings %v", m.viewport.YOffset(), m.headings)
	}
	if !strings.HasPrefix(m.source.View(), title) || !strings.Contains(m.source.View(), "| red | apple |") {
		t.Fatalf("expected source at the second heading, got %q", m.source.View())
	}
	m = toggleSource(t, m)
	if m.viewport.YOffset() != atTable {
		t.Fatal("lost reading position on closing source")
	}
	m = toggleSource(t, m)
	m, _ = m.update(tea.KeyPressMsg{Code: 'G', Text: "G"})
	if !strings.HasPrefix(m.source.View(), "### Next") {
		t.Fatalf("expected source to follow preview to next section, got %q", m.source.View())
	}
}

func TestSourceFocusAndSize(t *testing.T) {
	m := toggleSource(t, sourceTestPager(t, "# Heading\n\n"+strings.Repeat("**Text**.\n\n", 28)))
	m, _ = m.update(tea.KeyPressMsg{Code: tea.KeyTab})
	m, _ = m.update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	if !m.viewport.AtTop() || m.source.YOffset() != 1 {
		t.Fatal("scrolling the source also moved the preview or did not move the source")
	}
	m, _ = m.update(tea.KeyPressMsg{Code: 'G', Text: "G"})
	if !m.viewport.AtTop() || !m.source.AtBottom() {
		t.Fatal("G should operate on the focused pane")
	}
	m, _ = m.update(tea.KeyPressMsg{Code: '?', Text: "?"})
	if got := strings.Count(m.View(), "\n") + 1; got != m.common.height || !strings.Contains(m.View(), "toggle source") {
		t.Fatalf("help does not fit the terminal: got %d lines", got)
	}
	m, _ = m.update(tea.KeyPressMsg{Code: '?', Text: "?"})
	for _, width := range []int{minSplitWidth - 1, minSplitWidth, minSplitWidth + 1} {
		m.common.width = width
		m.setSize(width, m.common.height)
		var cmd tea.Cmd
		m, cmd = m.update(tea.WindowSizeMsg{Width: width, Height: m.common.height})
		m, _ = m.update(cmd())
		if strings.Contains(m.View(), "**Text**") != (width >= minSplitWidth) {
			t.Fatalf("unexpected source visibility at width %d", width)
		}
		for _, line := range strings.Split(m.View(), "\n") {
			if got := ansi.StringWidth(line); got != width {
				t.Fatalf("line width %d, want %d, line %q", got, width, line)
			}
		}
	}
	m.unload()
	if m.showSource || m.viewport.Width() != m.common.width || m.source.GetContent() != "" {
		t.Fatal("split view leaked into the next document")
	}
}

func TestSourcePlainText(t *testing.T) {
	const body = "# One\r\n\r\n\ttext \x1b[31mcolor\x1b[0m\x07\r\n"
	m := toggleSource(t, sourceTestPager(t, body))
	if got := m.source.GetContent(); !strings.Contains(got, "    text ") || strings.ContainsAny(got, "\x1b\x07\t\r") {
		t.Fatalf("unexpected terminal control characters or indentation in %q", got)
	}
	newBody := "# Changed\n\nA **different** document."
	m.setDocument(markdown{Note: "sample.md", Body: newBody})
	m, _ = m.update(renderWithGlamour(m, newBody)())
	if m.source.GetContent() != newBody {
		t.Fatalf("source failed to reload: %q", m.source.GetContent())
	}
}

func TestSourceReflow(t *testing.T) {
	m := sourceTestPager(t, "## Heading\n\n**First**\n")
	m.currentDocument.localPath = "sample.md"
	m.watching = true
	m, open := m.update(tea.KeyPressMsg{Code: 's', Text: "s"})
	if strings.Contains(m.View(), "tab Switch") {
		t.Fatal("split layout shown before the preview was reflowed")
	}
	m, closePane := m.update(tea.KeyPressMsg{Code: 's', Text: "s"})
	m, cmd := m.update(closePane())
	if cmd != nil {
		t.Fatal("changing layout scheduled another file watcher")
	}
	m, _ = m.update(open())
	if m.source.Width() != 0 || strings.Contains(m.View(), "**First**") {
		t.Fatal("a delayed render reopened the source pane")
	}
	m = toggleSource(t, m)
	if strings.Contains(m.View(), "\x1b]66;") || !strings.Contains(ansi.Strip(m.viewport.View()), "Heading") {
		t.Fatal("scaled headings can overflow the preview and shift the divider")
	}
}

func TestSourceOnlyForRenderedMarkdown(t *testing.T) {
	m := sourceTestPager(t, "some text")
	for _, cfg := range []struct {
		note    string
		enabled bool
	}{{"code.go", true}, {"file.md", false}} {
		m.currentDocument.Note = cfg.note
		m.common.cfg.GlamourEnabled = cfg.enabled
		next, cmd := m.update(tea.KeyPressMsg{Code: 's', Text: "s"})
		if cmd != nil || next.showSource {
			t.Errorf("source requested for %s (Glamour enabled: %v)", cfg.note, cfg.enabled)
		}
	}
}

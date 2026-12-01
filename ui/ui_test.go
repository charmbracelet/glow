package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestSpaceOpensDocumentWhileBrowsing(t *testing.T) {
	m := newModel(Config{Path: t.TempDir()}, "").(model)
	m.stash.markdowns = []*markdown{{}}
	m.stash.updatePagination()

	stash, _ := m.stash.update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if stash.viewState != stashStateLoadingDocument {
		t.Fatal("pressing space should open the selected document")
	}
}

func TestNewModelLoadsDocumentBody(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.md")
	if err := os.WriteFile(path, []byte("# Hello\n\nSome text here.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := newModel(Config{Path: path}, "").(model)
	if m.state != stateShowDocument {
		t.Fatalf("expected stateShowDocument, got %s", m.state)
	}
	if !strings.Contains(m.pager.currentDocument.Body, "Some text") {
		t.Errorf("expected document body to be loaded, got %q", m.pager.currentDocument.Body)
	}
}

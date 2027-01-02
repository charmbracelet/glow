package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestGlamourRenderTextSizing(t *testing.T) {
	t.Setenv("GLOW_TEXT_SIZING", "on")

	common := &commonModel{
		cfg: Config{
			GlamourEnabled:  true,
			GlamourStyle:    "dark",
			GlamourMaxWidth: 80,
		},
		styles: newStyles(true),
		width:  80,
		height: 24,
	}
	m := newPagerModel(common)
	m.currentDocument = markdown{Note: "test.md"}
	m.setSize(80, 24)

	out, _, err := glamourRender(m, "# Hello\n\n## World\n", false)
	if err != nil {
		t.Fatal(err)
	}
	// The dark style's H1 has a background color, which renders broken when
	// scaled, so it is left at normal size.
	if strings.Contains(out, "\x1b]66;s=3;") {
		t.Errorf("expected H1 with background to not be scaled, got %q", out)
	}
	if !strings.Contains(out, "Hello") {
		t.Errorf("expected H1 text in pager output, got %q", out)
	}
	if !strings.Contains(out, "\x1b]66;s=2;World\x1b\\") {
		t.Errorf("expected H2 at 2x scale in pager output, got %q", out)
	}
	if strings.Contains(out, "\x1b]6666;") {
		t.Errorf("expected no leftover markers in pager output, got %q", out)
	}
}

// runCmds runs the command, and the ones batched in it, in the background like
// bubbletea does, and sends the reloads they ask for to the channel.
func runCmds(cmd tea.Cmd, reloads chan<- struct{}) {
	if cmd == nil {
		return
	}
	go func() {
		switch msg := cmd().(type) {
		case tea.BatchMsg:
			for _, cmd := range msg {
				runCmds(cmd, reloads)
			}
		case reloadMsg:
			reloads <- struct{}{}
		}
	}()
}

func TestPagerReloadsAfterSwitchingDocuments(t *testing.T) {
	dir := t.TempDir()
	first, second := filepath.Join(dir, "first.md"), filepath.Join(dir, "second.md")
	// Replace the file, as that is a single event.
	save := func(path string) {
		t.Helper()
		tmp := filepath.Join(t.TempDir(), "tmp.md")
		if err := os.WriteFile(tmp, []byte("# Hello"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, path); err != nil {
			t.Fatal(err)
		}
	}
	save(first)
	save(second)

	m := newPagerModel(&commonModel{width: 80, height: 24})
	t.Cleanup(func() { _ = m.watcher.Close() })
	reloads := make(chan struct{}, 100)
	render := func() {
		t.Helper()
		var cmd tea.Cmd
		m, cmd = m.update(contentRenderedMsg{content: "Hello"})
		runCmds(cmd, reloads)
		for deadline := time.Now().Add(5 * time.Second); len(m.watcher.WatchList()) == 0; {
			if time.Now().After(deadline) {
				t.Fatal("the document is not being watched")
			}
			time.Sleep(time.Millisecond)
		}
	}

	// Every resize renders the document again.
	m.currentDocument = markdown{localPath: first}
	for range 5 {
		render()
	}
	m.unload()

	m.currentDocument = markdown{localPath: second}
	for i := range 5 {
		render()
		save(second)
		select {
		case <-reloads:
		case <-time.After(5 * time.Second):
			t.Fatalf("change %d did not reload the document", i+1)
		}
	}
}

func TestPagerReloadsAfterFileWasMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.md")
	m := newPagerModel(&commonModel{width: 80, height: 24})
	t.Cleanup(func() { _ = m.watcher.Close() })
	m.currentDocument = markdown{localPath: path}

	// The file is gone by the time it is reloaded, e.g. when switching between
	// git branches.
	m, _ = m.update(contentRenderedMsg{content: "Hello"})
	m, cmd := m.update(reloadMsg{})
	msg := cmd()
	if _, ok := msg.(errMsg); !ok {
		t.Fatalf("expected the reload to fail, got %T", msg)
	}
	_, cmd = m.update(msg)
	reloads := make(chan struct{}, 100)
	runCmds(cmd, reloads)

	for deadline := time.Now().Add(5 * time.Second); len(m.watcher.WatchList()) == 0; {
		if time.Now().After(deadline) {
			t.Fatal("the document is not being watched")
		}
		time.Sleep(time.Millisecond)
	}
	if err := os.WriteFile(path, []byte("# Hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reloads:
	case <-time.After(5 * time.Second):
		t.Fatal("the document did not reload when the file came back")
	}
}

func TestPagerStopsWatchingClosedDocument(t *testing.T) {
	m := newPagerModel(&commonModel{width: 80, height: 24})
	t.Cleanup(func() { _ = m.watcher.Close() })
	m.currentDocument = markdown{localPath: filepath.Join(t.TempDir(), "test.md")}

	cmd := m.startWatching()
	done := make(chan struct{})
	go func() {
		cmd()
		close(done)
	}()
	m.unload()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the closed document is still being watched")
	}
}

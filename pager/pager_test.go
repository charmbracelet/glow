package pager

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/glow/v3/media"
)

func makeSamplePNG(t *testing.T, dir, name string, w, h int) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8(x * 255 / max(1, w-1)),
				G: uint8(y * 255 / max(1, h-1)),
				B: 160,
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestViewportPixelClippingSixel(t *testing.T) {
	dir := t.TempDir()
	makeSamplePNG(t, dir, "chart.png", 400, 200) // 20 rows tall at cellH=10, or 10 rows at cellH=20

	pl, _, err := media.LoadPixelPlacement("chart.png", "Chart", "", media.ImageOptions{
		BaseDir:          dir,
		MaxWidth:         100,
		MaxHeight:        30,
		Style:            "tokyo-night",
		Protocol:         media.ProtocolSixel,
		BuiltinPagerMode: true,
		IsTTY:            true,
		CellW:            10,
		CellH:            20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if pl.PxW != 400 || pl.PxH != 200 || pl.Rows != 10 {
		t.Fatalf("unexpected placement geometry: %+v", pl)
	}

	// Build a 40-line document with the 10-row image placed at lines 10..19
	lines := make([]string, 40)
	for i := range lines {
		lines[i] = "  line content"
	}
	pl.StartLine = 10
	pl.ColOffset = 2

	st := newPagerState(Options{
		Title:      "doc.md",
		Content:    strings.Join(lines, "\n"),
		Placements: []*media.PixelPlacement{pl},
		Style:      "tokyo-night",
		Protocol:   media.ProtocolSixel,
	}, 80, 16) // viewH = 15 rows (lines 0..14 visible initially)

	// 1. Initial top=0: visible viewport is lines 0..14 -> only top 5 rows (100px) of image visible at screen row 11!
	frame1 := st.renderFrame()
	if !strings.Contains(frame1, "\x1b[11;3H\x1bP0;1;0q\"1;1;400;100") {
		t.Errorf("expected bottom-clipped 400x100 Sixel at row 11 col 3, got:\n%q", frame1[:min(600, len(frame1))])
	}
	if !strings.Contains(frame1, "SIXEL") {
		t.Errorf("expected SIXEL badge in status bar")
	}

	// 2. Scroll to top=5: visible lines 5..19 -> entire 400x200 image visible at screen row 6!
	st.scrollTo(5)
	frame2 := st.renderFrame()
	if !strings.Contains(frame2, "\x1b[6;3H\x1bP0;1;0q\"1;1;400;200") {
		t.Errorf("expected full 400x200 Sixel at row 6 col 3")
	}

	// 3. Scroll to top=14: visible lines 14..28 -> top 4 rows clipped, bottom 6 rows (120px) visible at screen row 1!
	st.scrollTo(14)
	frame3 := st.renderFrame()
	if !strings.Contains(frame3, "\x1b[1;3H\x1bP0;1;0q\"1;1;400;120") {
		t.Errorf("expected top-clipped 400x120 Sixel at row 1 col 3")
	}

	// 4. Scroll to top=22: image completely off-screen above -> NO Sixel emitted!
	st.scrollTo(22)
	frame4 := st.renderFrame()
	if strings.Contains(frame4, "\x1bP0;1;0q") {
		t.Errorf("expected no Sixel when image is scrolled completely off-screen")
	}

	// 5. Shrink window width to 24 cols -> horizontal pixel crop (24-2)*10 = 220px!
	st.cols = 24
	st.scrollTo(5)
	frame5 := st.renderFrame()
	if !strings.Contains(frame5, "\x1b[6;3H\x1bP0;1;0q\"1;1;220;200") {
		t.Errorf("expected horizontally cropped 220x200 Sixel on narrow window")
	}
}

func TestPagerNavigationAndSearch(t *testing.T) {
	lines := []string{
		"Header Line",
		"Alpha beta",
		"Gamma delta",
		"Alpha second",
		"Omega end",
		"Footer line",
	}
	st := newPagerState(Options{
		Title:    "test.md",
		Content:  strings.Join(lines, "\n"),
		Protocol: media.ProtocolKitty,
	}, 80, 4) // viewH = 3, maxTop = 3

	// Navigation
	if quit := st.handleKey(keyEvent{kind: keyRune, ch: 'j'}); quit || st.top != 1 {
		t.Fatalf("expected top=1 after j, got %d (quit=%v)", st.top, quit)
	}
	if quit := st.handleKey(keyEvent{kind: keyRune, ch: 'G'}); quit || st.top != 3 {
		t.Fatalf("expected top=3 after G, got %d", st.top)
	}
	if quit := st.handleKey(keyEvent{kind: keyRune, ch: 'g'}); quit || st.top != 0 {
		t.Fatalf("expected top=0 after g, got %d", st.top)
	}

	// Search /alpha<Enter>, then n
	st.handleKey(keyEvent{kind: keyRune, ch: '/'})
	for _, r := range "alpha" {
		st.handleKey(keyEvent{kind: keyRune, ch: r})
	}
	st.handleKey(keyEvent{kind: keyEnter})
	if len(st.matches) != 2 || st.top != 1 {
		t.Fatalf("expected 2 matches and top=1, got matches=%v top=%d", st.matches, st.top)
	}
	st.handleKey(keyEvent{kind: keyRune, ch: 'n'})
	if st.top != 3 {
		t.Fatalf("expected top=3 on next match, got %d", st.top)
	}

	// Quit
	if quit := st.handleKey(keyEvent{kind: keyRune, ch: 'q'}); !quit {
		t.Fatalf("expected q to quit")
	}
}

func TestParseKeyEvents(t *testing.T) {
	cases := []struct {
		in   []byte
		want keyKind
	}{
		{[]byte("\x1b[A"), keyUp},
		{[]byte("\x1b[B"), keyDown},
		{[]byte("\x1b[5~"), keyPageUp},
		{[]byte("\x1b[6~"), keyPageDown},
		{[]byte("\x1b[H"), keyHome},
		{[]byte("\x1b[F"), keyEnd},
		{[]byte("\x1b[<64;10;5M"), keyUp},
		{[]byte("\x1b[<65;10;5M"), keyDown},
		{[]byte{0x03}, keyCtrlC},
	}
	for _, tc := range cases {
		ev, n, ok := parseKeyEvent(tc.in)
		if !ok || n != len(tc.in) || ev.kind != tc.want {
			t.Errorf("parseKeyEvent(%q) = (%+v, %d, %v), want kind=%v", tc.in, ev, n, ok, tc.want)
		}
	}
}

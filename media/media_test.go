package media

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/glamour/v2"
	"charm.land/glow/v3/mermaid"
)

func makeTestPNG(w, h int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8(x * 255 / max(1, w-1)),
				G: uint8(y * 255 / max(1, h-1)),
				B: 180,
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func TestRenderImageProtocolsAndFormats(t *testing.T) {
	dir := t.TempDir()

	// PNG
	pngBytes := makeTestPNG(80, 40)
	pngPath := filepath.Join(dir, "sample.png")
	if err := os.WriteFile(pngPath, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	// JPEG
	img, _, _ := image.Decode(bytes.NewReader(pngBytes))
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	jpgPath := filepath.Join(dir, "sample.jpg")
	if err := os.WriteFile(jpgPath, jpgBuf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	// GIF
	var gifBuf bytes.Buffer
	if err := gif.Encode(&gifBuf, img, nil); err != nil {
		t.Fatal(err)
	}
	gifPath := filepath.Join(dir, "sample.gif")
	if err := os.WriteFile(gifPath, gifBuf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	// SVG
	svgData := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 120 60">
		<rect x="0" y="0" width="120" height="60" rx="8" fill="#1a1b26"/>
		<circle cx="35" cy="30" r="18" fill="#7aa2f7"/>
		<rect x="65" y="15" width="40" height="30" rx="4" fill="#9ece6a"/>
	</svg>`
	svgPath := filepath.Join(dir, "diagram.svg")
	if err := os.WriteFile(svgPath, []byte(svgData), 0o600); err != nil {
		t.Fatal(err)
	}

	// Test formats with halfblock
	for _, f := range []string{"sample.png", "sample.jpg", "sample.gif", "diagram.svg"} {
		out := RenderImage(f, "Test "+f, "", ImageOptions{
			BaseDir:  dir,
			MaxWidth: 80,
			Style:    "tokyo-night",
			Protocol: ProtocolHalfBlock,
		})
		if !strings.Contains(out, "\x1b[38;2;") && !strings.Contains(out, "\x1b[48;2;") {
			t.Errorf("%s: expected 24-bit truecolor ANSI output, got:\n%s", f, out)
		}
		if !strings.Contains(out, "Test "+f) {
			t.Errorf("%s: expected alt caption in output", f)
		}
	}

	// Test Data URI
	dataURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
	outData := RenderImage(dataURI, "Inline Data", "", ImageOptions{
		MaxWidth: 60,
		Style:    "dark",
		Protocol: ProtocolHalfBlock,
	})
	if !strings.Contains(outData, "Inline Data") || !strings.Contains(outData, "embedded image") {
		t.Errorf("data URI image render unexpected: %q", outData)
	}

	// Test Remote HTTP
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer srv.Close()
	outHTTP := RenderImage(srv.URL+"/logo.png", "Remote Logo", "", ImageOptions{
		MaxWidth: 60,
		Style:    "tokyo-night",
		Protocol: ProtocolHalfBlock,
	})
	if !strings.Contains(outHTTP, "Remote Logo") || !strings.Contains(outHTTP, "\x1b[38;2;") {
		t.Errorf("HTTP image render failed: %q", outHTTP)
	}

	// Test Sixel encoder (DCS P1;P2;P3 q with P2=1 transparent bottom band)
	outSixel := RenderImage("sample.png", "Sixel Img", "", ImageOptions{
		BaseDir:  dir,
		MaxWidth: 60,
		Style:    "tokyo-night",
		Protocol: ProtocolSixel,
	})
	if !strings.HasPrefix(outSixel, "\x1bP0;1;0q\"1;1;") || !strings.Contains(outSixel, "\x1b\\") {
		t.Errorf("expected valid Sixel DCS sequence, got prefix %q", outSixel[:min(30, len(outSixel))])
	}

	// Test Kitty encoder (with q=2 quiet flag)
	outKitty := RenderImage("sample.png", "Kitty Img", "", ImageOptions{
		BaseDir:  dir,
		MaxWidth: 60,
		Style:    "tokyo-night",
		Protocol: ProtocolKitty,
	})
	if !strings.HasPrefix(outKitty, "\x1b_Ga=T,f=100,q=2,") || !strings.Contains(outKitty, "\x1b\\") {
		t.Errorf("expected valid quiet Kitty APC sequence, got prefix %q", outKitty[:min(30, len(outKitty))])
	}

	// Test iTerm2 encoder
	outITerm := RenderImage("sample.png", "iTerm Img", "", ImageOptions{
		BaseDir:  dir,
		MaxWidth: 60,
		Style:    "tokyo-night",
		Protocol: ProtocolITerm2,
	})
	if !strings.HasPrefix(outITerm, "\x1b]1337;File=inline=1;") {
		t.Errorf("expected valid iTerm2 OSC 1337 sequence")
	}

	// Test ASCII/notty encoder (no ANSI escape sequences)
	outASCII := RenderImage("sample.png", "Plain Img", "", ImageOptions{
		BaseDir:  dir,
		MaxWidth: 60,
		Style:    "notty",
		Protocol: ProtocolAuto,
	})
	if strings.Contains(outASCII, "\x1b[") {
		t.Errorf("notty ASCII output must not contain ANSI escapes")
	}
	if !strings.Contains(outASCII, "[IMG] Plain Img") {
		t.Errorf("expected [IMG] caption in notty output, got:\n%s", outASCII)
	}

	// Test PagerMode auto protocol always picks HalfBlock (safe for less!)
	if got := ResolveProtocol(ImageOptions{Style: "tokyo-night", Protocol: ProtocolAuto, PagerMode: true, IsTTY: true}); got != ProtocolHalfBlock {
		t.Errorf("expected PagerMode auto protocol to be halfblock, got %q", got)
	}

	// Test missing file graceful fallback
	outMissing := RenderImage("does-not-exist.png", "Missing Chart", "", ImageOptions{
		BaseDir:  dir,
		MaxWidth: 60,
		Style:    "tokyo-night",
		Protocol: ProtocolHalfBlock,
	})
	if !strings.Contains(outMissing, "Missing Chart") || !strings.Contains(outMissing, "Image") {
		t.Errorf("expected graceful fallback box, got:\n%s", outMissing)
	}
}

func TestPreprocessAndSpliceWithGlamour(t *testing.T) {
	dir := t.TempDir()
	pngPath := filepath.Join(dir, "chart.png")
	if err := os.WriteFile(pngPath, makeTestPNG(64, 32), 0o600); err != nil {
		t.Fatal(err)
	}

	md := strings.Join([]string{
		"# Demo Document",
		"",
		"Normal paragraph with inline code `![not-image](chart.png)` that must stay code.",
		"",
		"```mermaid",
		"flowchart LR",
		"  A[App] -->|RPC| B[Engine]",
		"```",
		"",
		"![Performance Chart](chart.png)",
		"",
		"[![Linked Chart](chart.png)](https://example.com)",
		"",
		`<img src="chart.png" alt="HTML Chart" width="240" />`,
		"",
		"![Ref Chart][myimg]",
		"",
		"````markdown",
		"```mermaid",
		"graph TD",
		"  SHOULD_NOT_RENDER_AS_DIAGRAM --> STAY_RAW",
		"```",
		"````",
		"",
		"[myimg]: chart.png",
		"",
	}, "\n")

	pre := Preprocess(md, RenderOptions{
		BaseDir:       dir,
		MaxWidth:      80,
		Style:         "tokyo-night",
		ImageProtocol: ProtocolHalfBlock,
		EnableMermaid: true,
		EnableImages:  true,
		PagerMode:     true,
		IsTTY:         true,
	})

	if len(pre.Replacements) != 5 {
		t.Fatalf("expected 5 media replacements (1 mermaid + 4 images), got %d", len(pre.Replacements))
	}

	r, err := glamour.NewTermRenderer(
		glamour.WithStandardStyle("tokyo-night"),
		glamour.WithWordWrap(80),
		glamour.WithPreservedNewLines(),
	)
	if err != nil {
		t.Fatal(err)
	}
	glamourOut, err := r.Render(pre.Markdown)
	if err != nil {
		t.Fatal(err)
	}
	final := Splice(glamourOut, pre.Replacements)

	// Verify no leftover placeholders
	if strings.Contains(final, "GLOWMEDIAPLACEHOLDER") {
		t.Errorf("leftover placeholder found in final output")
	}
	// Verify Mermaid rendered
	if !strings.Contains(final, "Engine") || !strings.Contains(final, "▶") {
		t.Errorf("expected rendered mermaid flowchart in final output")
	}
	// Verify all 4 image captions rendered with truecolor halfblocks
	for _, capText := range []string{"Performance Chart", "Linked Chart", "HTML Chart", "Ref Chart"} {
		if !strings.Contains(final, capText) {
			t.Errorf("missing rendered image %q in final output", capText)
		}
	}
	if !strings.Contains(final, "https://example.com") {
		t.Errorf("expected linked image URL in caption")
	}
	// Verify code example inside 4-backtick fence was NOT hijacked
	if !strings.Contains(final, "SHOULD_NOT_RENDER_AS_DIAGRAM") {
		t.Errorf("nested mermaid example inside markdown fence should remain intact")
	}
	// Verify inline code span stayed intact
	if !strings.Contains(final, "![not-image](chart.png)") {
		t.Errorf("inline code image syntax should remain literal")
	}

	// Verify max line width of mermaid / image lines fits cleanly within 80 cols
	for i, ln := range strings.Split(reANSISGR.ReplaceAllString(final, ""), "\n") {
		if strings.Contains(ln, "╭") || strings.Contains(ln, "┌") {
			if w := mermaid.StringWidth(ln); w > 80 {
				t.Errorf("rendered media line %d exceeds 80 cols (got %d): %q", i+1, w, ln)
			}
		}
	}
}

func TestParseTerminalProbeResponseAndPlacements(t *testing.T) {
	// 1. Windows Terminal 1.25 style CSI 16t + DA1 response
	caps := TerminalCaps{Cols: 120, Rows: 40, CellW: 10, CellH: 20}
	parseTerminalProbeResponse("\x1b[6;22;11t\x1b[?62;1;2;4;6;22c", &caps)
	if !caps.HasSixel || caps.CellW != 11 || caps.CellH != 22 {
		t.Fatalf("unexpected CSI 16t + DA1 parse: %+v", caps)
	}

	// 2. Fallback to CSI 14t when 16t is absent
	caps2 := TerminalCaps{Cols: 100, Rows: 40, CellW: 10, CellH: 20}
	parseTerminalProbeResponse("\x1b[4;720;900t\x1b[?62;1;2c", &caps2)
	if caps2.HasSixel || caps2.CellW != 9 || caps2.CellH != 18 {
		t.Fatalf("unexpected CSI 14t parse: %+v", caps2)
	}

	// 3. BuiltinPagerMode collects native PixelPlacements and reserves exact blank rows
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hd.png"), makeTestPNG(300, 120), 0o600); err != nil {
		t.Fatal(err)
	}
	md := "# Title\n\n![HD Chart](hd.png)\n\nAfter paragraph.\n"
	pre := Preprocess(md, RenderOptions{
		BaseDir:          dir,
		MaxWidth:         80,
		MaxImageRows:     24,
		Style:            "tokyo-night",
		ImageProtocol:    ProtocolSixel,
		EnableMermaid:    true,
		EnableImages:     true,
		PagerMode:        true,
		BuiltinPagerMode: true,
		IsTTY:            true,
		CellW:            10,
		CellH:            20,
	})
	r, err := glamour.NewTermRenderer(glamour.WithStandardStyle("tokyo-night"), glamour.WithWordWrap(80))
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := r.Render(pre.Markdown)
	if err != nil {
		t.Fatal(err)
	}
	final, placements := SpliceWithPlacements(rendered, pre)
	if len(placements) != 1 {
		t.Fatalf("expected 1 pixel placement, got %d", len(placements))
	}
	pl := placements[0]
	if pl.PxW != 300 || pl.PxH != 120 || pl.Rows != 6 {
		t.Fatalf("expected 300x120 (6 rows at cellH=20), got %+v", pl)
	}
	if !strings.Contains(final, "HD Chart") || strings.Contains(final, "\x1bP0;1;0q") {
		t.Errorf("expected caption in text and Sixel kept out of static text stream")
	}
	// Verify slice caching returns identical Sixel output
	s1 := pl.EncodeSlice(0, 60, 300)
	s2 := pl.EncodeSlice(0, 60, 300)
	if s1 == "" || s1 != s2 || !strings.HasPrefix(s1, "\x1bP0;1;0q\"1;1;300;60") {
		t.Errorf("unexpected cached Sixel slice output")
	}
}

// Package media provides terminal rendering for Markdown images and Mermaid
// diagrams, integrated with Glow's Glamour rendering pipeline.
package media

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"  // Register GIF decoder for image.Decode.
	_ "image/jpeg" // Register JPEG decoder for image.Decode.
	"image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"charm.land/glow/v3/mermaid"
	"github.com/muesli/cancelreader"
	"github.com/srwiley/oksvg"
	"github.com/srwiley/rasterx"
	_ "golang.org/x/image/bmp" // Register BMP decoder for image.Decode.
	"golang.org/x/image/draw"
	_ "golang.org/x/image/tiff" // Register TIFF decoder for image.Decode.
	_ "golang.org/x/image/webp" // Register WebP decoder for image.Decode.
	"golang.org/x/term"
)

// ImageProtocol controls how terminal images are encoded.
type ImageProtocol string

// Supported terminal image protocols.
const (
	ProtocolAuto      ImageProtocol = "auto"
	ProtocolHalfBlock ImageProtocol = "halfblock"
	ProtocolSixel     ImageProtocol = "sixel"
	ProtocolKitty     ImageProtocol = "kitty"
	ProtocolITerm2    ImageProtocol = "iterm2"
	ProtocolASCII     ImageProtocol = "ascii"
	ProtocolNone      ImageProtocol = "none"
)

// ParseImageProtocol validates and normalizes a protocol name.
func ParseImageProtocol(s string) (ImageProtocol, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "auto":
		return ProtocolAuto, nil
	case "halfblock", "half-block", "blocks", "ansi", "unicode":
		return ProtocolHalfBlock, nil
	case "sixel":
		return ProtocolSixel, nil
	case "kitty":
		return ProtocolKitty, nil
	case "iterm", "iterm2":
		return ProtocolITerm2, nil
	case "ascii", "plain", "notty":
		return ProtocolASCII, nil
	case "none", "off", "disabled":
		return ProtocolNone, nil
	default:
		return ProtocolAuto, fmt.Errorf("unknown image protocol %q (supported: auto, halfblock, sixel, kitty, iterm2, ascii, none)", s)
	}
}

// ImageOptions configures rendering of a single image.
type ImageOptions struct {
	BaseDir          string
	BaseURL          string
	MaxWidth         int
	MaxHeight        int // max terminal rows (0 -> default 36)
	Style            string
	Protocol         ImageProtocol
	PagerMode        bool
	BuiltinPagerMode bool // true when glow's built-in graphics-aware pager will render images
	TUIMode          bool
	IsTTY            bool
	HintWidth        int // optional HTML <img width="..."> pixel hint
	CellW            int // terminal cell pixel width (0 -> probed/default)
	CellH            int // terminal cell pixel height (0 -> probed/default)
}

const (
	maxImageBytes   = 25 << 20 // 25 MiB safety cap
	httpTimeout     = 8 * time.Second
	defaultMaxRows  = 36
	cellPixelWidth  = 10
	cellPixelHeight = 20
)

// TerminalCaps holds probed graphics capabilities and cell pixel geometry.
type TerminalCaps struct {
	HasSixel bool
	CellW    int
	CellH    int
	Cols     int
	Rows     int
}

var (
	termProbeOnce   sync.Once
	termProbeResult TerminalCaps

	reCSI16t = regexp.MustCompile(`\x1b\[6;(\d+);(\d+)t`)
	reCSI14t = regexp.MustCompile(`\x1b\[4;(\d+);(\d+)t`)
)

// IsNativeGraphicsProtocol reports whether p emits native pixel graphics
// (Sixel, Kitty, or iTerm2) rather than text-cell art.
func IsNativeGraphicsProtocol(p ImageProtocol) bool {
	return p == ProtocolSixel || p == ProtocolKitty || p == ProtocolITerm2
}

// ProbeTerminal queries the controlling terminal once for Sixel support (DA1)
// and character cell pixel dimensions (TIOCGWINSZ + CSI 16t / CSI 14t).
func ProbeTerminal() TerminalCaps {
	termProbeOnce.Do(func() {
		caps := TerminalCaps{
			CellW: cellPixelWidth,
			CellH: cellPixelHeight,
		}

		// 1. Check TIOCGWINSZ on stdout first (instant, zero I/O)
		cols, rows, cw, ch := ioctlCellSize(int(os.Stdout.Fd()))
		caps.Cols = cols
		caps.Rows = rows
		if cw > 0 && ch > 0 {
			caps.CellW = cw
			caps.CellH = ch
		}

		termEnv := os.Getenv("TERM")
		if termEnv == "" || termEnv == "dumb" {
			termProbeResult = caps
			return
		}

		tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
		if err != nil {
			termProbeResult = caps
			return
		}
		defer func() { _ = tty.Close() }()

		fd := int(tty.Fd())
		if cols == 0 || rows == 0 {
			c2, r2, cw2, ch2 := ioctlCellSize(fd)
			if c2 > 0 && r2 > 0 {
				caps.Cols, caps.Rows = c2, r2
			}
			if cw2 > 0 && ch2 > 0 {
				caps.CellW, caps.CellH = cw2, ch2
			}
		}

		oldState, err := term.MakeRaw(fd)
		if err != nil {
			termProbeResult = caps
			return
		}
		defer func() { _ = term.Restore(fd, oldState) }()

		reader, err := cancelreader.NewReader(tty)
		if err != nil {
			termProbeResult = caps
			return
		}
		defer func() { _ = reader.Close() }()

		// Send CSI 16t (cell px) + CSI 14t (window px) + DA1 (Sixel & terminator sentinel)
		// in a single write. Every VT100 terminal replies to DA1 immediately, so reading
		// terminates in ~2ms instead of waiting for a timeout.
		if _, err := io.WriteString(tty, "\x1b[16t\x1b[14t\x1b[c"); err != nil {
			termProbeResult = caps
			return
		}

		timer := time.AfterFunc(250*time.Millisecond, func() { reader.Cancel() })
		defer timer.Stop()

		var buf bytes.Buffer
		tmp := make([]byte, 256)
		for {
			n, rerr := reader.Read(tmp)
			if n > 0 {
				buf.Write(tmp[:n])
				if bytes.ContainsRune(buf.Bytes(), 'c') {
					break
				}
			}
			if rerr != nil {
				break
			}
		}

		parseTerminalProbeResponse(buf.String(), &caps)
		termProbeResult = caps
	})
	return termProbeResult
}

func parseTerminalProbeResponse(resp string, caps *TerminalCaps) {
	// Parse CSI 16t: \x1b[6;<height>;<width>t
	if m := reCSI16t.FindStringSubmatch(resp); m != nil {
		h, _ := strconv.Atoi(m[1])
		w, _ := strconv.Atoi(m[2])
		if w >= 4 && w <= 48 && h >= 8 && h <= 96 {
			caps.CellW = w
			caps.CellH = h
		}
	} else if m := reCSI14t.FindStringSubmatch(resp); m != nil && caps.Cols > 0 && caps.Rows > 0 {
		// Fallback CSI 14t: \x1b[4;<winH>;<winW>t
		winH, _ := strconv.Atoi(m[1])
		winW, _ := strconv.Atoi(m[2])
		w := winW / caps.Cols
		h := winH / caps.Rows
		if w >= 4 && w <= 48 && h >= 8 && h <= 96 {
			caps.CellW = w
			caps.CellH = h
		}
	}

	// Parse DA1: \x1b[?62;1;2;4;6;...c
	if start := strings.Index(resp, "\x1b[?"); start >= 0 {
		if relEnd := strings.IndexByte(resp[start:], 'c'); relEnd > 3 {
			params := strings.Split(resp[start+3:start+relEnd], ";")
			for _, p := range params {
				if p == "4" {
					caps.HasSixel = true
					break
				}
			}
		}
	}
}

// ResolveProtocol determines the concrete image protocol for the current environment.
func ResolveProtocol(opts ImageOptions) ImageProtocol {
	p := opts.Protocol
	if p == "" {
		p = ProtocolAuto
	}
	if p != ProtocolAuto {
		return p
	}

	// Non-color / notty style uses clean Unicode shade art without ANSI sequences.
	if strings.EqualFold(strings.TrimSpace(opts.Style), "notty") {
		return ProtocolASCII
	}

	// External pagers (less) and TUI cell buffers (Bubble Tea viewport) require cell-accurate
	// ANSI SGR rendering. Glow's built-in graphics pager (BuiltinPagerMode) supports full
	// native pixel protocols directly!
	if (opts.PagerMode && !opts.BuiltinPagerMode) || opts.TUIMode || !opts.IsTTY {
		return ProtocolHalfBlock
	}

	// Direct TTY or built-in graphics pager: detect native pixel protocols.
	termProgram := os.Getenv("TERM_PROGRAM")
	termEnv := os.Getenv("TERM")
	if os.Getenv("KITTY_WINDOW_ID") != "" ||
		strings.EqualFold(termProgram, "kitty") ||
		strings.EqualFold(termProgram, "ghostty") ||
		strings.Contains(strings.ToLower(termEnv), "kitty") {
		return ProtocolKitty
	}
	if strings.EqualFold(termProgram, "iTerm.app") || strings.EqualFold(termProgram, "WezTerm") {
		return ProtocolITerm2
	}
	if termEnv != "" && termEnv != "dumb" && os.Getenv("TMUX") == "" && ProbeTerminal().HasSixel {
		return ProtocolSixel
	}

	return ProtocolHalfBlock
}

// PixelPlacement represents a decoded, scaled, viewport-clippable native pixel
// image placed at a specific line range inside Glow's built-in graphics pager.
type PixelPlacement struct {
	ID        int
	Protocol  ImageProtocol
	Alt       string
	Src       string
	LinkURL   string
	OrigW     int
	OrigH     int
	PxW       int
	PxH       int
	Cols      int
	Rows      int
	CellW     int
	CellH     int
	StartLine int // 0-based line index in final document lines (set during SpliceWithPlacements)
	ColOffset int // 0-based left column offset (set during SpliceWithPlacements)

	RGBA    *image.RGBA
	Palette []color.RGBA // pre-quantized 256-color Sixel palette
	Indexed []uint8      // pre-quantized Sixel pixel indices (PxW * PxH)

	mu         sync.Mutex
	sliceCache map[[3]int]string
}

// LoadPixelPlacement loads, decodes, scales, and pre-quantizes an image for
// fast viewport-clipped rendering inside Glow's built-in graphics pager.
func LoadPixelPlacement(src, alt, linkURL string, opts ImageOptions) (*PixelPlacement, string, error) {
	if opts.MaxWidth <= 0 {
		opts.MaxWidth = 80
	}
	if opts.MaxHeight <= 0 {
		opts.MaxHeight = defaultMaxRows
	}
	proto := ResolveProtocol(opts)
	if !IsNativeGraphicsProtocol(proto) {
		return nil, "", fmt.Errorf("protocol %q is not a native pixel protocol", proto)
	}

	cellW, cellH := opts.CellW, opts.CellH
	if cellW <= 0 || cellH <= 0 {
		caps := ProbeTerminal()
		cellW, cellH = caps.CellW, caps.CellH
	}
	if cellW <= 0 {
		cellW = cellPixelWidth
	}
	if cellH <= 0 {
		cellH = cellPixelHeight
	}

	raw, contentType, resolvedPath, err := fetchImageBytes(src, opts.BaseDir, opts.BaseURL)
	if err != nil {
		return nil, renderImageFallback(alt, src, err.Error(), opts), err
	}

	img, err := decodeImage(raw, contentType, resolvedPath)
	if err != nil {
		return nil, renderImageFallback(alt, src, err.Error(), opts), err
	}

	bounds := img.Bounds()
	origW, origH := bounds.Dx(), bounds.Dy()
	if origW <= 0 || origH <= 0 {
		return nil, renderImageFallback(alt, src, "empty image dimensions", opts), fmt.Errorf("empty image dimensions")
	}

	maxPxW := max(cellW*8, opts.MaxWidth*cellW)
	if opts.HintWidth > 0 && opts.HintWidth < maxPxW {
		maxPxW = max(cellW*4, opts.HintWidth)
	}
	maxPxH := max(cellH*6, opts.MaxHeight*cellH)

	// Keep 1:1 native pixel resolution whenever the image fits cleanly inside the viewport!
	scale := 1.0
	if float64(origW) > float64(maxPxW) {
		scale = math.Min(scale, float64(maxPxW)/float64(origW))
	}
	if float64(origH) > float64(maxPxH) {
		scale = math.Min(scale, float64(maxPxH)/float64(origH))
	}

	pxW := max(16, int(math.Round(float64(origW)*scale)))
	pxH := max(16, int(math.Round(float64(origH)*scale)))
	cols := max(1, (pxW+cellW-1)/cellW)
	rows := max(1, (pxH+cellH-1)/cellH)

	bgColor := themeBackgroundColor(opts.Style)
	var scaled *image.RGBA
	if proto == ProtocolSixel {
		scaled = resizeRGBA(img, pxW, pxH, bgColor)
	} else {
		scaled = resizeRGBA(img, pxW, pxH, color.RGBA{})
	}

	placement := &PixelPlacement{
		Protocol:   proto,
		Alt:        alt,
		Src:        src,
		LinkURL:    linkURL,
		OrigW:      origW,
		OrigH:      origH,
		PxW:        pxW,
		PxH:        pxH,
		Cols:       cols,
		Rows:       rows,
		CellW:      cellW,
		CellH:      cellH,
		RGBA:       scaled,
		sliceCache: make(map[[3]int]string),
	}

	// Pre-quantize Sixel palette once so scrolling slices encode in <2ms!
	if proto == ProtocolSixel {
		placement.Palette, placement.Indexed = quantizeMedianCut(scaled, 256)
	}

	theme := mermaid.ThemeForStyle(opts.Style)
	caption := formatImageCaption(alt, src, linkURL, origW, origH, opts.MaxWidth, theme)
	return placement, caption, nil
}

// EncodeSlice returns the terminal graphics escape sequence for the visible
// pixel rectangle [0, maxPxW) x [cropTopPx, cropBotPx), using cached output
// when available.
func (p *PixelPlacement) EncodeSlice(cropTopPx, cropBotPx, maxPxW int) string {
	if p == nil {
		return ""
	}
	if cropTopPx < 0 {
		cropTopPx = 0
	}
	if cropBotPx > p.PxH {
		cropBotPx = p.PxH
	}
	if cropTopPx >= cropBotPx {
		return ""
	}
	cropW := p.PxW
	if maxPxW > 0 && maxPxW < cropW {
		cropW = maxPxW
	}
	if cropW < 1 {
		return ""
	}

	key := [3]int{cropTopPx, cropBotPx, cropW}
	p.mu.Lock()
	if cached, ok := p.sliceCache[key]; ok {
		p.mu.Unlock()
		return cached
	}
	p.mu.Unlock()

	var encoded string
	switch p.Protocol {
	case ProtocolSixel:
		encoded = encodeSixelSlice(p.Palette, p.Indexed, p.PxW, cropW, cropTopPx, cropBotPx)
	case ProtocolKitty:
		sub := extractSubRGBA(p.RGBA, cropW, cropTopPx, cropBotPx)
		visCols := max(1, (cropW+p.CellW-1)/p.CellW)
		visRows := max(1, (cropBotPx-cropTopPx+p.CellH-1)/p.CellH)
		if s, err := encodeKitty(sub, visCols, visRows); err == nil {
			encoded = s
		}
	case ProtocolITerm2:
		sub := extractSubRGBA(p.RGBA, cropW, cropTopPx, cropBotPx)
		visCols := max(1, (cropW+p.CellW-1)/p.CellW)
		visRows := max(1, (cropBotPx-cropTopPx+p.CellH-1)/p.CellH)
		if s, err := encodeITerm2(sub, visCols, visRows); err == nil {
			encoded = s
		}
	case ProtocolAuto, ProtocolHalfBlock, ProtocolASCII, ProtocolNone:
		return ""
	}

	p.mu.Lock()
	// Bound cache size cleanly (64 slices per image is more than enough for smooth scrolling)
	if len(p.sliceCache) > 64 {
		clear(p.sliceCache)
	}
	p.sliceCache[key] = encoded
	p.mu.Unlock()
	return encoded
}

func extractSubRGBA(src *image.RGBA, cropW, cropTop, cropBot int) *image.RGBA {
	if cropTop == 0 && cropBot == src.Bounds().Dy() && cropW == src.Bounds().Dx() {
		return src
	}
	h := cropBot - cropTop
	dst := image.NewRGBA(image.Rect(0, 0, cropW, h))
	draw.Draw(dst, dst.Bounds(), src, image.Pt(0, cropTop), draw.Src)
	return dst
}

// RenderImage loads, decodes, scales, and renders an image for terminal display.
// On any load/decode error it returns a clean, styled fallback card instead of failing.
func RenderImage(src, alt, linkURL string, opts ImageOptions) string {
	if opts.MaxWidth <= 0 {
		opts.MaxWidth = 80
	}
	if opts.MaxHeight <= 0 {
		opts.MaxHeight = defaultMaxRows
	}
	proto := ResolveProtocol(opts)
	if proto == ProtocolNone {
		return ""
	}

	raw, contentType, resolvedPath, err := fetchImageBytes(src, opts.BaseDir, opts.BaseURL)
	if err != nil {
		return renderImageFallback(alt, src, err.Error(), opts)
	}

	img, err := decodeImage(raw, contentType, resolvedPath)
	if err != nil {
		return renderImageFallback(alt, src, err.Error(), opts)
	}

	bounds := img.Bounds()
	origW, origH := bounds.Dx(), bounds.Dy()
	if origW <= 0 || origH <= 0 {
		return renderImageFallback(alt, src, "empty image dimensions", opts)
	}

	theme := mermaid.ThemeForStyle(opts.Style)
	bgColor := themeBackgroundColor(opts.Style)

	// Calculate target cell grid dimensions preserving exact image aspect ratio.
	// Framed halfblock/ASCII images reserve 4 cols for left/right border + padding.
	availCols := opts.MaxWidth
	if proto == ProtocolHalfBlock || proto == ProtocolASCII {
		availCols = max(12, opts.MaxWidth-4)
	}
	cols, rows := computeCellSize(origW, origH, availCols, opts.MaxHeight, opts.HintWidth, proto)

	switch proto {
	case ProtocolSixel:
		pixW := min(origW, cols*cellPixelWidth)
		pixH := min(origH, rows*cellPixelHeight)
		if pixW < 16 {
			pixW = cols * cellPixelWidth
		}
		if pixH < 16 {
			pixH = rows * cellPixelHeight
		}
		resized := resizeRGBA(img, pixW, pixH, bgColor)
		sixelData := encodeSixel(resized)
		return sixelData + "\n" + formatImageCaption(alt, src, linkURL, origW, origH, opts.MaxWidth, theme)

	case ProtocolKitty:
		pixW := min(origW, cols*cellPixelWidth*2)
		pixH := min(origH, rows*cellPixelHeight*2)
		resized := resizeRGBA(img, max(1, pixW), max(1, pixH), color.RGBA{})
		kittyData, encErr := encodeKitty(resized, cols, rows)
		if encErr != nil {
			return renderImageFallback(alt, src, encErr.Error(), opts)
		}
		return kittyData + "\n" + formatImageCaption(alt, src, linkURL, origW, origH, opts.MaxWidth, theme)

	case ProtocolITerm2:
		pixW := min(origW, cols*cellPixelWidth*2)
		pixH := min(origH, rows*cellPixelHeight*2)
		resized := resizeRGBA(img, max(1, pixW), max(1, pixH), color.RGBA{})
		itermData, encErr := encodeITerm2(resized, cols, rows)
		if encErr != nil {
			return renderImageFallback(alt, src, encErr.Error(), opts)
		}
		return itermData + "\n" + formatImageCaption(alt, src, linkURL, origW, origH, opts.MaxWidth, theme)

	case ProtocolASCII:
		resized := resizeRGBA(img, cols, rows*2, bgColor)
		artLines := encodeASCII(resized)
		return frameImageLines(artLines, cols, alt, src, linkURL, origW, origH, opts.MaxWidth, theme, true)

	case ProtocolNone:
		return ""

	case ProtocolAuto, ProtocolHalfBlock:
		resized := resizeRGBA(img, cols, rows*2, color.RGBA{})
		artLines := encodeHalfBlock(resized, bgColor)
		return frameImageLines(artLines, cols, alt, src, linkURL, origW, origH, opts.MaxWidth, theme, false)
	}
	return ""
}

func computeCellSize(origW, origH, maxCols, maxRows, hintWidth int, proto ImageProtocol) (cols, rows int) {
	// Target width in terminal columns
	targetCols := maxCols
	if hintWidth > 0 {
		// Convert CSS pixel hint (~8px per column) cleanly
		hintCols := max(8, int(math.Round(float64(hintWidth)/float64(cellPixelWidth))))
		if hintCols < targetCols {
			targetCols = hintCols
		}
	}

	if proto == ProtocolHalfBlock || proto == ProtocolASCII {
		// Never upscale tiny images past their natural pixel width (1 col = 1 pixel)
		if origW < targetCols {
			targetCols = origW
		}
	} else {
		// Native pixel protocols: cap natural columns at origW / cellPixelWidth
		natCols := max(4, int(math.Ceil(float64(origW)/float64(cellPixelWidth))))
		if natCols < targetCols {
			targetCols = natCols
		}
	}
	if targetCols < 4 {
		targetCols = 4
	}

	// Each terminal cell has ~1:2 width:height aspect ratio, so rows = cols * (origH / origW) / 2
	aspect := float64(origH) / float64(origW)
	targetRows := int(math.Round(float64(targetCols) * aspect / 2.0))
	if targetRows < 1 {
		targetRows = 1
	}

	if targetRows > maxRows {
		targetRows = maxRows
		targetCols = int(math.Round(float64(targetRows) * 2.0 / aspect))
		if targetCols > maxCols {
			targetCols = maxCols
		}
		if targetCols < 2 {
			targetCols = 2
		}
	}
	return targetCols, targetRows
}

func fetchImageBytes(src, baseDir, baseURL string) (data []byte, contentType string, resolved string, err error) {
	src = strings.TrimSpace(src)
	if src == "" {
		return nil, "", "", fmt.Errorf("empty image source")
	}

	if strings.HasPrefix(strings.ToLower(src), "data:") {
		return fetchDataURI(src)
	}
	if isHTTPURL(src) || (isHTTPURL(baseURL) && !filepath.IsAbs(src) && !strings.HasPrefix(src, "file://")) {
		return fetchHTTPImage(src, baseURL)
	}
	return fetchLocalImage(src, baseDir)
}

func fetchDataURI(src string) ([]byte, string, string, error) {
	comma := strings.IndexByte(src, ',')
	if comma < 0 {
		return nil, "", src, fmt.Errorf("invalid data URI")
	}
	meta := src[5:comma]
	payload := src[comma+1:]
	contentType := meta
	if idx := strings.IndexByte(meta, ';'); idx >= 0 {
		contentType = meta[:idx]
	}
	if strings.Contains(strings.ToLower(meta), ";base64") {
		b, decErr := base64.StdEncoding.DecodeString(strings.TrimSpace(payload))
		if decErr != nil {
			b, decErr = base64.RawStdEncoding.DecodeString(strings.TrimSpace(payload))
		}
		if decErr != nil {
			return nil, "", src, fmt.Errorf("invalid base64 image data: %w", decErr)
		}
		return b, contentType, src, nil
	}
	unesc, uerr := url.PathUnescape(payload)
	if uerr != nil {
		return nil, "", src, fmt.Errorf("unescape data URI: %w", uerr)
	}
	return []byte(unesc), contentType, src, nil
}

func fetchHTTPImage(src, baseURL string) ([]byte, string, string, error) {
	targetURL := resolveRemoteImageURL(src, baseURL)
	ctx, cancel := context.WithTimeout(context.Background(), httpTimeout)
	defer cancel()

	client := &http.Client{Timeout: httpTimeout}
	req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if rerr != nil {
		return nil, "", targetURL, fmt.Errorf("create image request: %w", rerr)
	}
	req.Header.Set("User-Agent", "glow-markdown-viewer/3.0")
	resp, gerr := client.Do(req)
	if gerr != nil {
		return nil, "", targetURL, fmt.Errorf("fetch failed: %w", gerr)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, "", targetURL, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, rerr := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes))
	if rerr != nil {
		return nil, "", targetURL, fmt.Errorf("read image body: %w", rerr)
	}
	return b, resp.Header.Get("Content-Type"), targetURL, nil
}

func resolveRemoteImageURL(src, baseURL string) string {
	if isHTTPURL(src) || !isHTTPURL(baseURL) {
		return src
	}
	bu, uerr := url.Parse(baseURL)
	if uerr != nil {
		return src
	}
	ru, rerr := url.Parse(src)
	if rerr != nil {
		return src
	}
	return bu.ResolveReference(ru).String()
}

func fetchLocalImage(src, baseDir string) ([]byte, string, string, error) {
	localPath := src
	if strings.HasPrefix(strings.ToLower(localPath), "file://") {
		if u, uerr := url.Parse(localPath); uerr == nil {
			localPath = u.Path
		}
	}
	if q := strings.IndexAny(localPath, "?#"); q >= 0 {
		localPath = localPath[:q]
	}
	if unesc, uerr := url.PathUnescape(localPath); uerr == nil {
		localPath = unesc
	}
	if strings.HasPrefix(localPath, "~/") {
		if home, herr := os.UserHomeDir(); herr == nil {
			localPath = filepath.Join(home, localPath[2:])
		}
	}
	if !filepath.IsAbs(localPath) {
		if baseDir != "" {
			localPath = filepath.Join(baseDir, localPath)
		} else if cwd, cerr := os.Getwd(); cerr == nil {
			localPath = filepath.Join(cwd, localPath)
		}
	}

	b, rerr := os.ReadFile(localPath)
	if rerr != nil {
		return nil, "", localPath, fmt.Errorf("cannot read file: %w", rerr)
	}
	return b, "", localPath, nil
}

func isHTTPURL(s string) bool {
	l := strings.ToLower(strings.TrimSpace(s))
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://")
}

func decodeImage(raw []byte, contentType, pathOrURL string) (image.Image, error) {
	// Detect SVG by MIME type, extension, or XML header
	trimmed := bytes.TrimSpace(raw)
	isSVG := strings.Contains(strings.ToLower(contentType), "svg") ||
		strings.HasSuffix(strings.ToLower(pathOrURL), ".svg") ||
		bytes.HasPrefix(trimmed, []byte("<svg")) ||
		(bytes.HasPrefix(trimmed, []byte("<?xml")) && bytes.Contains(trimmed[:min(len(trimmed), 512)], []byte("<svg")))

	if isSVG {
		return rasterizeSVG(raw)
	}

	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("unsupported or corrupt image: %w", err)
	}
	return img, nil
}

func rasterizeSVG(raw []byte) (image.Image, error) {
	icon, err := oksvg.ReadIconStream(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("SVG parse failed: %w", err)
	}
	w := icon.ViewBox.W
	h := icon.ViewBox.H
	if w <= 0 || h <= 0 {
		w, h = 400, 240
	}
	// Rasterize at high resolution (max 960px wide) for crisp downsampling
	scale := 1.0
	if w < 400 {
		scale = 400.0 / w
	}
	if w*scale > 960 {
		scale = 960.0 / w
	}
	pw := max(16, int(math.Round(w*scale)))
	ph := max(16, int(math.Round(h*scale)))

	icon.SetTarget(0, 0, float64(pw), float64(ph))
	rgba := image.NewRGBA(image.Rect(0, 0, pw, ph))
	scanner := rasterx.NewScannerGV(pw, ph, rgba, rgba.Bounds())
	dasher := rasterx.NewDasher(pw, ph, scanner)
	icon.Draw(dasher, 1.0)
	return rgba, nil
}

// resizeRGBA resizes src to (dstW, dstH) using exact area-averaging for downscaling
// (eliminating moiré/aliasing on charts & photos) and Catmull-Rom for mild scaling.
// If bg.A > 0, semi-transparent pixels are composited onto bg.
func resizeRGBA(src image.Image, dstW, dstH int, bg color.RGBA) *image.RGBA {
	if dstW < 1 {
		dstW = 1
	}
	if dstH < 1 {
		dstH = 1
	}
	sb := src.Bounds()
	srcW, srcH := sb.Dx(), sb.Dy()

	// Convert source to NRGBA for accurate premultiplied/straight alpha blending
	srcRGBA := image.NewNRGBA(image.Rect(0, 0, srcW, srcH))
	draw.Draw(srcRGBA, srcRGBA.Bounds(), src, sb.Min, draw.Src)

	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))

	if srcW > dstW*2 || srcH > dstH*2 {
		// Exact box area-averaging downsampler (super crisp for high-res -> terminal cells)
		scaleX := float64(srcW) / float64(dstW)
		scaleY := float64(srcH) / float64(dstH)
		for dy := 0; dy < dstH; dy++ {
			sy0 := float64(dy) * scaleY
			sy1 := float64(dy+1) * scaleY
			iy0 := int(math.Floor(sy0))
			iy1 := min(srcH-1, int(math.Ceil(sy1))-1)

			for dx := 0; dx < dstW; dx++ {
				sx0 := float64(dx) * scaleX
				sx1 := float64(dx+1) * scaleX
				ix0 := int(math.Floor(sx0))
				ix1 := min(srcW-1, int(math.Ceil(sx1))-1)

				var sumR, sumG, sumB, sumA, totalW float64
				for sy := iy0; sy <= iy1; sy++ {
					wy := math.Min(sy1, float64(sy+1)) - math.Max(sy0, float64(sy))
					if wy <= 0 {
						continue
					}
					rowOff := sy * srcRGBA.Stride
					for sx := ix0; sx <= ix1; sx++ {
						wx := math.Min(sx1, float64(sx+1)) - math.Max(sx0, float64(sx))
						if wx <= 0 {
							continue
						}
						w := wx * wy
						off := rowOff + sx*4
						a := float64(srcRGBA.Pix[off+3]) / 255.0
						sumR += float64(srcRGBA.Pix[off+0]) * a * w
						sumG += float64(srcRGBA.Pix[off+1]) * a * w
						sumB += float64(srcRGBA.Pix[off+2]) * a * w
						sumA += a * w
						totalW += w
					}
				}
				var r, g, b, a uint8
				if totalW > 0 && sumA > 0 {
					aFloat := sumA / totalW
					r = clampU8(sumR / sumA)
					g = clampU8(sumG / sumA)
					b = clampU8(sumB / sumA)
					a = clampU8(aFloat * 255.0)
				}
				if bg.A > 0 {
					r, g, b = blendOver(color.RGBA{R: r, G: g, B: b, A: a}, bg)
					a = 255
				}
				dst.SetRGBA(dx, dy, color.RGBA{R: r, G: g, B: b, A: a})
			}
		}
		return dst
	}

	// Catmull-Rom scaling for moderate/small resize
	tmp := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	draw.CatmullRom.Scale(tmp, tmp.Bounds(), srcRGBA, srcRGBA.Bounds(), draw.Over, nil)
	for y := 0; y < dstH; y++ {
		for x := 0; x < dstW; x++ {
			c := tmp.NRGBAAt(x, y)
			r, g, b, a := c.R, c.G, c.B, c.A
			if bg.A > 0 {
				r, g, b = blendOver(color.RGBA{R: r, G: g, B: b, A: a}, bg)
				a = 255
			}
			dst.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: a})
		}
	}
	return dst
}

func clampU8(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}

func blendOver(fg, bg color.RGBA) (uint8, uint8, uint8) {
	if fg.A == 255 {
		return fg.R, fg.G, fg.B
	}
	if fg.A == 0 {
		return bg.R, bg.G, bg.B
	}
	a := float64(fg.A) / 255.0
	inv := 1.0 - a
	return clampU8(float64(fg.R)*a + float64(bg.R)*inv),
		clampU8(float64(fg.G)*a + float64(bg.G)*inv),
		clampU8(float64(fg.B)*a + float64(bg.B)*inv)
}

func themeBackgroundColor(style string) color.RGBA {
	switch strings.ToLower(strings.TrimSpace(style)) {
	case "light":
		return color.RGBA{R: 255, G: 255, B: 255, A: 255}
	case "dracula":
		return color.RGBA{R: 40, G: 42, B: 54, A: 255}
	case "tokyo-night":
		return color.RGBA{R: 26, G: 27, B: 38, A: 255}
	default:
		return color.RGBA{R: 28, G: 30, B: 38, A: 255}
	}
}

// ============================================================================
// Half-Block (24-bit TrueColor Unicode ▀/▄/█) Encoder — Works in less, TUI & all TTYs
// ============================================================================

func encodeHalfBlock(img *image.RGBA, bg color.RGBA) []string {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	rows := (h + 1) / 2
	lines := make([]string, rows)

	const alphaThreshold = 32

	for r := 0; r < rows; r++ {
		yTop := r * 2
		yBot := yTop + 1

		var sb strings.Builder
		sb.Grow(w * 24)

		hasFG, hasBG := false, false
		var curFG, curBG color.RGBA

		setColors := func(wantFG bool, fg color.RGBA, wantBG bool, bgC color.RGBA) {
			if wantFG == hasFG && (!wantFG || curFG == fg) &&
				wantBG == hasBG && (!wantBG || curBG == bgC) {
				return
			}
			// Reset if turning off FG or BG
			if (hasFG && !wantFG) || (hasBG && !wantBG) {
				sb.WriteString("\x1b[0m")
				hasFG, hasBG = false, false
			}
			if wantFG && (!hasFG || curFG != fg) && wantBG && (!hasBG || curBG != bgC) {
				fmt.Fprintf(&sb, "\x1b[38;2;%d;%d;%d;48;2;%d;%d;%dm", fg.R, fg.G, fg.B, bgC.R, bgC.G, bgC.B)
				curFG, curBG = fg, bgC
				hasFG, hasBG = true, true
				return
			}
			if wantFG && (!hasFG || curFG != fg) {
				fmt.Fprintf(&sb, "\x1b[38;2;%d;%d;%dm", fg.R, fg.G, fg.B)
				curFG = fg
				hasFG = true
			}
			if wantBG && (!hasBG || curBG != bgC) {
				fmt.Fprintf(&sb, "\x1b[48;2;%d;%d;%dm", bgC.R, bgC.G, bgC.B)
				curBG = bgC
				hasBG = true
			}
		}

		for x := 0; x < w; x++ {
			topRaw := img.RGBAAt(x, yTop)
			var botRaw color.RGBA
			if yBot < h {
				botRaw = img.RGBAAt(x, yBot)
			}

			topVis := topRaw.A >= alphaThreshold
			botVis := yBot < h && botRaw.A >= alphaThreshold

			if !topVis && !botVis {
				setColors(false, color.RGBA{}, false, color.RGBA{})
				sb.WriteByte(' ')
				continue
			}

			tr, tg, tb := blendOver(topRaw, bg)
			br, bgG, bb := blendOver(botRaw, bg)
			topC := color.RGBA{R: tr, G: tg, B: tb, A: 255}
			botC := color.RGBA{R: br, G: bgG, B: bb, A: 255}

			switch {
			case topVis && !botVis:
				setColors(true, topC, false, color.RGBA{})
				sb.WriteRune('▀')
			case !topVis && botVis:
				setColors(true, botC, false, color.RGBA{})
				sb.WriteRune('▄')
			case topC == botC:
				// Solid full cell — avoids any font hairline between top/bottom halves
				setColors(false, color.RGBA{}, true, topC)
				sb.WriteByte(' ')
			default:
				setColors(true, topC, true, botC)
				sb.WriteRune('▀')
			}
		}
		if hasFG || hasBG {
			sb.WriteString("\x1b[0m")
		}
		lines[r] = sb.String()
	}

	return lines
}

// ============================================================================
// ASCII / Unicode Shade Encoder (for notty / monochrome pipes)
// ============================================================================

func encodeASCII(img *image.RGBA) []string {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	rows := (h + 1) / 2
	ramp := []rune{' ', '░', '▒', '▓', '█'}
	lines := make([]string, rows)

	for r := 0; r < rows; r++ {
		yTop := r * 2
		yBot := min(h-1, yTop+1)
		var sb strings.Builder
		sb.Grow(w * 3)
		for x := 0; x < w; x++ {
			c1 := img.RGBAAt(x, yTop)
			c2 := img.RGBAAt(x, yBot)
			l1 := 0.2126*float64(c1.R) + 0.7152*float64(c1.G) + 0.0722*float64(c1.B)
			l2 := 0.2126*float64(c2.R) + 0.7152*float64(c2.G) + 0.0722*float64(c2.B)
			lum := (l1 + l2) / 2.0
			idx := int(math.Round(lum / 255.0 * float64(len(ramp)-1)))
			idx = max(0, min(len(ramp)-1, idx))
			sb.WriteRune(ramp[idx])
		}
		lines[r] = sb.String()
	}
	return lines
}

// ============================================================================
// Native Graphics Encoders (Sixel, Kitty, iTerm2) — for direct TTY stdout
// ============================================================================

func encodeKitty(img *image.RGBA, cols, rows int) (string, error) {
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		return "", fmt.Errorf("encode kitty PNG: %w", err)
	}
	encoded := base64.StdEncoding.EncodeToString(pngBuf.Bytes())

	const chunkSize = 4096
	var out strings.Builder
	for i := 0; i < len(encoded); i += chunkSize {
		end := min(len(encoded), i+chunkSize)
		more := 0
		if end < len(encoded) {
			more = 1
		}
		if i == 0 {
			fmt.Fprintf(&out, "\x1b_Ga=T,f=100,q=2,c=%d,r=%d,m=%d;%s\x1b\\", cols, rows, more, encoded[i:end])
		} else {
			fmt.Fprintf(&out, "\x1b_Gm=%d;%s\x1b\\", more, encoded[i:end])
		}
	}
	return out.String(), nil
}

func encodeITerm2(img *image.RGBA, cols, rows int) (string, error) {
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		return "", fmt.Errorf("encode iterm2 PNG: %w", err)
	}
	encoded := base64.StdEncoding.EncodeToString(pngBuf.Bytes())
	return fmt.Sprintf("\x1b]1337;File=inline=1;size=%d;width=%d;height=%d;preserveAspectRatio=1:%s\a",
		pngBuf.Len(), cols, rows, encoded), nil
}

// encodeSixel encodes an RGBA image into DEC Sixel format with median-cut
// 256-color quantization and RLE compression.
func encodeSixel(img *image.RGBA) string {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	palette, indexed := quantizeMedianCut(img, 256)
	return encodeSixelSlice(palette, indexed, w, w, 0, h)
}

// encodeSixelSlice encodes vertical slice [y0, y1) and width [0, cropW) from
// pre-quantized palette/indexed pixel buffers using P2=1 (transparent unused
// bottom bits) and fast byte-level RLE compression.
func encodeSixelSlice(palette []color.RGBA, indexed []uint8, strideW, cropW, y0, y1 int) string {
	h := y1 - y0
	if cropW <= 0 || h <= 0 || len(palette) == 0 {
		return ""
	}

	out := make([]byte, 0, cropW*h/3+len(palette)*16+64)
	// DCS P1=0 ; P2=1 (keep background transparent on unused bits) ; P3=0 q "1;1;W;H
	out = append(out, "\x1bP0;1;0q\"1;1;"...)
	out = strconv.AppendInt(out, int64(cropW), 10)
	out = append(out, ';')
	out = strconv.AppendInt(out, int64(h), 10)

	// Emit only palette registers actually used in this slice!
	sliceUsed := make([]bool, len(palette))
	for y := y0; y < y1; y++ {
		off := y * strideW
		for x := 0; x < cropW; x++ {
			sliceUsed[indexed[off+x]] = true
		}
	}
	for i, c := range palette {
		if !sliceUsed[i] {
			continue
		}
		out = append(out, '#')
		out = strconv.AppendInt(out, int64(i), 10)
		out = append(out, ';', '2', ';')
		out = strconv.AppendInt(out, int64(int(c.R)*100/255), 10)
		out = append(out, ';')
		out = strconv.AppendInt(out, int64(int(c.G)*100/255), 10)
		out = append(out, ';')
		out = strconv.AppendInt(out, int64(int(c.B)*100/255), 10)
	}

	bandUsed := make([]bool, len(palette))
	rowBits := make([]byte, cropW)

	for bandY := y0; bandY < y1; bandY += 6 {
		clear(bandUsed)
		bandH := min(6, y1-bandY)
		for dy := 0; dy < bandH; dy++ {
			off := (bandY + dy) * strideW
			for x := 0; x < cropW; x++ {
				bandUsed[indexed[off+x]] = true
			}
		}

		firstColor := true
		for ci := range palette {
			if !bandUsed[ci] {
				continue
			}
			if !firstColor {
				out = append(out, '$') // carriage return within same 6-row band
			}
			firstColor = false
			out = append(out, '#')
			out = strconv.AppendInt(out, int64(ci), 10)

			// Compute 6-bit column mask and track last active column (trim trailing empty '?'s!)
			lastActive := -1
			for x := 0; x < cropW; x++ {
				var bits byte
				for dy := 0; dy < bandH; dy++ {
					if int(indexed[(bandY+dy)*strideW+x]) == ci {
						bits |= 1 << uint(dy)
					}
				}
				if bits != 0 {
					lastActive = x
				}
				rowBits[x] = bits + 63
			}
			if lastActive < 0 {
				continue
			}

			// Emit RLE-compressed sixel strip up to lastActive
			for x := 0; x <= lastActive; {
				ch := rowBits[x]
				run := 1
				for x+run <= lastActive && rowBits[x+run] == ch {
					run++
				}
				if run >= 4 {
					out = append(out, '!')
					out = strconv.AppendInt(out, int64(run), 10)
					out = append(out, ch)
				} else {
					for k := 0; k < run; k++ {
						out = append(out, ch)
					}
				}
				x += run
			}
		}
		if bandY+6 < y1 {
			out = append(out, '-') // graphics newline (advance 6 pixels)
		}
	}

	out = append(out, '\x1b', '\\')
	return string(out)
}

func quantizeMedianCut(img *image.RGBA, maxColors int) ([]color.RGBA, []uint8) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	total := w * h

	// Build color histogram (5-bit per channel = 32768 buckets) for fast median cut
	type histEntry struct {
		r, g, b uint8
		count   int
	}
	hist := make(map[uint16]*histEntry, 1024)
	for y := 0; y < h; y++ {
		off := y * img.Stride
		for x := 0; x < w; x++ {
			r, g, bl := img.Pix[off+x*4], img.Pix[off+x*4+1], img.Pix[off+x*4+2]
			key := uint16(r>>3)<<10 | uint16(g>>3)<<5 | uint16(bl>>3)
			if e, ok := hist[key]; ok {
				e.count++
			} else {
				hist[key] = &histEntry{r: r, g: g, b: bl, count: 1}
			}
		}
	}

	entries := make([]*histEntry, 0, len(hist))
	for _, e := range hist {
		entries = append(entries, e)
	}

	type box struct {
		items []*histEntry
	}
	boxRange := func(items []*histEntry) (int, int) {
		minR, maxR := uint8(255), uint8(0)
		minG, maxG := uint8(255), uint8(0)
		minB, maxB := uint8(255), uint8(0)
		for _, it := range items {
			if it.r < minR {
				minR = it.r
			}
			if it.r > maxR {
				maxR = it.r
			}
			if it.g < minG {
				minG = it.g
			}
			if it.g > maxG {
				maxG = it.g
			}
			if it.b < minB {
				minB = it.b
			}
			if it.b > maxB {
				maxB = it.b
			}
		}
		dr, dg, db := int(maxR-minR), int(maxG-minG), int(maxB-minB)
		if dr >= dg && dr >= db {
			return 0, dr
		}
		if dg >= db {
			return 1, dg
		}
		return 2, db
	}

	boxes := []box{{items: entries}}
	for len(boxes) < maxColors {
		bestIdx := -1
		bestSpan := 0
		bestAxis := 0
		for i, bx := range boxes {
			if len(bx.items) <= 1 {
				continue
			}
			axis, span := boxRange(bx.items)
			if span > bestSpan {
				bestSpan = span
				bestAxis = axis
				bestIdx = i
			}
		}
		if bestIdx < 0 || bestSpan == 0 {
			break
		}
		items := boxes[bestIdx].items
		sort.Slice(items, func(i, j int) bool {
			switch bestAxis {
			case 0:
				return items[i].r < items[j].r
			case 1:
				return items[i].g < items[j].g
			default:
				return items[i].b < items[j].b
			}
		})
		mid := len(items) / 2
		boxes[bestIdx] = box{items: items[:mid]}
		boxes = append(boxes, box{items: items[mid:]})
	}

	palette := make([]color.RGBA, len(boxes))
	lookup := make(map[uint16]uint8, len(hist))
	for i, bx := range boxes {
		var sr, sg, sb, cnt int64
		for _, it := range bx.items {
			sr += int64(it.r) * int64(it.count)
			sg += int64(it.g) * int64(it.count)
			sb += int64(it.b) * int64(it.count)
			cnt += int64(it.count)
			key := uint16(it.r>>3)<<10 | uint16(it.g>>3)<<5 | uint16(it.b>>3)
			lookup[key] = uint8(i)
		}
		if cnt > 0 {
			palette[i] = color.RGBA{
				R: clampU8(float64(sr / cnt)),
				G: clampU8(float64(sg / cnt)),
				B: clampU8(float64(sb / cnt)),
				A: 255,
			}
		}
	}

	indexed := make([]uint8, total)
	for y := 0; y < h; y++ {
		off := y * img.Stride
		row := y * w
		for x := 0; x < w; x++ {
			r, g, bl := img.Pix[off+x*4], img.Pix[off+x*4+1], img.Pix[off+x*4+2]
			key := uint16(r>>3)<<10 | uint16(g>>3)<<5 | uint16(bl>>3)
			indexed[row+x] = lookup[key]
		}
	}
	return palette, indexed
}

// ============================================================================
// Image Framing & Captions
// ============================================================================

func frameImageLines(artLines []string, artCols int, alt, src, linkURL string, origW, origH, maxWidth int, theme mermaid.Theme, plain bool) string {
	title := strings.TrimSpace(alt)
	if title == "" {
		title = filepath.Base(src)
	}
	dimTag := fmt.Sprintf("(%d×%d)", origW, origH)
	headerLabel := fmt.Sprintf("▣ %s %s", title, dimTag)
	if plain {
		headerLabel = fmt.Sprintf("[IMG] %s %s", title, dimTag)
	}

	boxW := artCols + 4
	if boxW > maxWidth {
		boxW = maxWidth
	}
	if boxW < 18 {
		boxW = min(maxWidth, 18)
	}

	border := theme.Border
	titleStyle := theme.Header
	muted := theme.Muted
	reset := "\x1b[0m"
	if plain || theme.Plain {
		border, titleStyle, muted, reset = "", "", "", ""
	}

	tl, tr, bl, br, hCh, vCh := "╭", "╮", "╰", "╯", "─", "│"
	if plain {
		tl, tr, bl, br, hCh, vCh = "+", "+", "+", "+", "-", "|"
	}

	var out strings.Builder

	// Top border with embedded title
	maxTitleW := max(4, boxW-6)
	truncTitle := mermaid.TruncateWidth(headerLabel, maxTitleW)
	titleW := mermaid.StringWidth(truncTitle)
	rightBarLen := max(1, boxW-4-titleW-1)
	out.WriteString(border + tl + hCh + " " + reset)
	out.WriteString(titleStyle + truncTitle + reset)
	out.WriteString(border + " " + strings.Repeat(hCh, rightBarLen) + tr + reset + "\n")

	// Image pixel rows centered inside frame
	innerW := boxW - 2
	leftPad := max(0, (innerW-artCols)/2)
	rightPad := max(0, innerW-artCols-leftPad)
	for _, ln := range artLines {
		out.WriteString(border + vCh + reset)
		if leftPad > 0 {
			out.WriteString(strings.Repeat(" ", leftPad))
		}
		out.WriteString(ln)
		if rightPad > 0 {
			out.WriteString(strings.Repeat(" ", rightPad))
		}
		out.WriteString(border + vCh + reset + "\n")
	}

	// Bottom border with subtle source / link caption
	footerSrc := src
	if linkURL != "" {
		footerSrc = linkURL
	}
	if strings.HasPrefix(strings.ToLower(footerSrc), "data:") {
		footerSrc = "embedded image"
	}
	footerText := mermaid.TruncateWidth(footerSrc, max(4, boxW-6))
	footerW := mermaid.StringWidth(footerText)
	botBarLen := max(1, boxW-4-footerW-1)
	out.WriteString(border + bl + hCh + " " + reset)
	out.WriteString(muted + footerText + reset)
	out.WriteString(border + " " + strings.Repeat(hCh, botBarLen) + br + reset)

	return out.String()
}

func formatImageCaption(alt, src, linkURL string, origW, origH, maxWidth int, theme mermaid.Theme) string {
	title := strings.TrimSpace(alt)
	if title == "" {
		title = filepath.Base(src)
	}
	caption := fmt.Sprintf("▣ %s (%d×%d)", title, origW, origH)
	if linkURL != "" {
		caption += " → " + linkURL
	}
	caption = mermaid.TruncateWidth(caption, max(16, maxWidth-2))
	if theme.Plain {
		return caption
	}
	return theme.Muted + caption + "\x1b[0m"
}

func renderImageFallback(alt, src, reason string, opts ImageOptions) string {
	theme := mermaid.ThemeForStyle(opts.Style)
	label := strings.TrimSpace(alt)
	if label == "" {
		label = filepath.Base(src)
	}
	displaySrc := src
	if strings.HasPrefix(strings.ToLower(displaySrc), "data:") {
		displaySrc = "data:image/..."
	}
	maxW := opts.MaxWidth
	if maxW < 24 {
		maxW = 24
	}
	innerW := min(maxW-4, 72)
	lines := mermaid.WrapText(fmt.Sprintf("%s\n%s (%s)", label, displaySrc, reason), innerW)
	boxW := min(maxW, max(24, maxLineW(lines)+4))

	c := mermaid.NewCanvas(boxW, len(lines)+2)
	bs := mermaid.RoundedBox(theme.NoteBorder)
	if theme.Plain {
		bs = mermaid.ASCIIBox("")
	}
	c.DrawBoxWithTitle(0, 0, boxW, len(lines)+2, "Image", bs, theme.NoteText)
	for i, ln := range lines {
		st := theme.Muted
		if i == 0 {
			st = theme.NodeText
		}
		c.WriteText(2, 1+i, ln, st, boxW-4)
	}
	return c.Render()
}

func maxLineW(lines []string) int {
	m := 0
	for _, ln := range lines {
		if w := mermaid.StringWidth(ln); w > m {
			m = w
		}
	}
	return m
}

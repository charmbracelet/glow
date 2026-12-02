package media

import (
	"bytes"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"charm.land/glow/v3/mermaid"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
)

// RenderOptions configures Markdown media (Mermaid + Image) processing.
type RenderOptions struct {
	BaseDir          string
	BaseURL          string
	MaxWidth         int
	MaxImageRows     int
	Style            string
	ImageProtocol    ImageProtocol
	EnableMermaid    bool
	EnableImages     bool
	LoadRemoteImages bool
	PagerMode        bool
	BuiltinPagerMode bool // collect native PixelPlacements for Glow's built-in graphics pager
	TUIMode          bool
	IsTTY            bool
	CellW            int
	CellH            int
}

type mediaKind int

const (
	mediaKindMermaid mediaKind = iota
	mediaKindImage
)

type mediaJob struct {
	token     string
	kind      mediaKind
	source    string // mermaid source OR image URL/path
	alt       string
	linkURL   string
	hintWidth int
}

type textEdit struct {
	start       int
	end         int
	replacement string
	appendOnly  bool // if true, insert at `end` without deleting [start, end)
}

var (
	reHTMLImgTag = regexp.MustCompile(`(?is)<img\b([^>]*)/?>`)
	reHTMLAttr   = regexp.MustCompile(`(?is)([a-zA-Z0-9_-]+)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>/]+))`)
	reANSISGR    = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]`)
)

// PreprocessResult holds the transformed Markdown ready for Glamour and the
// pre-rendered media blocks (plus optional native PixelPlacements) to splice
// back after Glamour finishes.
type PreprocessResult struct {
	Markdown     string
	Replacements map[string]string
	Placements   map[string]*PixelPlacement
	Protocol     ImageProtocol
}

// Preprocess scans Markdown using Goldmark's AST to extract Mermaid fenced code
// blocks and images (Markdown images, linked images, reference images, and HTML
// <img> tags), replaces them with opaque placeholders, and renders all media
// items concurrently.
func Preprocess(md string, opts RenderOptions) PreprocessResult {
	if (!opts.EnableMermaid && !opts.EnableImages) || strings.TrimSpace(md) == "" {
		return PreprocessResult{Markdown: md}
	}
	if opts.MaxWidth <= 0 {
		opts.MaxWidth = 80
	}
	// Reserve 2 columns for Glamour's standard document left margin so spliced
	// diagrams and images stay strictly within opts.MaxWidth.
	innerWidth := max(32, opts.MaxWidth-2)

	// Normalize CRLF -> LF for clean byte-offset slicing
	normalized := strings.ReplaceAll(md, "\r\n", "\n")
	src := []byte(normalized)

	parser := goldmark.New(goldmark.WithExtensions(extension.GFM))
	doc := parser.Parser().Parse(text.NewReader(src))

	// Choose a token prefix guaranteed not to appear in the input Markdown
	tokenPrefix := "GLOWMEDIAPLACEHOLDER"
	for strings.Contains(normalized, tokenPrefix) {
		tokenPrefix += "X"
	}

	var jobs []mediaJob
	var edits []textEdit
	nextToken := func() string {
		return fmt.Sprintf("%s%04dEND", tokenPrefix, len(jobs)+1)
	}

	proto := ResolveProtocol(ImageOptions{
		Style:            opts.Style,
		Protocol:         opts.ImageProtocol,
		PagerMode:        opts.PagerMode,
		BuiltinPagerMode: opts.BuiltinPagerMode,
		TUIMode:          opts.TUIMode,
		IsTTY:            opts.IsTTY,
	})
	imagesActive := opts.EnableImages && proto != ProtocolNone
	collectPixelPlacements := opts.BuiltinPagerMode && IsNativeGraphicsProtocol(proto)

	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}

		switch node := n.(type) {
		case *ast.FencedCodeBlock:
			if !opts.EnableMermaid {
				return ast.WalkSkipChildren, nil
			}
			lang := strings.ToLower(strings.TrimSpace(string(node.Language(src))))
			if fields := strings.Fields(lang); len(fields) > 0 {
				lang = fields[0]
			}
			if lang != "mermaid" {
				return ast.WalkSkipChildren, nil
			}
			code := extractLines(node, src)
			if strings.TrimSpace(code) == "" {
				return ast.WalkSkipChildren, nil
			}
			startOff, endOff, prefix, ok := locateFencedBlockSpan(node, src)
			if !ok {
				return ast.WalkSkipChildren, nil
			}
			tok := nextToken()
			jobs = append(jobs, mediaJob{
				token:  tok,
				kind:   mediaKindMermaid,
				source: code,
			})
			edits = append(edits, textEdit{
				start:       startOff,
				end:         endOff,
				replacement: prefix + tok,
			})
			return ast.WalkSkipChildren, nil

		case *ast.Paragraph:
			if !imagesActive {
				return ast.WalkSkipChildren, nil
			}
			pStart, pEnd, ok := nodeByteSpan(node)
			if !ok {
				return ast.WalkSkipChildren, nil
			}
			prefix := extractLinePrefix(src, pStart)

			// Inspect paragraph children to see if it contains images (Markdown or raw HTML <img>).
			foundImgs, pureImages := collectParagraphImages(node, src)
			foundImgs, allKept := filterAllowedImages(foundImgs, opts.BaseURL, opts.LoadRemoteImages)
			if len(foundImgs) == 0 {
				return ast.WalkSkipChildren, nil
			}
			pureImages = pureImages && allKept

			var tokLines []string
			for i, im := range foundImgs {
				tok := nextToken()
				jobs = append(jobs, mediaJob{
					token:     tok,
					kind:      mediaKindImage,
					source:    im.src,
					alt:       im.alt,
					linkURL:   im.linkURL,
					hintWidth: im.hintWidth,
				})
				if i == 0 && pureImages {
					// pStart is already after the first line's leading prefix (e.g. "> " or "- ")
					tokLines = append(tokLines, tok)
				} else {
					tokLines = append(tokLines, prefix+tok)
				}
			}

			if pureImages {
				// Paragraph consists solely of image(s): replace cleanly with placeholder paragraphs
				edits = append(edits, textEdit{
					start:       pStart,
					end:         pEnd,
					replacement: strings.Join(tokLines, "\n"+prefix+"\n"),
				})
			} else {
				// Mixed prose + inline image(s): keep prose intact and render images cleanly right below
				edits = append(edits, textEdit{
					start:       pEnd,
					end:         pEnd,
					replacement: "\n" + prefix + "\n" + strings.Join(tokLines, "\n"+prefix+"\n"),
					appendOnly:  true,
				})
			}
			return ast.WalkSkipChildren, nil

		case *ast.HTMLBlock:
			if !imagesActive {
				return ast.WalkSkipChildren, nil
			}
			bStart, bEnd, ok := nodeByteSpan(node)
			if !ok {
				return ast.WalkSkipChildren, nil
			}
			htmlStr := string(src[bStart:bEnd])
			imgs := extractHTMLImages(htmlStr)
			imgs, allKept := filterAllowedImages(imgs, opts.BaseURL, opts.LoadRemoteImages)
			if len(imgs) == 0 {
				return ast.WalkSkipChildren, nil
			}
			prefix := extractLinePrefix(src, bStart)
			// Check if HTML block contains meaningful non-image text outside tags
			stripped := strings.TrimSpace(reHTMLImgTag.ReplaceAllString(htmlStr, ""))
			stripped = strings.TrimSpace(stripHTMLTags(stripped))
			pureHTML := stripped == "" && allKept

			var tokLines []string
			for i, im := range imgs {
				tok := nextToken()
				jobs = append(jobs, mediaJob{
					token:     tok,
					kind:      mediaKindImage,
					source:    im.src,
					alt:       im.alt,
					hintWidth: im.hintWidth,
				})
				if i == 0 && pureHTML {
					tokLines = append(tokLines, tok)
				} else {
					tokLines = append(tokLines, prefix+tok)
				}
			}
			if pureHTML {
				edits = append(edits, textEdit{
					start:       bStart,
					end:         bEnd,
					replacement: strings.Join(tokLines, "\n"+prefix+"\n"),
				})
			} else {
				edits = append(edits, textEdit{
					start:       bEnd,
					end:         bEnd,
					replacement: "\n" + prefix + "\n" + strings.Join(tokLines, "\n"+prefix+"\n"),
					appendOnly:  true,
				})
			}
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})

	if len(jobs) == 0 {
		return PreprocessResult{Markdown: md}
	}

	// Apply edits from end to start so byte offsets remain exact
	sort.SliceStable(edits, func(i, j int) bool {
		if edits[i].start != edits[j].start {
			return edits[i].start > edits[j].start
		}
		return edits[i].end > edits[j].end
	})

	buf := make([]byte, len(src))
	copy(buf, src)
	lastStart := len(buf) + 1
	for _, ed := range edits {
		if ed.end > lastStart || ed.start < 0 || ed.end > len(buf) || ed.start > ed.end {
			continue
		}
		var next []byte
		next = append(next, buf[:ed.start]...)
		next = append(next, []byte(ed.replacement)...)
		next = append(next, buf[ed.end:]...)
		buf = next
		lastStart = ed.start
	}

	// Render all Mermaid diagrams & images concurrently (bounded worker pool)
	replacements := make(map[string]string, len(jobs))
	placements := make(map[string]*PixelPlacement)
	var mu sync.Mutex
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup

	for jobIdx, job := range jobs {
		wg.Add(1)
		sem <- struct{}{}
		go func(id int, j mediaJob) {
			defer wg.Done()
			defer func() { <-sem }()

			var rendered string
			var placement *PixelPlacement
			switch j.kind {
			case mediaKindMermaid:
				rendered = mermaid.Render(j.source, mermaid.Options{
					MaxWidth: innerWidth,
					Style:    opts.Style,
					ASCII:    strings.EqualFold(opts.Style, "notty"),
				})
			case mediaKindImage:
				imgOpts := ImageOptions{
					BaseDir:          opts.BaseDir,
					BaseURL:          opts.BaseURL,
					MaxWidth:         innerWidth,
					MaxHeight:        opts.MaxImageRows,
					Style:            opts.Style,
					Protocol:         proto,
					PagerMode:        opts.PagerMode,
					BuiltinPagerMode: opts.BuiltinPagerMode,
					TUIMode:          opts.TUIMode,
					IsTTY:            opts.IsTTY,
					HintWidth:        j.hintWidth,
					CellW:            opts.CellW,
					CellH:            opts.CellH,
				}
				if collectPixelPlacements {
					pl, captionOrFallback, err := LoadPixelPlacement(j.source, j.alt, j.linkURL, imgOpts)
					if err == nil && pl != nil {
						pl.ID = id + 1
						placement = pl
						// Reserve exact blank lines for the native pixel image, followed by its styled caption
						var sb strings.Builder
						for r := 0; r < pl.Rows; r++ {
							sb.WriteByte('\n')
						}
						sb.WriteString(captionOrFallback)
						rendered = sb.String()
					} else {
						rendered = captionOrFallback
					}
				} else {
					rendered = RenderImage(j.source, j.alt, j.linkURL, imgOpts)
				}
			}

			mu.Lock()
			replacements[j.token] = rendered
			if placement != nil {
				placements[j.token] = placement
			}
			mu.Unlock()
		}(jobIdx, job)
	}
	wg.Wait()

	return PreprocessResult{
		Markdown:     string(buf),
		Replacements: replacements,
		Placements:   placements,
		Protocol:     proto,
	}
}

// Splice replaces every placeholder token line in Glamour's rendered output with
// its pre-rendered Mermaid diagram or terminal image, preserving margins and
// blockquote prefixes cleanly.
func Splice(rendered string, replacements map[string]string) string {
	out, _ := SpliceWithPlacements(rendered, PreprocessResult{Replacements: replacements})
	return out
}

// SpliceWithPlacements splices all pre-rendered media blocks into Glamour's
// rendered output and computes exact (StartLine, ColOffset) coordinates for any
// native PixelPlacements in the resulting line stream.
func SpliceWithPlacements(rendered string, pre PreprocessResult) (string, []*PixelPlacement) {
	if len(pre.Replacements) == 0 {
		return rendered, nil
	}
	lines := strings.Split(rendered, "\n")
	out := make([]string, 0, len(lines))
	var placements []*PixelPlacement

	for _, line := range lines {
		matchedTok := ""
		matchedIdx := -1
		for tok := range pre.Replacements {
			if idx := strings.Index(line, tok); idx >= 0 {
				matchedTok = tok
				matchedIdx = idx
				break
			}
		}
		if matchedTok == "" {
			out = append(out, line)
			continue
		}

		block := pre.Replacements[matchedTok]
		if block == "" {
			continue
		}

		// Determine clean indent prefix from whatever Glamour rendered before the token
		rawPrefix := line[:matchedIdx]
		plainPrefix := reANSISGR.ReplaceAllString(rawPrefix, "")
		var firstIndent, contIndent string
		switch {
		case strings.TrimSpace(plainPrefix) == "":
			// Standard margin whitespace: emit plain spaces (no leaked Glamour SGR colors)
			firstIndent = plainPrefix
			contIndent = plainPrefix
		case strings.ContainsAny(plainPrefix, "│|"):
			// Preserve blockquote vertical bar on every line of the media block
			firstIndent = rawPrefix + "\x1b[0m"
			contIndent = rawPrefix + "\x1b[0m"
		default:
			// List bullet / prefix: show on first line only, align continuation lines with spaces
			firstIndent = rawPrefix + "\x1b[0m"
			contIndent = strings.Repeat(" ", mermaid.StringWidth(plainPrefix))
		}

		if pl, ok := pre.Placements[matchedTok]; ok && pl != nil {
			pl.StartLine = len(out)
			pl.ColOffset = mermaid.StringWidth(plainPrefix)
			placements = append(placements, pl)
		}

		blockLines := strings.Split(block, "\n")
		for li, bl := range blockLines {
			ind := contIndent
			if li == 0 {
				ind = firstIndent
			}
			out = append(out, ind+bl)
		}
	}

	return strings.Join(out, "\n"), placements
}

// ============================================================================
// AST Helpers
// ============================================================================

type extractedImg struct {
	src       string
	alt       string
	linkURL   string
	hintWidth int
}

// filterAllowedImages skips remote http(s) images when loadRemote is false so
// Glamour can render them as links with Glow's privacy note instead of making
// unprompted network requests.
func filterAllowedImages(imgs []extractedImg, baseURL string, loadRemote bool) ([]extractedImg, bool) {
	if loadRemote || len(imgs) == 0 {
		return imgs, true
	}
	var allowed []extractedImg
	for _, im := range imgs {
		isRemote := isHTTPURL(im.src) || (isHTTPURL(baseURL) && !strings.HasPrefix(strings.ToLower(im.src), "data:") && !strings.HasPrefix(strings.ToLower(im.src), "file://"))
		if isRemote {
			continue
		}
		allowed = append(allowed, im)
	}
	return allowed, len(allowed) == len(imgs)
}

func collectParagraphImages(p *ast.Paragraph, src []byte) (imgs []extractedImg, pure bool) {
	pure = true
	for ch := p.FirstChild(); ch != nil; ch = ch.NextSibling() {
		switch c := ch.(type) {
		case *ast.Image:
			imgs = append(imgs, extractedImg{
				src: string(c.Destination),
				alt: extractNodePlainText(c, src),
			})
		case *ast.Link:
			// Check for linked image: [![alt](img.png)](https://...)
			linkURL := string(c.Destination)
			foundInLink := false
			for lc := c.FirstChild(); lc != nil; lc = lc.NextSibling() {
				if im, ok := lc.(*ast.Image); ok {
					imgs = append(imgs, extractedImg{
						src:     string(im.Destination),
						alt:     extractNodePlainText(im, src),
						linkURL: linkURL,
					})
					foundInLink = true
				} else if t, ok := lc.(*ast.Text); ok && strings.TrimSpace(string(t.Value(src))) == "" {
					continue
				} else {
					pure = false
				}
			}
			if !foundInLink {
				pure = false
			}
		case *ast.RawHTML:
			var raw bytes.Buffer
			for i := 0; i < c.Segments.Len(); i++ {
				seg := c.Segments.At(i)
				raw.Write(seg.Value(src))
			}
			htmlImgs := extractHTMLImages(raw.String())
			if len(htmlImgs) > 0 {
				imgs = append(imgs, htmlImgs...)
				rest := strings.TrimSpace(stripHTMLTags(reHTMLImgTag.ReplaceAllString(raw.String(), "")))
				if rest != "" {
					pure = false
				}
			} else {
				// Ignore pure closing/wrapper tags like </a>, <p>, <br> when checking purity
				if strings.TrimSpace(stripHTMLTags(raw.String())) != "" {
					pure = false
				}
			}
		case *ast.Text:
			if strings.TrimSpace(string(c.Value(src))) != "" {
				pure = false
			}
		default:
			pure = false
		}
	}
	return imgs, pure && len(imgs) > 0
}

func extractNodePlainText(n ast.Node, src []byte) string {
	var b strings.Builder
	_ = ast.Walk(n, func(cur ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch t := cur.(type) {
		case *ast.Text:
			b.Write(t.Value(src))
		case *ast.String:
			b.Write(t.Value)
		case *ast.CodeSpan:
			for c := t.FirstChild(); c != nil; c = c.NextSibling() {
				if ct, ok := c.(*ast.Text); ok {
					b.Write(ct.Value(src))
				}
			}
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	return strings.TrimSpace(b.String())
}

func extractHTMLImages(html string) []extractedImg {
	matches := reHTMLImgTag.FindAllStringSubmatch(html, -1)
	if len(matches) == 0 {
		return nil
	}
	var out []extractedImg
	for _, m := range matches {
		attrs := m[1]
		var im extractedImg
		for _, am := range reHTMLAttr.FindAllStringSubmatch(attrs, -1) {
			key := strings.ToLower(am[1])
			val := am[2]
			if val == "" {
				val = am[3]
			}
			if val == "" {
				val = am[4]
			}
			switch key {
			case "src":
				im.src = strings.TrimSpace(val)
			case "alt":
				im.alt = strings.TrimSpace(val)
			case "width":
				v := strings.TrimSuffix(strings.TrimSpace(val), "px")
				if n, err := strconv.Atoi(v); err == nil && n > 0 {
					im.hintWidth = n
				}
			}
		}
		if im.src != "" {
			out = append(out, im)
		}
	}
	return out
}

var reAnyHTMLTag = regexp.MustCompile(`(?s)<[^>]+>`)

func stripHTMLTags(s string) string {
	return reAnyHTMLTag.ReplaceAllString(s, "")
}

func extractLines(n ast.Node, src []byte) string {
	lines := n.Lines()
	var b strings.Builder
	for i := 0; i < lines.Len(); i++ {
		seg := lines.At(i)
		b.Write(seg.Value(src))
	}
	return b.String()
}

func nodeByteSpan(n ast.Node) (start, end int, ok bool) {
	lines := n.Lines()
	if lines.Len() == 0 {
		return 0, 0, false
	}
	start = lines.At(0).Start
	end = lines.At(lines.Len() - 1).Stop
	// Trim trailing newline from end if included
	if end > start {
		return start, end, true
	}
	return 0, 0, false
}

// extractLinePrefix extracts leading blockquote/indent prefix at byte offset pos.
func extractLinePrefix(src []byte, pos int) string {
	lineStart := pos
	for lineStart > 0 && src[lineStart-1] != '\n' {
		lineStart--
	}
	prefix := string(src[lineStart:pos])
	// Only preserve blockquote markers and leading spaces
	trimmed := strings.TrimLeft(prefix, " \t>")
	if trimmed != "" {
		return ""
	}
	return prefix
}

// locateFencedBlockSpan finds the exact [start, end) byte span in src covering
// the opening fence line through the closing fence line of a FencedCodeBlock.
func locateFencedBlockSpan(n *ast.FencedCodeBlock, src []byte) (start, end int, prefix string, ok bool) {
	lines := n.Lines()
	if lines.Len() == 0 {
		return 0, 0, "", false
	}
	firstLineStart := lines.At(0).Start
	// Move back to beginning of the line containing firstLineStart
	cur := firstLineStart
	for cur > 0 && src[cur-1] != '\n' {
		cur--
	}
	// Walk backward one line to the opening fence line
	if cur == 0 {
		return 0, 0, "", false
	}
	openEnd := cur - 1 // points to '\n' ending opening fence line
	openStart := openEnd
	for openStart > 0 && src[openStart-1] != '\n' {
		openStart--
	}
	openLine := string(src[openStart:openEnd])
	fenceChar, fenceLen, linePrefix, found := parseFenceLine(openLine)
	if !found {
		return 0, 0, "", false
	}

	// Start searching for closing fence from end of last code line
	lastStop := lines.At(lines.Len() - 1).Stop
	search := lastStop
	if search < len(src) && src[search] == '\n' {
		search++
	}
	closeEnd := lastStop
	for search < len(src) {
		nl := bytes.IndexByte(src[search:], '\n')
		var lnEnd int
		if nl < 0 {
			lnEnd = len(src)
		} else {
			lnEnd = search + nl
		}
		ln := string(src[search:lnEnd])
		if isClosingFence(ln, fenceChar, fenceLen) {
			closeEnd = lnEnd
			break
		}
		if nl < 0 {
			closeEnd = len(src)
			break
		}
		search = lnEnd + 1
	}

	return openStart, closeEnd, linePrefix, true
}

func parseFenceLine(line string) (fenceChar byte, fenceLen int, prefix string, ok bool) {
	// Consume leading blockquote markers and indentation
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t' || line[i] == '>') {
		i++
	}
	if i >= len(line) || (line[i] != '`' && line[i] != '~') {
		return 0, 0, "", false
	}
	ch := line[i]
	j := i
	for j < len(line) && line[j] == ch {
		j++
	}
	if j-i < 3 {
		return 0, 0, "", false
	}
	// Only preserve blockquote prefix (e.g. "> ") or pure indent
	return ch, j - i, line[:i], true
}

func isClosingFence(line string, fenceChar byte, minLen int) bool {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t' || line[i] == '>') {
		i++
	}
	count := 0
	for i < len(line) && line[i] == fenceChar {
		count++
		i++
	}
	if count < minLen {
		return false
	}
	return strings.TrimSpace(line[i:]) == ""
}

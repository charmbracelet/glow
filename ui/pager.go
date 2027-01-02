package ui

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/glamour/v2"
	glamansi "charm.land/glamour/v2/ansi"
	"charm.land/glow/v3/utils"
	"charm.land/lipgloss/v2"
	"github.com/atotto/clipboard"
	"github.com/charmbracelet/log"
	"github.com/fsnotify/fsnotify"
	runewidth "github.com/mattn/go-runewidth"
	"github.com/muesli/reflow/ansi"
	"github.com/muesli/reflow/truncate"
	"github.com/muesli/termenv"
)

const (
	statusBarHeight = 1
	lineNumberWidth = 4
)

// RemoteImageNotLoadedNote is appended to the URL of a remote image when
// loading remote images is disabled, pointing at the config setting that
// loads them.
const RemoteImageNotLoadedNote = ` (not loaded. Set "loadRemoteImages: true" in your glow config to load remote images)`

// remoteImagePattern matches inline markdown images, i.e.
// ![alt](https://...), and HTML ones, i.e. <img src="https://...">, that are
// fetched over the network.
var remoteImagePattern = regexp.MustCompile(`(?i)!\[[^\]]*\]\(\s*["']?https?://|<img[^>]+src\s*=\s*["']?https?://`)

var (
	// referenceImagePattern matches markdown images that point at a link
	// reference, i.e. ![alt][badge].
	referenceImagePattern = regexp.MustCompile(`!\[[^\]]*\]\[([^\]]*)\]`)
	// referenceDefinitionPattern matches the definition of a link
	// reference, i.e. [badge]: https://example.com/badge.svg.
	referenceDefinitionPattern = regexp.MustCompile(`(?m)^ {0,3}\[([^\]]+)\]:\s*<?(\S+)`)
)

// hasRemoteImages reports whether the markdown references any image by
// http(s) URL, i.e. whether rendering it involves fetching images.
func hasRemoteImages(md string) bool {
	if remoteImagePattern.MatchString(md) {
		return true
	}

	// Images can also point at a link reference, e.g. a badge in a README:
	// ![build][badge] with [badge]: https://example.com/badge.svg. Match the
	// references that are known to be remote; link labels are
	// case-insensitive.
	var remoteReferences map[string]bool
	for _, m := range referenceDefinitionPattern.FindAllStringSubmatch(md, -1) {
		if isRemoteURL(m[2]) {
			if remoteReferences == nil {
				remoteReferences = make(map[string]bool)
			}
			remoteReferences[strings.ToLower(m[1])] = true
		}
	}
	if len(remoteReferences) == 0 {
		return false
	}
	for _, m := range referenceImagePattern.FindAllStringSubmatch(md, -1) {
		if remoteReferences[strings.ToLower(m[1])] {
			return true
		}
	}
	return false
}

// isRemoteURL reports whether the given URL is served over http(s).
func isRemoteURL(u string) bool {
	return strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://")
}

var pagerHelpHeight int

type (
	// contentRenderedMsg is sent when the glamour rendering of a document
	// finishes. graphics holds the graphics protocol sequences that must be
	// written to the terminal before the content, which references them via
	// unicode placeholders, is displayed. body is the markdown that was
	// rendered, and remoteImagesPending reports that it was rendered without
	// its remote images, which the pager then loads in a second pass.
	contentRenderedMsg struct {
		source              sourcePane
		content             string
		graphics            []string
		body                string
		remoteImagesPending bool
		// width is the viewport width the content was rendered for, so a
		// render that a resize has made stale can be dropped.
		width int
	}
	// remoteImagesLoadedMsg is sent when the second rendering pass, which
	// loads the document's remote images, finishes. token identifies the
	// pass, so a result that was superseded, e.g. by a resize, is ignored.
	remoteImagesLoadedMsg struct {
		content  string
		graphics []string
		token    int
	}
	reloadMsg struct{}
)

type pagerState int

const (
	pagerStateBrowse pagerState = iota
	pagerStateStatusMessage
)

type pagerModel struct {
	common      *commonModel
	viewport    viewport.Model
	source      sourcePane
	sourceWidth int
	headings    []int
	state       pagerState
	showHelp    bool
	showSource  bool
	focusSource bool

	statusMessage      string
	statusMessageTimer *time.Timer

	// Current document being rendered, sans-glamour rendering. We cache
	// it here so we can re-render it on resize.
	currentDocument markdown

	// pendingContent is content that is waiting on its graphics protocol
	// sequences to be written to the terminal before it can be displayed.
	// See the contentRenderedMsg handling in update.
	pendingContent string

	// remoteImagesLoading reports whether the remote images of the current
	// document are still being fetched, and remoteSpinner spins while they
	// are; the text is displayed without them in the meantime.
	// remoteImagesPass identifies the running fetching pass, so that its
	// result can be told apart from those of older passes.
	remoteImagesLoading bool
	remoteImagesPass    int
	remoteSpinner       spinner.Model

	// imageCache keeps the current document's images across renders, so
	// re-rendering it, e.g. on resize, doesn't load them again.
	// remoteImagesLoaded reports that its remote images have been fetched
	// once, so re-renders include them right away. sentGraphics holds the
	// graphics sequences last written to the terminal, which aren't written
	// again.
	imageCache         *glamansi.ImageCache
	remoteImagesLoaded bool
	sentGraphics       map[string]bool

	watcher  *fsnotify.Watcher
	watching bool
}

func newPagerModel(common *commonModel) pagerModel {
	// Init viewport
	vp := viewport.New()

	sp := spinner.New()
	sp.Spinner = spinner.Line
	sp.Style = common.styles.statusBarSpinnerStyle

	m := pagerModel{
		common:        common,
		state:         pagerStateBrowse,
		viewport:      vp,
		remoteSpinner: sp,
		imageCache:    glamansi.NewImageCache(),
	}
	m.initWatcher()
	return m
}

func (m *pagerModel) setSize(w, h int) {
	previewWidth := w
	m.sourceWidth = 0
	if m.showSource && w >= minSplitWidth {
		previewWidth = w / 2
		m.sourceWidth = w - previewWidth - 1 // leave a column for the divider
	}
	m.viewport.SetWidth(previewWidth)
	// Wait for the split render before drawing the divider. The previous
	// preview may still contain headings scaled for the full terminal.
	if m.source.Width() > 0 {
		m.source.SetWidth(m.sourceWidth)
	}
	h -= statusBarHeight

	if m.showHelp {
		if pagerHelpHeight == 0 {
			pagerHelpHeight = strings.Count(m.helpView(), "\n")
		}
		h -= statusBarHeight + pagerHelpHeight
	}
	m.viewport.SetHeight(max(0, h))
	m.source.SetHeight(max(0, h))
}

func (m *pagerModel) setContent(s string) {
	// Preserve the current section when a new width changes line wrapping.
	section := m.section()
	offset := m.viewport.YOffset()
	lines := strings.Split(s, "\n")
	headings := renderedHeadings(lines)
	m.viewport.SetContentLines(lines)
	if section >= 0 && section < len(headings) {
		target := headings[section] + offset - m.headings[section]
		if section+1 < len(headings) {
			target = min(target, headings[section+1]-1)
		}
		m.viewport.SetYOffset(target)
	}
	m.headings = headings
	m.alignSource()
}

func (m *pagerModel) reflow() tea.Cmd {
	// Graphics and remote image renders for the old layout are stale.
	m.pendingContent = ""
	m.remoteImagesPass++
	return renderWithGlamour(*m, string(utils.RemoveFrontmatter([]byte(m.currentDocument.Body))))
}

// setDocument sets the document to display. A different document starts
// with fresh images; reloading the same one keeps them.
func (m *pagerModel) setDocument(md markdown) {
	if md.localPath != m.currentDocument.localPath || md.Note != m.currentDocument.Note {
		m.imageCache = glamansi.NewImageCache()
		m.remoteImagesLoaded = false
		m.sentGraphics = nil
	}
	m.currentDocument = md
}

// showContent displays rendered content. Content that references images
// waits for their graphics sequences to be written to the terminal first;
// the returned command writes those that weren't written before.
func (m *pagerModel) showContent(content string, graphics []string) tea.Cmd {
	sent := make(map[string]bool, len(graphics))
	var raw strings.Builder
	for _, g := range graphics {
		sent[g] = true
		if !m.sentGraphics[g] {
			raw.WriteString(g)
		}
	}
	m.sentGraphics = sent

	if raw.Len() == 0 {
		m.setContent(content)
		return nil
	}
	// RawMsg is written out-of-band right before this model sees it, so
	// stash the content and wait for it.
	m.pendingContent = content
	return tea.Raw(raw.String())
}

func (m *pagerModel) toggleHelp() {
	m.showHelp = !m.showHelp
	m.setSize(m.common.width, m.common.height)
	if m.viewport.PastBottom() {
		m.viewport.GotoBottom()
	}
	if m.source.PastBottom() {
		m.source.GotoBottom()
	}
}

type pagerStatusMessage struct {
	message string
	isError bool
}

// Perform stuff that needs to happen after a successful markdown stash. Note
// that the returned command should be sent back the through the pager
// update function.
func (m *pagerModel) showStatusMessage(msg pagerStatusMessage) tea.Cmd {
	// Show a success message to the user
	m.state = pagerStateStatusMessage
	m.statusMessage = msg.message
	if m.statusMessageTimer != nil {
		m.statusMessageTimer.Stop()
	}
	m.statusMessageTimer = time.NewTimer(statusMessageTimeout)

	return waitForStatusMessageTimeout(pagerContext, m.statusMessageTimer)
}

func (m *pagerModel) unload() {
	log.Debug("unload")
	if m.showHelp {
		m.toggleHelp()
	}
	if m.statusMessageTimer != nil {
		m.statusMessageTimer.Stop()
	}
	m.state = pagerStateBrowse
	m.remoteImagesLoading = false
	m.showSource = false
	m.focusSource = false
	m.source = sourcePane{}
	m.watching = false
	m.headings = nil
	m.pendingContent = ""
	m.setSize(m.common.width, m.common.height)
	m.viewport.SetContent("")
	m.viewport.SetYOffset(0)
	m.unwatchFile()
}

func (m pagerModel) update(msg tea.Msg) (pagerModel, tea.Cmd) {
	var (
		cmd  tea.Cmd
		cmds []tea.Cmd
	)

	section := m.section()
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "q", keyEsc:
			if m.state != pagerStateBrowse {
				m.state = pagerStateBrowse
				return m, nil
			}
		case "s":
			if !m.common.cfg.GlamourEnabled || !utils.IsMarkdownFile(m.currentDocument.Note) {
				return m, nil
			}
			if m.common.width < minSplitWidth {
				cmd := m.showStatusMessage(pagerStatusMessage{message: fmt.Sprintf("Source needs %d columns", minSplitWidth)})
				return m, cmd
			}
			m.showSource = !m.showSource
			m.focusSource = false
			m.setSize(m.common.width, m.common.height)
			cmd := m.reflow()
			return m, cmd
		case keyTab:
			if m.source.Width() > 0 {
				m.focusSource = !m.focusSource
			}
		case "home", "g":
			m.activeViewport().GotoTop()
		case "end", "G":
			m.activeViewport().GotoBottom()

		case "e":
			lineno := int(math.RoundToEven(float64(m.viewport.TotalLineCount()) * m.viewport.ScrollPercent()))
			if m.viewport.AtTop() {
				lineno = 0
			}
			log.Info(
				"opening editor",
				"file", m.currentDocument.localPath,
				"line", fmt.Sprintf("%d/%d", lineno, m.viewport.TotalLineCount()),
			)
			return m, openEditor(m.currentDocument.localPath, lineno)

		case "c":
			// Copy using OSC 52
			termenv.Copy(m.currentDocument.Body)
			// Copy using native system clipboard
			_ = clipboard.WriteAll(m.currentDocument.Body)
			cmds = append(cmds, m.showStatusMessage(pagerStatusMessage{"Copied contents", false}))

		case "r":
			return m, loadLocalMarkdown(&m.currentDocument)

		case "?":
			m.toggleHelp()
		}

	// Glow has rendered the content
	case contentRenderedMsg:
		log.Info("content rendered", "state", m.state)

		if msg.width != m.viewport.Width() || msg.source.Width() != m.sourceWidth {
			// Rendered before a resize; the render for the new size follows.
			return m, nil
		}

		m.source = msg.source
		m.source.SetHeight(m.viewport.Height())
		if msg.remoteImagesPending {
			// The remote images are still being fetched; the content shown
			// in the meantime is the text without them. Start the second
			// rendering pass that loads and renders them.
			m.remoteImagesLoading = true
			m.remoteImagesPass++
			cmds = append(cmds, m.remoteSpinner.Tick,
				loadRemoteImagesCmd(m, msg.body, m.remoteImagesPass))
		}

		// Reflowing the same file must not start another watcher.
		if !m.watching && m.currentDocument.localPath != "" {
			m.watching = true
			cmds = append(cmds, m.watchFile)
		}
		cmds = append(cmds, m.showContent(msg.content, msg.graphics))

	// The remote images of the current document have been fetched and
	// rendered; swap in the content that displays them.
	case remoteImagesLoadedMsg:
		if !m.remoteImagesLoading || msg.token != m.remoteImagesPass {
			// A newer rendering pass took over, or the user left the
			// document while its images were loading; keep what's on screen.
			return m, nil
		}

		m.remoteImagesLoading = false
		m.remoteImagesLoaded = true
		if cmd := m.showContent(msg.content, msg.graphics); cmd != nil {
			return m, cmd
		}

	// A rendering pass failed, e.g. while fetching the document's remote
	// images. Report it and stop the loading indicator, which would
	// otherwise stay in the status bar forever.
	case errMsg:
		var wasLoading bool
		wasLoading, m.remoteImagesLoading = m.remoteImagesLoading, false
		if wasLoading {
			cmds = append(cmds, m.showStatusMessage(pagerStatusMessage{msg.Error(), true}))
		}

	// Keep the loading indicator spinning while the remote images load.
	case spinner.TickMsg:
		if m.remoteImagesLoading {
			var cmd tea.Cmd
			m.remoteSpinner, cmd = m.remoteSpinner.Update(msg)
			cmds = append(cmds, cmd)
		}

	// The graphics sequences for the pending content have been written
	case tea.RawMsg:
		if m.pendingContent != "" {
			m.setContent(m.pendingContent)
			m.pendingContent = ""
		}

	// The file was changed on disk and we're reloading it
	case reloadMsg:
		m.watching = false
		return m, loadLocalMarkdown(&m.currentDocument)

	// We've finished editing the document, potentially making changes. Let's
	// retrieve the latest version of the document so that we display
	// up-to-date contents.
	case editorFinishedMsg:
		return m, loadLocalMarkdown(&m.currentDocument)

	// We've received terminal dimensions, either for the first time or
	// after a resize
	case tea.WindowSizeMsg:
		cmd := m.reflow()
		return m, cmd

	case statusMessageTimeoutMsg:
		m.state = pagerStateBrowse
	}

	vp := m.activeViewport()
	*vp, cmd = vp.Update(msg)
	if m.section() != section {
		m.alignSource()
	}
	cmds = append(cmds, cmd)

	return m, tea.Batch(cmds...)
}

func (m pagerModel) View() string {
	var b strings.Builder

	// The viewport pads its content to the height it was given, but it draws
	// nothing at all until it has been sized, i.e. before the first window
	// size message. The status bar would then end up at the top of the screen,
	// and the lines it doesn't cover would keep the previous frame on screen.
	// Fill the gap so the bar always stays at the bottom.
	content := m.viewport.View()
	if m.source.Width() > 0 && m.viewport.Height() > 0 {
		divider := strings.Repeat("│\n", m.viewport.Height()-1) + "│"
		content = lipgloss.JoinHorizontal(lipgloss.Top, content, divider, m.source.View())
	}
	if missing := m.common.height - statusBarHeight - (strings.Count(content, "\n") + 1); !m.showHelp && missing > 0 {
		content += strings.Repeat("\n", missing)
	}
	fmt.Fprint(&b, content+"\n")

	// Footer
	m.statusBarView(&b)

	if m.showHelp {
		fmt.Fprint(&b, "\n"+m.helpView())
	}

	return b.String()
}

func (m pagerModel) statusBarView(b *strings.Builder) {
	const (
		minPercent               float64 = 0.0
		maxPercent               float64 = 1.0
		percentToStringMagnitude float64 = 100.0
	)

	showStatusMessage := m.state == pagerStateStatusMessage
	styles := m.common.styles

	// Logo
	logo := glowLogoView(m.common.styles)

	// Scroll percent
	percent := math.Max(minPercent, math.Min(maxPercent, m.activeViewport().ScrollPercent()))
	scrollPercent := fmt.Sprintf(" %3.f%% ", percent*percentToStringMagnitude)
	if showStatusMessage {
		scrollPercent = styles.statusBarMessageScrollPosStyle(scrollPercent)
	} else {
		scrollPercent = styles.statusBarScrollPosStyle(scrollPercent)
	}

	// "Help" note
	helpNote := " ? Help "
	if m.source.Width() > 0 {
		pane := "Preview"
		if m.focusSource {
			pane = "Source"
		}
		helpNote = " " + pane + "  tab Switch  s Close " + helpNote
	}
	if showStatusMessage {
		helpNote = styles.statusBarMessageHelpStyle(helpNote)
	} else {
		helpNote = styles.statusBarHelpStyle(helpNote)
	}

	// Note
	noteWidth := max(0,
		m.common.width-
			ansi.PrintableRuneWidth(logo)-
			ansi.PrintableRuneWidth(scrollPercent)-
			ansi.PrintableRuneWidth(helpNote),
	)
	// The loading indicator takes the place of the status message, so it's
	// styled like the file name rather than like a message.
	showMessage := showStatusMessage && !m.remoteImagesLoading
	var note string
	switch {
	case m.remoteImagesLoading:
		// The spinner's own styling ends in an ANSI reset which would wipe
		// the status bar background of everything after it, so the note is
		// styled in segments around the spinner.
		spinnerView := m.remoteSpinner.View()
		textWidth := max(0, noteWidth-ansi.PrintableRuneWidth(spinnerView)-1)
		note = styles.statusBarNoteStyle(" ") + spinnerView +
			styles.statusBarNoteStyle(truncate.StringWithTail( //nolint:gosec
				" Loading remote images... ", uint(textWidth), ellipsis))
	case showMessage:
		note = styles.statusBarMessageStyle(truncate.StringWithTail( //nolint:gosec
			" "+m.statusMessage+" ", uint(noteWidth), ellipsis))
	default:
		note = styles.statusBarNoteStyle(truncate.StringWithTail( //nolint:gosec
			" "+m.currentDocument.Note+" ", uint(noteWidth), ellipsis))
	}

	// Empty space
	padding := max(0,
		m.common.width-
			ansi.PrintableRuneWidth(logo)-
			ansi.PrintableRuneWidth(note)-
			ansi.PrintableRuneWidth(scrollPercent)-
			ansi.PrintableRuneWidth(helpNote),
	)
	emptySpace := strings.Repeat(" ", padding)
	if showMessage {
		emptySpace = styles.statusBarMessageStyle(emptySpace)
	} else {
		emptySpace = styles.statusBarNoteStyle(emptySpace)
	}

	fmt.Fprintf(b, "%s%s%s%s%s",
		logo,
		note,
		emptySpace,
		scrollPercent,
		helpNote,
	)
}

func (m pagerModel) helpView() (s string) {
	col1 := []string{
		"g/home  go to top",
		"G/end   go to bottom",
		"c       copy contents",
		"e       edit this document",
		"r       reload this document",
		"esc     back to files",
		"q       quit",
	}

	s += "\n"
	s += "k/↑      up                  " + col1[0] + "\n"
	s += "j/↓      down                " + col1[1] + "\n"
	s += "b/pgup   page up             " + col1[2] + "\n"
	s += "f/pgdn   page down           " + col1[3] + "\n"
	s += "u        ½ page up           " + col1[4] + "\n"
	s += "d        ½ page down         " + col1[5] + "\n"
	s += "s        toggle source       " + col1[6] + "\n"
	s += "tab      switch pane"

	s = indent(s, 2)

	// Fill up empty cells with spaces for background coloring
	if m.common.width > 0 {
		lines := strings.Split(s, "\n")
		for i := 0; i < len(lines); i++ {
			l := runewidth.StringWidth(lines[i])
			n := max(m.common.width-l, 0)
			lines[i] += strings.Repeat(" ", n)
		}

		s = strings.Join(lines, "\n")
	}

	return m.common.styles.helpViewStyle(s)
}

// COMMANDS

// renderWithGlamour renders the document for the pager. When remote images
// are enabled and the document references any, the text is rendered without
// them first so it can be displayed right away: fetching them takes a while,
// and the document would otherwise stay off the screen until it's done. The
// pager then starts a second pass that loads and renders the images, see the
// contentRenderedMsg handling in update.
func renderWithGlamour(m pagerModel, md string) tea.Cmd {
	pending := remoteImagesEnabled(m) && !m.remoteImagesLoaded && hasRemoteImages(md)

	// Images that don't need fetching are loaded in the first pass.
	return renderContent(m, md, m.common.cfg.LoadRemoteImages && !pending, pending)
}

// renderContent renders a document with glamour and reports the result to
// the pager. remote loads images referenced by http(s) URLs; pending marks a
// render that leaves the remote images to a follow-up pass.
func renderContent(m pagerModel, md string, remote, pending bool) tea.Cmd {
	return func() tea.Msg {
		s, graphics, err := glamourRender(m, md, remote)
		if err != nil {
			log.Error("error rendering with Glamour", "error", err)
			return errMsg{err}
		}
		// Parse and wrap the source off the UI thread, only in split view.
		var source sourcePane
		if m.sourceWidth > 0 {
			source = newSourcePane(md, m.sourceWidth)
		}
		return contentRenderedMsg{
			source:              source,
			content:             s,
			graphics:            graphics,
			body:                md,
			remoteImagesPending: pending,
			width:               m.viewport.Width(),
		}
	}
}

// remoteImagesEnabled reports whether remote images should be loaded when
// rendering the current document.
func remoteImagesEnabled(m pagerModel) bool {
	return m.common.cfg.LoadRemoteImages && glamourImages(m) &&
		utils.IsMarkdownFile(m.currentDocument.Note)
}

// loadRemoteImagesCmd renders a document a second time, fetching and
// rendering its remote images. token identifies the pass, so a result that a
// newer pass has superseded can be discarded.
func loadRemoteImagesCmd(m pagerModel, md string, token int) tea.Cmd {
	return func() tea.Msg {
		s, graphics, err := glamourRender(m, md, true)
		if err != nil {
			log.Error("error loading remote images", "error", err)
			return errMsg{err}
		}
		return remoteImagesLoadedMsg{content: s, graphics: graphics, token: token}
	}
}

// glamourImages reports whether to render images in the pager using the
// terminal's graphics protocol.
func glamourImages(m pagerModel) bool {
	return m.common.cfg.GlamourEnabled && m.common.cfg.Images &&
		m.common.imageProtocol != glamansi.ImageProtocolNone
}

// This is where the magic happens.
func glamourRender(m pagerModel, markdown string, loadRemoteImages bool) (string, []string, error) {
	images := glamourImages(m)
	trunc := lipgloss.NewStyle().MaxWidth(m.viewport.Width() - lineNumberWidth).Render

	if !m.common.cfg.GlamourEnabled {
		return markdown, nil, nil
	}

	isCode := !utils.IsMarkdownFile(m.currentDocument.Note)
	width := max(0, min(int(m.common.cfg.GlamourMaxWidth), m.viewport.Width())) //nolint:gosec
	if isCode {
		width = 0
	} else if width == 0 && m.sourceWidth > 0 {
		width = m.viewport.Width()
	}

	options := []glamour.TermRendererOption{
		utils.GlamourStyleWithHeadings(m.common.cfg.GlamourStyle, isCode, headingMarker, m.sourceWidth == 0),
		glamour.WithWordWrap(width),
	}

	if utils.SupportsHyperlinks(os.Environ()) {
		options = append(options, glamour.WithHyperlinkMode(glamansi.HyperlinkModeInline))
	}

	if images && !isCode {
		if width == 0 {
			// Without a wrap width, images would be sized to their
			// natural dimensions, which can be far larger than the
			// viewport.
			width = m.viewport.Width()
			options[1] = glamour.WithWordWrap(width)
		}
		if m.common.cfg.ShowLineNumbers {
			// Leave room for the line number gutter so the rendered
			// content, including image placeholder grids, doesn't get
			// truncated.
			width = max(0, width-lineNumberWidth)
			options[1] = glamour.WithWordWrap(width)
		}
		options = append(options,
			glamour.WithImageProtocol(m.common.imageProtocol),
			glamour.WithMaxImageSize(0, m.common.cfg.ImageMaxRows),
			glamour.WithImageCache(m.imageCache),
		)
		switch {
		case loadRemoteImages:
			options = append(options, glamour.WithRemoteImages())
		case m.common.cfg.LoadRemoteImages:
			// This is the text-only render that precedes the remote image
			// loading one, so don't claim the images were not loaded.
			options = append(options, glamour.WithRemoteImageNotLoadedNote(""))
		default:
			options = append(options, glamour.WithRemoteImageNotLoadedNote(RemoteImageNotLoadedNote))
		}
	}

	if m.common.cfg.PreserveNewLines {
		options = append(options, glamour.WithPreservedNewLines())
	}
	if m.currentDocument.localPath != "" {
		// Resolve image URLs relative to the document's directory, the
		// same way the CLI does.
		options = append(options, glamour.WithBaseURL(utils.FileBaseURL(m.currentDocument.localPath)))
	}
	r, err := glamour.NewTermRenderer(options...)
	if err != nil {
		return "", nil, fmt.Errorf("error creating glamour renderer: %w", err)
	}

	if isCode {
		markdown = utils.WrapCodeBlock(markdown, filepath.Ext(m.currentDocument.Note))
	}

	out, err := r.Render(markdown)
	if err != nil {
		return "", nil, fmt.Errorf("error rendering markdown: %w", err)
	}

	// The graphics commands are out-of-band sequences the caller must write
	// to the terminal before displaying the rendered content.
	graphics := r.GraphicsCommands()

	if isCode {
		out = strings.TrimSpace(out)
	} else {
		out = utils.ApplyTextSizing(out)
	}

	// trim lines
	lines := strings.Split(out, "\n")

	var content strings.Builder
	for i, s := range lines {
		if isCode || m.common.cfg.ShowLineNumbers {
			content.WriteString(m.common.styles.lineNumberStyle(fmt.Sprintf("%"+fmt.Sprint(lineNumberWidth)+"d", i+1)))
			content.WriteString(trunc(s))
		} else {
			content.WriteString(s)
		}

		// don't add an artificial newline after the last split
		if i+1 < len(lines) {
			content.WriteRune('\n')
		}
	}

	return content.String(), graphics, nil
}

func (m *pagerModel) initWatcher() {
	var err error
	m.watcher, err = fsnotify.NewWatcher()
	if err != nil {
		log.Error("error creating fsnotify watcher", "error", err)
	}
}

func (m *pagerModel) watchFile() tea.Msg {
	dir := m.localDir()

	if err := m.watcher.Add(dir); err != nil {
		log.Error("error adding dir to fsnotify watcher", "error", err)
		return nil
	}

	log.Info("fsnotify watching dir", "dir", dir)

	for {
		select {
		case event, ok := <-m.watcher.Events:
			if !ok || event.Name != m.currentDocument.localPath {
				continue
			}

			if !event.Has(fsnotify.Write) && !event.Has(fsnotify.Create) {
				continue
			}

			log.Debug("fsnotify event", "file", event.Name, "event", event.Op)
			return reloadMsg{}
		case err, ok := <-m.watcher.Errors:
			if !ok {
				continue
			}
			log.Debug("fsnotify error", "dir", dir, "error", err)
		}
	}
}

func (m *pagerModel) unwatchFile() {
	dir := m.localDir()

	err := m.watcher.Remove(dir)
	if err == nil {
		log.Debug("fsnotify dir unwatched", "dir", dir)
	} else {
		log.Error("fsnotify fail to unwatch dir", "dir", dir, "error", err)
	}
}

func (m *pagerModel) localDir() string {
	return filepath.Dir(m.currentDocument.localPath)
}

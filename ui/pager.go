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
	"charm.land/bubbles/v2/textinput"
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

	// maxSearchQueryDisplayWidth caps how much of the search query is shown
	// in the status bar, so a long query can't crowd out the match count.
	maxSearchQueryDisplayWidth = 30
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
	pagerStateSearch
)

type pagerModel struct {
	common   *commonModel
	viewport viewport.Model
	state    pagerState
	showHelp bool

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

	watcher *fsnotify.Watcher

	// Search
	searchInput     textinput.Model
	searchQuery     string
	searchMatches   []searchMatch
	searchIndex     int // index into searchMatches currently selected; -1 if none
	searching       bool
	renderedContent string // last glamour-rendered content, before any search highlighting is baked in
}

func newPagerModel(common *commonModel) pagerModel {
	// Init viewport
	vp := viewport.New()

	// Init search input
	si := textinput.New()
	si.Prompt = "/"
	si.SetVirtualCursor(true)
	tsi := si.Styles()
	tsi.Focused.Prompt = common.styles.inputPromptStyle
	tsi.Blurred.Prompt = common.styles.inputPromptStyle
	tsi.Cursor.Color = common.styles.fuchsia
	si.SetStyles(tsi)

	sp := spinner.New()
	sp.Spinner = spinner.Line
	sp.Style = common.styles.statusBarSpinnerStyle

	m := pagerModel{
		common:        common,
		state:         pagerStateBrowse,
		viewport:      vp,
		remoteSpinner: sp,
		imageCache:    glamansi.NewImageCache(),
		searchInput:   si,
		searchIndex:   -1,
	}
	m.initWatcher()
	return m
}

func (m *pagerModel) setSize(w, h int) {
	m.viewport.SetWidth(w)
	m.viewport.SetHeight(h - statusBarHeight)

	if m.showHelp {
		if pagerHelpHeight == 0 {
			pagerHelpHeight = strings.Count(m.helpView(), "\n")
		}
		m.viewport.SetHeight(m.viewport.Height() - (statusBarHeight + pagerHelpHeight))
	}
}

func (m *pagerModel) setContent(s string) {
	m.renderedContent = s
	if m.searching {
		// Keep an active search across renders: a resize, a reload, or the
		// remote images coming in after the text.
		m.reapplySearch()
		return
	}
	m.viewport.SetContent(s)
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
}

type pagerStatusMessage struct {
	message string
	isError bool
}

// Perform stuff that needs to happen after a successful markdown stash. Note
// that the returned command should be sent back the through the pager
// update function.
func (m *pagerModel) showStatusMessage(msg pagerStatusMessage) tea.Cmd {
	if m.state == pagerStateSearch {
		// Don't close the search prompt while it's being typed in, e.g. when
		// a remote image fails to load meanwhile.
		return nil
	}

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
	m.clearSearch()
	m.searchInput.Blur()
	m.state = pagerStateBrowse
	m.remoteImagesLoading = false
	m.viewport.SetContent("")
	m.viewport.SetYOffset(0)
	m.unwatchFile()
}

// startSearch clears any previous search and enters search-input mode.
func (m *pagerModel) startSearch() tea.Cmd {
	m.clearSearch()
	m.state = pagerStateSearch
	m.searchInput.Reset()
	return m.searchInput.Focus()
}

// cancelSearch discards the in-progress query and returns to browsing
// without changing any existing highlight state (there is none, since
// startSearch already cleared it).
func (m *pagerModel) cancelSearch() {
	m.searchInput.Blur()
	m.state = pagerStateBrowse
}

// confirmSearch runs the typed query against the current viewport content.
// On success it highlights all matches; on zero matches it shows a status
// message; either way it returns to browse state.
func (m *pagerModel) confirmSearch() tea.Cmd {
	query := m.searchInput.Value()
	m.searchInput.Blur()
	m.state = pagerStateBrowse

	if query == "" {
		return nil
	}

	if !m.runSearch(query) {
		return m.showStatusMessage(pagerStatusMessage{"No matches", false})
	}
	return nil
}

// runSearch finds every occurrence of query in the pristine rendered
// content, stores the results, and bakes highlight styling into the
// viewport content. Returns false if there were no matches, in which case
// search state is left cleared and the viewport shows the plain (unhighlighted)
// rendered content.
func (m *pagerModel) runSearch(query string) bool {
	return m.runSearchWithOptions(query, false)
}

// runSearchWithOptions is the shared implementation for runSearch and
// reapplySearch. When preserveIndex is true and the match count hasn't
// changed, it keeps the previously selected match index rather than jumping
// back to the first match at or below YOffset.
func (m *pagerModel) runSearchWithOptions(query string, preserveIndex bool) bool {
	prevIndex := m.searchIndex
	prevCount := len(m.searchMatches)

	content := m.renderedContent
	if m.hasLineNumberGutter() {
		content = blankLineNumberGutter(content)
	}
	matches := findMatches(content, query)
	if len(matches) == 0 {
		m.searchQuery = ""
		m.searchMatches = nil
		m.searchIndex = -1
		m.searching = false
		m.viewport.SetContent(m.renderedContent)
		return false
	}

	m.searchQuery = query
	m.searchMatches = matches
	if preserveIndex && len(matches) == prevCount && prevIndex >= 0 && prevIndex < len(matches) {
		m.searchIndex = prevIndex
	} else {
		m.searchIndex = nearestMatchIndex(matches, m.viewport.YOffset())
	}
	m.searching = true
	m.applyHighlights()
	return true
}

// hasLineNumberGutter reports whether the currently rendered document shows
// a line-number gutter -- always for non-markdown/code files, or for
// markdown when ShowLineNumbers is set. Mirrors glamourRender's own
// isCode/ShowLineNumbers check.
func (m *pagerModel) hasLineNumberGutter() bool {
	return !utils.IsMarkdownFile(m.currentDocument.Note) || m.common.cfg.ShowLineNumbers
}

// lineNumberDigits formats a 1-based line number the same way glamourRender
// does for its gutter, so blankLineNumberGutter can reconstruct and strip
// that exact text -- kept as the single source of truth for this format
// rather than duplicating the Sprintf verb in both places.
func lineNumberDigits(n int) string {
	return fmt.Sprintf("%"+fmt.Sprint(lineNumberWidth)+"d", n)
}

// blankLineNumberGutter replaces the first lineNumberWidth columns of every
// rendered line (the line-number gutter, as built by glamourRender -- always
// exactly that many columns, for every line, whenever a gutter is shown at
// all) with blanks, so a search can't match against gutter digits -- e.g.
// searching "12" would otherwise also match the gutter of line 12, 120-129,
// 212, etc. Blanking by column position rather than by matching the gutter's
// exact styled text means this is unaffected by which Styles were current
// when the content was rendered vs. when the search runs (those can differ,
// e.g. if the terminal's background color is detected in between).
func blankLineNumberGutter(content string) string {
	lines := strings.Split(content, "\n")
	for i, line := range lines {
		lines[i] = blankColumnRange(line, 0, lineNumberWidth)
	}
	return strings.Join(lines, "\n")
}

// applyHighlights rebuilds the viewport content from the pristine rendered
// content with the current search matches baked in via lipgloss.StyleRanges
// (grouping all matches per line into a single StyleRanges call, since
// ranges must be passed in left-to-right, non-overlapping order), then
// scrolls to keep the selected match visible.
func (m *pagerModel) applyHighlights() {
	styles := m.common.styles
	lines := strings.Split(m.renderedContent, "\n")

	rangesByLine := make(map[int][]lipgloss.Range)
	for i, match := range m.searchMatches {
		style := styles.searchHighlightStyle
		if i == m.searchIndex {
			style = styles.searchSelectedHighlightStyle
		}
		rangesByLine[match.line] = append(rangesByLine[match.line], lipgloss.NewRange(match.colStart, match.colEnd, style))
	}
	for line, ranges := range rangesByLine {
		if strings.Contains(lines[line], "\x1b]66;") {
			// lipgloss.StyleRanges strips ANSI internally to compute cell
			// positions, which has the same blind spot as xansi.Strip in
			// ui/search.go for OSC 66 text-sizing payloads (see
			// unwrapTextSizingPayloads) -- it would misplace or drop the
			// highlight entirely on a text-sized heading line.
			lines[line] = highlightLineWithTextSizing(lines[line], ranges)
		} else {
			lines[line] = lipgloss.StyleRanges(lines[line], ranges...)
		}
	}

	m.viewport.SetContent(strings.Join(lines, "\n"))
	if m.searchIndex >= 0 {
		sel := m.searchMatches[m.searchIndex]
		m.viewport.EnsureVisible(sel.line, sel.colStart, sel.colEnd)
	}
}

// nearestMatchIndex returns the index of the first match at or after
// yOffset, wrapping to the first match if none qualify.
func nearestMatchIndex(matches []searchMatch, yOffset int) int {
	for i, sm := range matches {
		if sm.line >= yOffset {
			return i
		}
	}
	return 0
}

// clearSearch drops any active search and its highlights.
func (m *pagerModel) clearSearch() {
	m.searchQuery = ""
	m.searchMatches = nil
	m.searchIndex = -1
	m.searching = false
	if m.renderedContent != "" {
		m.viewport.SetContent(m.renderedContent)
	}
}

// reapplySearch re-runs the active search against the current pristine
// rendered content and re-bakes highlights. Used after the document is
// re-rendered (e.g. on terminal resize, reload, or async image load), since
// previously computed match coordinates don't apply to the new render. When
// the number of matches is unchanged, the selected match index is preserved
// so resizing doesn't snap selection back to the first visible match. If the
// query no longer matches anything, the search is silently dropped (no status
// message — this is a side effect of re-rendering, not a user-initiated search).
func (m *pagerModel) reapplySearch() {
	if !m.searching {
		return
	}
	m.runSearchWithOptions(m.searchQuery, true)
}

// nextMatch selects the next search match, if a search is active.
func (m *pagerModel) nextMatch() {
	if !m.searching || len(m.searchMatches) == 0 {
		return
	}
	m.searchIndex = (m.searchIndex + 1) % len(m.searchMatches)
	m.applyHighlights()
}

// previousMatch selects the previous search match, if a search is active.
func (m *pagerModel) previousMatch() {
	if !m.searching || len(m.searchMatches) == 0 {
		return
	}
	m.searchIndex = (m.searchIndex - 1 + len(m.searchMatches)) % len(m.searchMatches)
	m.applyHighlights()
}

func (m pagerModel) update(msg tea.Msg) (pagerModel, tea.Cmd) {
	var (
		cmd  tea.Cmd
		cmds []tea.Cmd
	)

	if m.state == pagerStateSearch {
		if keyMsg, ok := msg.(tea.KeyPressMsg); ok {
			switch keyMsg.String() {
			case keyEsc:
				m.cancelSearch()
				return m, nil
			case keyEnter:
				return m, m.confirmSearch()
			}
			var inputCmd tea.Cmd
			m.searchInput, inputCmd = m.searchInput.Update(keyMsg)
			return m, inputCmd
		}
		// Bracketed paste arrives as tea.PasteMsg, not tea.KeyPressMsg, so
		// without this it never reaches the search input -- textinput
		// handles tea.PasteMsg itself, we just need to route it there.
		if _, ok := msg.(tea.PasteMsg); ok {
			var inputCmd tea.Cmd
			m.searchInput, inputCmd = m.searchInput.Update(msg)
			return m, inputCmd
		}
	}

	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "q", keyEsc:
			if m.state != pagerStateBrowse {
				m.state = pagerStateBrowse
				return m, nil
			}
		case "home", "g":
			m.viewport.GotoTop()
		case "end", "G":
			m.viewport.GotoBottom()

		case "d":
			m.viewport.HalfPageDown()

		case "u":
			m.viewport.HalfPageUp()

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

		case "/":
			cmds = append(cmds, m.startSearch())

		case "n":
			m.nextMatch()

		case "N":
			m.previousMatch()

		case "?":
			m.toggleHelp()
		}

	// Glow has rendered the content
	case contentRenderedMsg:
		log.Info("content rendered", "state", m.state)

		if msg.width != m.viewport.Width() {
			// Rendered before a resize; the render for the new size follows.
			return m, nil
		}

		if msg.remoteImagesPending {
			// The remote images are still being fetched; the content shown
			// in the meantime is the text without them. Start the second
			// rendering pass that loads and renders them.
			m.remoteImagesLoading = true
			m.remoteImagesPass++
			cmds = append(cmds, m.remoteSpinner.Tick,
				loadRemoteImagesCmd(m, msg.body, m.remoteImagesPass))
		}

		if cmd := m.showContent(msg.content, msg.graphics); cmd != nil {
			return m, tea.Batch(append(cmds, cmd)...)
		}
		cmds = append(cmds, m.watchFile)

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
			cmds = append(cmds, m.watchFile)
		}

	// The file was changed on disk and we're reloading it. Deliberately not
	// clearing an in-progress search here: setContent
	// re-runs it against the freshly reloaded
	// content once it arrives, which is friendlier than discarding the
	// user's search every time the watched file changes underneath them.
	case reloadMsg:
		return m, loadLocalMarkdown(&m.currentDocument)

	// We've finished editing the document, potentially making changes. Let's
	// retrieve the latest version of the document so that we display
	// up-to-date contents. Same reasoning as reloadMsg above: an active
	// search survives and is re-run once the new content renders.
	case editorFinishedMsg:
		return m, loadLocalMarkdown(&m.currentDocument)

	// We've received terminal dimensions, either for the first time or
	// after a resize
	case tea.WindowSizeMsg:
		// Remote images being fetched for the old size are stale now.
		m.remoteImagesPass++
		return m, renderWithGlamour(m, m.currentDocument.Body)

	case statusMessageTimeoutMsg:
		// Only drop back to browse if we're actually showing a status
		// message. Without this guard, a status message's timer firing
		// while the user has since started typing a search query would
		// unconditionally kick them out of the search prompt -- after
		// which further keystrokes (including "q") reach the pager's
		// normal keybindings instead of the search input.
		if m.state == pagerStateStatusMessage {
			m.state = pagerStateBrowse
		}
	}

	m.viewport, cmd = m.viewport.Update(msg)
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
	if missing := m.common.height - statusBarHeight - (strings.Count(content, "\n") + 1); m.common.height > 0 && missing > 0 {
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

	// Logo, or the search input while a search is being typed
	var logo string
	if m.state == pagerStateSearch {
		logo = m.searchInput.View()
	} else {
		logo = glowLogoView(m.common.styles)
	}

	// Scroll percent
	percent := math.Max(minPercent, math.Min(maxPercent, m.viewport.ScrollPercent()))
	scrollPercent := fmt.Sprintf(" %3.f%% ", percent*percentToStringMagnitude)
	if showStatusMessage {
		scrollPercent = styles.statusBarMessageScrollPosStyle(scrollPercent)
	} else {
		scrollPercent = styles.statusBarScrollPosStyle(scrollPercent)
	}

	// "Help" note
	var helpNote string
	if showStatusMessage {
		helpNote = styles.statusBarMessageHelpStyle(" ? Help ")
	} else {
		helpNote = styles.statusBarHelpStyle(" ? Help ")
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
	case m.searching:
		query := truncate.StringWithTail(m.searchQuery, maxSearchQueryDisplayWidth, ellipsis)
		count := fmt.Sprintf("%d/%d matches", m.searchIndex+1, len(m.searchMatches))
		if len(m.searchMatches) == 1 {
			count = "1 match"
		}
		note = styles.statusBarNoteStyle(truncate.StringWithTail( //nolint:gosec
			" Search: "+query+" — "+count+" ", uint(noteWidth), ellipsis))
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
		"esc     clear search / back to files",
		"q       quit",
	}

	s += "\n"
	s += "k/↑      up                  " + col1[0] + "\n"
	s += "j/↓      down                " + col1[1] + "\n"
	s += "b/pgup   page up             " + col1[2] + "\n"
	s += "f/pgdn   page down           " + col1[3] + "\n"
	s += "u        ½ page up           " + col1[4] + "\n"
	s += "d        ½ page down         "

	if len(col1) > 5 {
		s += col1[5]
	}
	s += "\n"
	s += "/        search              n       next match\n"
	s += "                             N       prev match"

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
		return contentRenderedMsg{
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
	}

	options := []glamour.TermRendererOption{
		utils.GlamourStyle(m.common.cfg.GlamourStyle, isCode),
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
			content.WriteString(m.common.styles.lineNumberStyle(lineNumberDigits(i + 1)))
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

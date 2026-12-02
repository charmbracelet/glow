package mermaid

import (
	"fmt"
	"sort"
	"strings"
)

type fcDirection string

const (
	fcDirTD fcDirection = "TD"
	fcDirTB fcDirection = "TB"
	fcDirBT fcDirection = "BT"
	fcDirLR fcDirection = "LR"
	fcDirRL fcDirection = "RL"
)

type fcShape int

const (
	fcShapeRect fcShape = iota
	fcShapeRounded
	fcShapeStadium
	fcShapeSubroutine
	fcShapeCylinder
	fcShapeCircle
	fcShapeDiamond
	fcShapeHexagon
	fcShapeParallelogram
)

type fcEdgeStyle int

const (
	fcEdgeSolid fcEdgeStyle = iota
	fcEdgeDashed
	fcEdgeThick
	fcEdgeLine // no arrow
)

type fcNode struct {
	id         string
	label      string
	shape      fcShape
	subgraphID string // immediate enclosing subgraph ID ("" if top-level)
	order      int
}

type fcEdge struct {
	from   string
	to     string
	label  string
	style  fcEdgeStyle
	biDir  bool
	noHead bool
	cross  bool
	order  int
}

type fcSubgraph struct {
	id        string
	title     string
	parentID  string
	nodeIDs   []string
	order     int
	direction fcDirection
}

type fcGraph struct {
	dir       fcDirection
	nodes     map[string]*fcNode
	nodeOrder []string
	edges     []*fcEdge
	subgraphs map[string]*fcSubgraph
	subOrder  []string
}

func newFCGraph(dir fcDirection) *fcGraph {
	return &fcGraph{
		dir:       dir,
		nodes:     make(map[string]*fcNode),
		subgraphs: make(map[string]*fcSubgraph),
	}
}

func (g *fcGraph) ensureNode(id, label string, shape fcShape, hasExplicit bool, currentSub string) *fcNode {
	id = strings.TrimSpace(id)
	// Strip :::className suffix if present
	if idx := strings.Index(id, ":::"); idx >= 0 {
		id = strings.TrimSpace(id[:idx])
	}
	if n, ok := g.nodes[id]; ok {
		if hasExplicit {
			n.label = label
			n.shape = shape
		}
		if n.subgraphID == "" && currentSub != "" {
			n.subgraphID = currentSub
			if sg, ok := g.subgraphs[currentSub]; ok {
				sg.nodeIDs = append(sg.nodeIDs, id)
			}
		}
		return n
	}
	if label == "" {
		label = id
	}
	n := &fcNode{
		id:         id,
		label:      label,
		shape:      shape,
		subgraphID: currentSub,
		order:      len(g.nodeOrder),
	}
	g.nodes[id] = n
	g.nodeOrder = append(g.nodeOrder, id)
	if currentSub != "" {
		if sg, ok := g.subgraphs[currentSub]; ok {
			sg.nodeIDs = append(sg.nodeIDs, id)
		}
	}
	return n
}

func parseFlowchart(src string) (*fcGraph, error) {
	lines := strings.Split(src, "\n")
	dir := fcDirTD
	started := false

	var g *fcGraph
	var subStack []string
	autoSubIdx := 0

	currentSub := func() string {
		if len(subStack) == 0 {
			return ""
		}
		return subStack[len(subStack)-1]
	}

	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "%%") {
			continue
		}
		// Strip inline comments (%% ...) outside quotes
		line = stripInlineComment(line)
		if line == "" {
			continue
		}

		if !started {
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			kw := strings.ToLower(fields[0])
			if kw == "flowchart" || kw == "graph" {
				if len(fields) >= 2 {
					switch strings.ToUpper(strings.TrimRight(fields[1], ";")) {
					case "LR":
						dir = fcDirLR
					case "RL":
						dir = fcDirRL
					case "BT":
						dir = fcDirBT
					case "TB":
						dir = fcDirTB
					default:
						dir = fcDirTD
					}
				}
				g = newFCGraph(dir)
				started = true
				continue
			}
		}
		if g == nil {
			g = newFCGraph(dir)
			started = true
		}

		// Split statements by ';' outside quotes/brackets
		stmts := splitFlowStatements(line)
		for _, stmt := range stmts {
			stmt = strings.TrimSpace(stmt)
			if stmt == "" {
				continue
			}
			lower := strings.ToLower(stmt)

			// Ignore styling directives
			if strings.HasPrefix(lower, "classdef ") ||
				strings.HasPrefix(lower, "class ") ||
				strings.HasPrefix(lower, "style ") ||
				strings.HasPrefix(lower, "linkstyle ") ||
				strings.HasPrefix(lower, "click ") {
				continue
			}

			// Subgraph direction directive
			if strings.HasPrefix(lower, "direction ") {
				if cur := currentSub(); cur != "" {
					d := strings.ToUpper(strings.TrimSpace(stmt[len("direction "):]))
					g.subgraphs[cur].direction = fcDirection(d)
				}
				continue
			}

			// Subgraph end
			if lower == "end" {
				if len(subStack) > 0 {
					subStack = subStack[:len(subStack)-1]
				}
				continue
			}

			// Subgraph start
			if strings.HasPrefix(lower, "subgraph") && (len(stmt) == 8 || stmt[8] == ' ' || stmt[8] == '\t') {
				rest := strings.TrimSpace(stmt[8:])
				id, title := parseSubgraphHeader(rest, &autoSubIdx)
				parentID := currentSub()
				if _, exists := g.subgraphs[id]; !exists {
					g.subgraphs[id] = &fcSubgraph{
						id:       id,
						title:    title,
						parentID: parentID,
						order:    len(g.subOrder),
					}
					g.subOrder = append(g.subOrder, id)
				}
				subStack = append(subStack, id)
				continue
			}

			// Parse node declarations and/or chained edges
			parseFlowStatement(g, stmt, currentSub())
		}
	}

	if g == nil || len(g.nodeOrder) == 0 {
		return nil, fmt.Errorf("empty flowchart")
	}
	return g, nil
}

func stripInlineComment(s string) string {
	inQuote := byte(0)
	for i := 0; i < len(s)-1; i++ {
		ch := s[i]
		if inQuote != 0 {
			if ch == inQuote && (i == 0 || s[i-1] != '\\') {
				inQuote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			inQuote = ch
			continue
		}
		if ch == '%' && s[i+1] == '%' {
			return strings.TrimSpace(s[:i])
		}
	}
	return s
}

func splitFlowStatements(s string) []string {
	var parts []string
	inQuote := byte(0)
	bracketDepth := 0
	parenDepth := 0
	braceDepth := 0
	start := 0
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inQuote != 0 {
			if ch == inQuote && (i == 0 || s[i-1] != '\\') {
				inQuote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'':
			inQuote = ch
		case '[':
			bracketDepth++
		case ']':
			if bracketDepth > 0 {
				bracketDepth--
			}
		case '(':
			parenDepth++
		case ')':
			if parenDepth > 0 {
				parenDepth--
			}
		case '{':
			braceDepth++
		case '}':
			if braceDepth > 0 {
				braceDepth--
			}
		case ';':
			if bracketDepth == 0 && parenDepth == 0 && braceDepth == 0 {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		}
	}
	parts = append(parts, s[start:])
	return parts
}

func parseSubgraphHeader(rest string, autoIdx *int) (id, title string) {
	rest = strings.TrimSpace(rest)
	if rest == "" {
		*autoIdx++
		id = fmt.Sprintf("subgraph_%d", *autoIdx)
		return id, ""
	}
	// Pattern 1: ID["Title"] or ID[Title] or ID ["Title"]
	if lb := strings.IndexByte(rest, '['); lb > 0 && strings.HasSuffix(rest, "]") {
		idPart := strings.TrimSpace(rest[:lb])
		if !strings.ContainsAny(idPart, " \t\"") {
			titlePart := unquoteLabel(rest[lb+1 : len(rest)-1])
			return idPart, titlePart
		}
	}
	// Pattern 2: "Quoted Title"
	if strings.HasPrefix(rest, "\"") && strings.HasSuffix(rest, "\"") {
		*autoIdx++
		return fmt.Sprintf("subgraph_%d", *autoIdx), unquoteLabel(rest)
	}
	// Pattern 3: bare title (use first word or sanitized string as ID)
	return rest, rest
}

type parsedLink struct {
	style  fcEdgeStyle
	label  string
	biDir  bool
	noHead bool
	cross  bool
	endPos int
}

// parseFlowStatement parses chains like:
//
//	A["foo"] -- "edge label" --> B["bar"] -->|yes| C
//	A & B --> C
//	NodeId["standalone node"]
func parseFlowStatement(g *fcGraph, stmt string, curSub string) {
	pos := 0
	n := len(stmt)

	skipWS := func() {
		for pos < n && (stmt[pos] == ' ' || stmt[pos] == '\t') {
			pos++
		}
	}

	var prevGroup []string
	var pendingLink *parsedLink

	for pos < n {
		skipWS()
		if pos >= n {
			break
		}

		// Parse a node group (one or more nodes joined by '&')
		var curGroup []string
		for {
			skipWS()
			nodeID, label, shape, explicit, nextPos := parseNodeToken(stmt, pos)
			if nodeID == "" || nextPos == pos {
				break
			}
			pos = nextPos
			g.ensureNode(nodeID, label, shape, explicit, curSub)
			curGroup = append(curGroup, nodeID)

			skipWS()
			if pos < n && stmt[pos] == '&' {
				pos++
				continue
			}
			break
		}

		if len(curGroup) == 0 {
			break
		}

		if pendingLink != nil && len(prevGroup) > 0 {
			for _, u := range prevGroup {
				for _, v := range curGroup {
					g.edges = append(g.edges, &fcEdge{
						from:   u,
						to:     v,
						label:  pendingLink.label,
						style:  pendingLink.style,
						biDir:  pendingLink.biDir,
						noHead: pendingLink.noHead,
						cross:  pendingLink.cross,
						order:  len(g.edges),
					})
				}
			}
			pendingLink = nil
		}

		prevGroup = curGroup

		skipWS()
		if pos >= n {
			break
		}

		// Try to parse an edge connector
		link := parseEdgeConnector(stmt, pos)
		if link == nil {
			break
		}
		pendingLink = link
		pos = link.endPos
	}
}

// parseNodeToken parses a single node ID with optional shape/label brackets and :::class suffix.
func parseNodeToken(s string, pos int) (id, label string, shape fcShape, explicit bool, nextPos int) {
	n := len(s)
	start := pos
	// Read node ID: anything until whitespace or shape opener or link starter
	for pos < n {
		ch := s[pos]
		if ch == ' ' || ch == '\t' || ch == '[' || ch == '(' || ch == '{' || ch == '&' || ch == '<' || ch == '=' || ch == '~' || ch == '|' {
			break
		}
		// Stop before edge operator like -->, ---, -.->, -.-, --x, --o
		if ch == '-' && pos+1 < n && (s[pos+1] == '-' || s[pos+1] == '.' || s[pos+1] == '>') {
			break
		}
		pos++
	}
	id = strings.TrimSpace(s[start:pos])
	if id == "" {
		return "", "", fcShapeRect, false, start
	}

	// Strip :::className attached to bare id
	if idx := strings.Index(id, ":::"); idx >= 0 {
		id = id[:idx]
	}

	// Check for shape opener immediately following ID.
	if pos < n {
		if lbl, sh, next, ok := parseNodeShape(s, pos); ok {
			return id, lbl, sh, true, skipClassSuffix(s, next)
		}
	}

	return id, id, fcShapeRect, false, skipClassSuffix(s, pos)
}

func parseNodeShape(s string, pos int) (label string, shape fcShape, nextPos int, ok bool) {
	type shapeDelim struct {
		open  string
		close string
		shape fcShape
	}
	// Ordered longest-delimiter-first so [[, [(, ([, (((, ((, {{ match before [, (, {.
	specs := []shapeDelim{
		{"[[", "]]", fcShapeSubroutine},
		{"[(", ")]", fcShapeCylinder},
		{"[/", "/]", fcShapeParallelogram},
		{"[/", `\]`, fcShapeParallelogram},
		{`[\`, `\]`, fcShapeParallelogram},
		{`[\`, "/]", fcShapeParallelogram},
		{"[", "]", fcShapeRect},
		{"([", "])", fcShapeStadium},
		{"(((", ")))", fcShapeCircle},
		{"((", "))", fcShapeCircle},
		{"(", ")", fcShapeRounded},
		{"{{", "}}", fcShapeHexagon},
		{"{", "}", fcShapeDiamond},
	}
	rest := s[pos:]
	for _, sp := range specs {
		if strings.HasPrefix(rest, sp.open) {
			if end := findClosingDelim(s, pos+len(sp.open), sp.close); end >= 0 {
				return unquoteLabel(s[pos+len(sp.open) : end]), sp.shape, end + len(sp.close), true
			}
		}
	}
	return "", fcShapeRect, pos, false
}

func skipClassSuffix(s string, pos int) int {
	if strings.HasPrefix(s[pos:], ":::") {
		pos += 3
		for pos < len(s) && s[pos] != ' ' && s[pos] != '\t' && s[pos] != ';' && s[pos] != '&' {
			pos++
		}
	}
	return pos
}

// findClosingDelim locates closing delimiter respecting double quotes inside node labels.
func findClosingDelim(s string, start int, delim string) int {
	inQuote := false
	dlen := len(delim)
	for i := start; i <= len(s)-dlen; i++ {
		if s[i] == '"' && (i == start || s[i-1] != '\\') {
			inQuote = !inQuote
			continue
		}
		if !inQuote && s[i:i+dlen] == delim {
			return i
		}
	}
	return -1
}

// parseEdgeConnector parses all Mermaid flowchart edge syntaxes:
//
//	-->  ---  -.->  -.-  ==>  ===  <-->  --x  --o  ~~~
//	-- "label" -->   -- label -->   -. "label" .->   == "label" ==>
//	-->|label|  -->|"label"|
func parseEdgeConnector(s string, pos int) *parsedLink {
	rest := s[pos:]
	if len(rest) < 2 {
		return nil
	}

	// 1. Inline text style: `-- text -->`, `-- "text" -->`, `-- text ---`, `-. text .->`, `== text ==>`.
	if strings.HasPrefix(rest, "-- ") || strings.HasPrefix(rest, "--\t") {
		if endIdx, kind := findInlineEdgeEnd(rest[3:], []string{opArrowSolid, opLineSolid, opArrowCross, "--o"}); endIdx >= 0 {
			label := unquoteLabel(strings.TrimSpace(rest[3 : 3+endIdx]))
			return &parsedLink{
				style:  fcEdgeSolid,
				label:  label,
				noHead: kind == opLineSolid,
				cross:  kind == opArrowCross,
				endPos: pos + 3 + endIdx + len(kind),
			}
		}
	}
	if strings.HasPrefix(rest, "-. ") || strings.HasPrefix(rest, "-.\t") {
		if endIdx, kind := findInlineEdgeEnd(rest[3:], []string{".->", ".-"}); endIdx >= 0 {
			label := unquoteLabel(strings.TrimSpace(rest[3 : 3+endIdx]))
			return &parsedLink{
				style:  fcEdgeDashed,
				label:  label,
				noHead: kind == ".-",
				endPos: pos + 3 + endIdx + len(kind),
			}
		}
	}
	if strings.HasPrefix(rest, "== ") || strings.HasPrefix(rest, "==\t") {
		if endIdx, kind := findInlineEdgeEnd(rest[3:], []string{"==>", opLineThick}); endIdx >= 0 {
			label := unquoteLabel(strings.TrimSpace(rest[3 : 3+endIdx]))
			return &parsedLink{
				style:  fcEdgeThick,
				label:  label,
				noHead: kind == opLineThick,
				endPos: pos + 3 + endIdx + len(kind),
			}
		}
	}

	// 2. Direct arrow operators (ordered longest first).
	type opSpec struct {
		op     string
		style  fcEdgeStyle
		biDir  bool
		noHead bool
		cross  bool
	}
	ops := []opSpec{
		{"<-->", fcEdgeSolid, true, false, false},
		{"<==>", fcEdgeThick, true, false, false},
		{"<-.->", fcEdgeDashed, true, false, false},
		{"-.->", fcEdgeDashed, false, false, false},
		{"-..->", fcEdgeDashed, false, false, false},
		{"-.-", fcEdgeDashed, false, true, false},
		{"o--o", fcEdgeSolid, true, true, false},
		{"x--x", fcEdgeSolid, true, false, true},
		{"--->", fcEdgeSolid, false, false, false},
		{opArrowSolid, fcEdgeSolid, false, false, false},
		{"----", fcEdgeSolid, false, true, false},
		{opLineSolid, fcEdgeSolid, false, true, false},
		{opArrowCross, fcEdgeSolid, false, false, true},
		{"--o", fcEdgeSolid, false, true, false},
		{"===>", fcEdgeThick, false, false, false},
		{"==>", fcEdgeThick, false, false, false},
		{opLineThick, fcEdgeThick, false, true, false},
		{"~~~", fcEdgeDashed, false, true, false},
		{"->", fcEdgeSolid, false, false, false},
	}

	for _, spec := range ops {
		if strings.HasPrefix(rest, spec.op) {
			end := pos + len(spec.op)
			label := ""
			// Optional pipe label: `-->|label|` or `--> |label|`
			p := end
			for p < len(s) && (s[p] == ' ' || s[p] == '\t') {
				p++
			}
			if p < len(s) && s[p] == '|' {
				if closePipe := findClosingDelim(s, p+1, "|"); closePipe >= 0 {
					label = unquoteLabel(s[p+1 : closePipe])
					end = closePipe + 1
				}
			}
			return &parsedLink{
				style:  spec.style,
				label:  label,
				biDir:  spec.biDir,
				noHead: spec.noHead,
				cross:  spec.cross,
				endPos: end,
			}
		}
	}

	return nil
}

func findInlineEdgeEnd(s string, terminators []string) (int, string) {
	inQuote := false
	for i := 0; i < len(s); i++ {
		if s[i] == '"' && (i == 0 || s[i-1] != '\\') {
			inQuote = !inQuote
			continue
		}
		if inQuote {
			continue
		}
		for _, term := range terminators {
			if strings.HasPrefix(s[i:], term) {
				// Ensure whitespace before terminator or quote right before whitespace
				return i, term
			}
		}
	}
	return -1, ""
}

// ============================================================================
// Layout & Rendering
// ============================================================================

type fcBox struct {
	nodeID string
	x, y   int
	w, h   int
	lines  []string
	rank   int
}

func renderFlowchart(src string, opts Options, theme Theme) (string, error) {
	g, err := parseFlowchart(src)
	if err != nil {
		return "", err
	}

	// Use dedicated horizontal LR/RL renderer when requested and no multi-tier subgraphs force TD
	if (g.dir == fcDirLR || g.dir == fcDirRL) && len(g.subOrder) == 0 {
		if out, ok := tryRenderHorizontalFlowchart(g, opts, theme); ok {
			return out, nil
		}
	}

	return renderVerticalFlowchart(g, opts, theme), nil
}

// fcTier represents either a subgraph container or a standalone top-level rank group.
type fcTier struct {
	isSubgraph bool
	subID      string
	title      string
	nodeIDs    []string
	colorIdx   int
	order      int

	// Computed geometry
	x, y, w, h int
	ranks      [][]string
}

func renderVerticalFlowchart(g *fcGraph, opts Options, theme Theme) string {
	maxW := opts.MaxWidth
	reverseDir := g.dir == fcDirBT

	// Build top-level tiers: each top-level subgraph becomes a tier; ungrouped nodes
	// form their own tiers (grouped by topological rank if no subgraphs exist).
	tiers := buildTopLevelTiers(g, reverseDir)

	// Map nodeID -> tier index
	nodeTier := make(map[string]int, len(g.nodes))
	for ti, t := range tiers {
		for _, nid := range t.nodeIDs {
			nodeTier[nid] = ti
		}
	}

	// Classify edges:
	// - internal: same tier
	// - adjacent: tier ti -> ti+1
	// - bypass: skips >= 1 tier OR backward across tiers (or backward within a tier)
	var bypassEdges []*fcEdge
	adjEdges := make(map[int][]*fcEdge) // keyed by source tier index (goes to ti+1)
	internalEdges := make(map[int][]*fcEdge)

	for _, e := range g.edges {
		tFrom, ok1 := nodeTier[e.from]
		tTo, ok2 := nodeTier[e.to]
		if !ok1 || !ok2 {
			continue
		}
		if tFrom == tTo {
			internalEdges[tFrom] = append(internalEdges[tFrom], e)
		} else if tTo == tFrom+1 {
			adjEdges[tFrom] = append(adjEdges[tFrom], e)
		} else {
			bypassEdges = append(bypassEdges, e)
		}
	}

	// Reserve right-side bypass rail columns if there are long-span cross-tier edges
	railCount := len(bypassEdges)
	railSpacing := 3
	if maxW < 90 && railCount > 0 {
		railSpacing = 2
	}
	railZoneW := 0
	if railCount > 0 {
		railZoneW = railCount*railSpacing + 2
		if railZoneW > maxW/4 {
			railZoneW = maxW / 4
		}
	}
	contentW := maxW - railZoneW
	if contentW < 34 {
		contentW = maxW
		railZoneW = 0
	}

	// Compute internal ranks & box geometry for each tier
	boxes := make(map[string]*fcBox, len(g.nodes))
	tierInternalRanks := make([][][]string, len(tiers))

	for ti, t := range tiers {
		ranks := computeNodeRanks(t.nodeIDs, internalEdges[ti], reverseDir)
		// If a rank has too many nodes to fit side-by-side in contentW, split into sub-rows
		innerPad := 0
		if t.isSubgraph {
			innerPad = 4 // "│ " + " │"
		}
		availW := contentW - innerPad
		if availW < 24 {
			availW = 24
		}
		ranks = splitWideRanks(ranks, availW)
		t.ranks = ranks
		tierInternalRanks[ti] = ranks

		// Precompute box sizes for each rank
		for ri, rowNodes := range ranks {
			k := len(rowNodes)
			gap := 2
			if availW < 60 && k > 2 {
				gap = 1
			}
			slotW := (availW - gap*(k-1)) / k
			if slotW < 14 {
				slotW = 14
			}
			// Size each box tightly to its content (capped at slotW, min 12)
			rowBoxes := make([]*fcBox, k)
			maxH := 3
			for i, nid := range rowNodes {
				node := g.nodes[nid]
				textLimit := max(8, slotW-4)
				wrapped := WrapText(node.label, textLimit)
				w := min(slotW, max(maxLineWidth(wrapped)+4, 12))
				// If there's only 1 node in the row inside a wide subgraph, give it a balanced look
				if k == 1 && w < min(availW, maxLineWidth(wrapped)+4) {
					w = min(availW, maxLineWidth(wrapped)+4)
				}
				h := len(wrapped) + 2
				if node.shape == fcShapeCylinder {
					h = len(wrapped) + 3
				}
				if h > maxH {
					maxH = h
				}
				rowBoxes[i] = &fcBox{
					nodeID: nid,
					w:      w,
					h:      h,
					lines:  wrapped,
					rank:   ri,
				}
			}
			// Equalize height across sibling boxes on the same row for crisp visual alignment
			for _, b := range rowBoxes {
				b.h = maxH
				boxes[b.nodeID] = b
			}
		}

		// Compute tier natural width
		tierW := 0
		if t.isSubgraph && t.title != "" {
			tierW = min(contentW, StringWidth(t.title)+6)
		}
		for _, rowNodes := range ranks {
			k := len(rowNodes)
			gap := 2
			if availW < 60 && k > 2 {
				gap = 1
			}
			rowW := (k - 1) * gap
			for _, nid := range rowNodes {
				rowW += boxes[nid].w
			}
			if rowW+innerPad > tierW {
				tierW = rowW + innerPad
			}
		}
		if tierW > contentW {
			tierW = contentW
		}
		t.w = tierW
	}

	// Harmonize subgraph container widths so stacked layers look unified and architectural
	maxSubW := 0
	for _, t := range tiers {
		if t.isSubgraph && t.w > maxSubW {
			maxSubW = t.w
		}
	}
	if maxSubW > 0 {
		for _, t := range tiers {
			if t.isSubgraph {
				// Let subgraphs share the unified column width unless a bypass rail sits right beside a narrower tier
				t.w = maxSubW
			}
		}
	}
	if maxSubW == 0 {
		maxSubW = contentW
		for _, t := range tiers {
			if t.w > maxSubW {
				maxSubW = t.w
			}
		}
		if maxSubW > contentW {
			maxSubW = contentW
		}
	}

	// Assign X & Y coordinates top-to-bottom!
	curY := 0
	for ti, t := range tiers {
		t.x = 0
		if !t.isSubgraph && t.w < maxSubW {
			t.x = (maxSubW - t.w) / 2
		}
		t.y = curY

		innerY := curY
		innerLeft := t.x
		innerW := t.w
		if t.isSubgraph {
			innerY = curY + 1
			innerLeft = t.x + 2
			innerW = t.w - 4
		}

		for ri, rowNodes := range t.ranks {
			k := len(rowNodes)
			gap := 2
			if innerW < 60 && k > 2 {
				gap = 1
			}
			rowW := (k - 1) * gap
			rowH := 0
			for _, nid := range rowNodes {
				rowW += boxes[nid].w
				if boxes[nid].h > rowH {
					rowH = boxes[nid].h
				}
			}
			startX := innerLeft + max(0, (innerW-rowW)/2)
			if k == 1 && ri > 0 {
				startX = alignSingleChildUnderParent(rowNodes[0], ri, internalEdges[ti], boxes, innerLeft, innerW, startX)
			}

			bx := startX
			for _, nid := range rowNodes {
				b := boxes[nid]
				b.x = bx
				b.y = innerY
				bx += b.w + gap
			}
			innerY += rowH

			// Space for internal edges between rank ri and ri+1
			if ri+1 < len(t.ranks) {
				gapEdges := edgesBetweenRanks(internalEdges[ti], boxes, ri, ri+1)
				innerY += verticalGapHeight(gapEdges, innerW)
			}
		}

		if t.isSubgraph {
			t.h = (innerY - t.y) + 1 // bottom border at innerY
			curY = t.y + t.h
		} else {
			t.h = innerY - t.y
			curY = innerY
		}

		// Space between tier ti and tier ti+1 for cross-tier edges (and bypass label exit if any)
		if ti+1 < len(tiers) {
			gapEdges := adjEdges[ti]
			// Check if any bypass edge starts from tier ti or lands on tier ti+1
			extraH := verticalGapHeight(gapEdges, maxSubW)
			if extraH < 3 {
				extraH = 3
			}
			// Account for bypass edges starting in tier ti that carry a label
			for _, be := range bypassEdges {
				if nodeTier[be.from] == ti && be.label != "" {
					lblLines := WrapText(be.label, max(16, min(44, maxSubW/2)))
					need := len(lblLines) + 2
					if need > extraH {
						extraH = need
					}
				}
			}
			curY += extraH
		}
	}

	totalW := maxSubW
	if railZoneW > 0 {
		totalW = min(maxW, maxSubW+railZoneW)
	}
	canvas := NewCanvas(totalW, curY+2)

	// 1. Draw subgraph containers first (so edges/boxes sit cleanly on top)
	for _, t := range tiers {
		if !t.isSubgraph {
			continue
		}
		bs := RoundedBox(theme.subgraphBorder(t.colorIdx))
		if opts.ASCII {
			bs = ASCIIBox(theme.subgraphBorder(t.colorIdx))
		}
		canvas.DrawBoxWithTitle(t.x, t.y, t.w, t.h, t.title, bs, theme.subgraphTitle(t.colorIdx))
	}

	// 2. Draw internal & adjacent vertical edges BEFORE boxes? No, draw boxes first,
	// then draw connectors strictly in the gaps + notch intersections on borders!
	for _, nid := range g.nodeOrder {
		b := boxes[nid]
		if b == nil {
			continue
		}
		drawFlowNode(canvas, g.nodes[nid], b, opts, theme)
	}

	// 3. Draw internal rank-to-rank connectors inside each tier
	for ti, t := range tiers {
		innerLeft := t.x
		innerRight := t.x + t.w - 1
		if t.isSubgraph {
			innerLeft += 2
			innerRight -= 2
		}
		for ri := 0; ri+1 < len(t.ranks); ri++ {
			gapEdges := edgesBetweenRanks(internalEdges[ti], boxes, ri, ri+1)
			if len(gapEdges) == 0 {
				continue
			}
			// Find bottom of rank ri and top of rank ri+1
			yTop := 0
			for _, nid := range t.ranks[ri] {
				if b := boxes[nid]; b.y+b.h > yTop {
					yTop = b.y + b.h
				}
			}
			yBot := boxes[t.ranks[ri+1][0]].y
			drawVerticalGapEdges(canvas, gapEdges, boxes, yTop, yBot, innerLeft, innerRight, reverseDir, opts, theme)
		}
		// Handle internal skip-rank or back edges within the same tier cleanly
		for _, e := range internalEdges[ti] {
			bf, bt := boxes[e.from], boxes[e.to]
			if bf == nil || bt == nil {
				continue
			}
			if bt.rank != bf.rank+1 {
				bypassEdges = append(bypassEdges, e)
			}
		}
	}

	// 4. Draw adjacent tier-to-tier connectors
	for ti := 0; ti+1 < len(tiers); ti++ {
		gapEdges := adjEdges[ti]
		if len(gapEdges) == 0 {
			continue
		}
		yTop := tiers[ti].y + tiers[ti].h
		yBot := tiers[ti+1].y
		// Drop from source box down to tier boundary, then through gap, then to destination box!
		drawCrossTierGapEdges(canvas, gapEdges, boxes, tiers[ti], tiers[ti+1], yTop, yBot, 0, maxSubW-1, reverseDir, opts, theme)
	}

	// 5. Draw long-span / bypass edges on the clean right-side bypass rails!
	if len(bypassEdges) > 0 {
		// Recalculate available rail columns
		railStartX := maxSubW + 1
		if railStartX >= totalW {
			canvas.EnsureSize(maxSubW+len(bypassEdges)*2+2, canvas.Height())
			totalW = canvas.Width()
		}
		for idx, e := range bypassEdges {
			railX := min(totalW-1, railStartX+idx*railSpacing)
			if railX <= maxSubW {
				railX = totalW - 1
			}
			drawBypassEdge(canvas, e, boxes[e.from], boxes[e.to], tiers[nodeTier[e.from]], tiers[nodeTier[e.to]], railX, maxSubW, opts, theme)
		}
	}

	return canvas.Render()
}

func buildTopLevelTiers(g *fcGraph, reverseDir bool) []*fcTier {
	// Resolve every subgraph to its top-level ancestor subgraph
	topSub := func(subID string) string {
		cur := subID
		seen := map[string]bool{}
		for cur != "" {
			if seen[cur] {
				break
			}
			seen[cur] = true
			sg, ok := g.subgraphs[cur]
			if !ok || sg.parentID == "" {
				return cur
			}
			cur = sg.parentID
		}
		return cur
	}

	var tiers []*fcTier
	subToTier := make(map[string]*fcTier)
	var ungrouped []string

	colorIdx := 0
	for _, subID := range g.subOrder {
		sg := g.subgraphs[subID]
		if sg.parentID != "" {
			continue
		}
		t := &fcTier{
			isSubgraph: true,
			subID:      subID,
			title:      sg.title,
			colorIdx:   colorIdx,
			order:      len(tiers),
		}
		colorIdx++
		subToTier[subID] = t
		tiers = append(tiers, t)
	}

	for _, nid := range g.nodeOrder {
		n := g.nodes[nid]
		if n.subgraphID != "" {
			top := topSub(n.subgraphID)
			if t, ok := subToTier[top]; ok {
				t.nodeIDs = append(t.nodeIDs, nid)
				continue
			}
		}
		ungrouped = append(ungrouped, nid)
	}

	// Remove empty subgraph tiers
	var nonEmpty []*fcTier
	for _, t := range tiers {
		if len(t.nodeIDs) > 0 {
			nonEmpty = append(nonEmpty, t)
		}
	}
	tiers = nonEmpty

	if len(ungrouped) > 0 {
		tiers = append(tiers, &fcTier{
			isSubgraph: false,
			nodeIDs:    ungrouped,
			order:      len(tiers),
		})
	}

	if len(tiers) <= 1 {
		return tiers
	}

	// Topological sort of tiers preserving declaration order as tie-breaker
	nodeToTier := make(map[string]int)
	for ti, t := range tiers {
		for _, nid := range t.nodeIDs {
			nodeToTier[nid] = ti
		}
	}
	inDeg := make([]int, len(tiers))
	adj := make([][]int, len(tiers))
	seenEdge := make(map[[2]int]bool)
	for _, e := range g.edges {
		u, ok1 := nodeToTier[e.from]
		v, ok2 := nodeToTier[e.to]
		if !ok1 || !ok2 || u == v {
			continue
		}
		if reverseDir {
			u, v = v, u
		}
		key := [2]int{u, v}
		if !seenEdge[key] {
			seenEdge[key] = true
			adj[u] = append(adj[u], v)
			inDeg[v]++
		}
	}

	var ordered []*fcTier
	used := make([]bool, len(tiers))
	for len(ordered) < len(tiers) {
		picked := -1
		for i := range tiers {
			if !used[i] && inDeg[i] == 0 {
				picked = i
				break
			}
		}
		if picked < 0 {
			// Cycle between tiers: pick first remaining by declaration order
			for i := range tiers {
				if !used[i] {
					picked = i
					break
				}
			}
		}
		used[picked] = true
		ordered = append(ordered, tiers[picked])
		for _, nxt := range adj[picked] {
			inDeg[nxt]--
		}
	}
	return ordered
}

func computeNodeRanks(nodeIDs []string, edges []*fcEdge, reverseDir bool) [][]string {
	if len(nodeIDs) == 0 {
		return nil
	}
	nodeSet := make(map[string]bool, len(nodeIDs))
	orderIdx := make(map[string]int, len(nodeIDs))
	for i, id := range nodeIDs {
		nodeSet[id] = true
		orderIdx[id] = i
	}

	adj := make(map[string][]string)
	inDeg := make(map[string]int)
	for _, id := range nodeIDs {
		inDeg[id] = 0
	}

	for _, e := range edges {
		u, v := e.from, e.to
		if reverseDir {
			u, v = v, u
		}
		if !nodeSet[u] || !nodeSet[v] || u == v {
			continue
		}
		adj[u] = append(adj[u], v)
		inDeg[v]++
	}

	rank := make(map[string]int, len(nodeIDs))
	// Longest-path Kahn layering (breaks cycles gracefully)
	inDegCopy := make(map[string]int, len(nodeIDs))
	for k, v := range inDeg {
		inDegCopy[k] = v
	}
	visited := make(map[string]bool, len(nodeIDs))
	for len(visited) < len(nodeIDs) {
		var ready []string
		for _, id := range nodeIDs {
			if !visited[id] && inDegCopy[id] == 0 {
				ready = append(ready, id)
			}
		}
		if len(ready) == 0 {
			// Break cycle with earliest unvisited node
			for _, id := range nodeIDs {
				if !visited[id] {
					ready = append(ready, id)
					break
				}
			}
		}
		for _, u := range ready {
			visited[u] = true
			for _, v := range adj[u] {
				if !visited[v] && rank[u]+1 > rank[v] {
					rank[v] = rank[u] + 1
				}
				inDegCopy[v]--
			}
		}
	}

	maxRank := 0
	for _, r := range rank {
		if r > maxRank {
			maxRank = r
		}
	}
	ranks := make([][]string, maxRank+1)
	for _, id := range nodeIDs {
		r := rank[id]
		ranks[r] = append(ranks[r], id)
	}
	for r := range ranks {
		sort.SliceStable(ranks[r], func(i, j int) bool {
			return orderIdx[ranks[r][i]] < orderIdx[ranks[r][j]]
		})
	}
	// Compact empty ranks if any
	var compact [][]string
	for _, row := range ranks {
		if len(row) > 0 {
			compact = append(compact, row)
		}
	}
	return compact
}

func splitWideRanks(ranks [][]string, availW int) [][]string {
	maxPerRow := max(1, availW/22)
	if maxPerRow > 4 {
		maxPerRow = 4
	}
	var out [][]string
	for _, row := range ranks {
		for i := 0; i < len(row); i += maxPerRow {
			end := min(len(row), i+maxPerRow)
			out = append(out, row[i:end])
		}
	}
	return out
}

func edgesBetweenRanks(edges []*fcEdge, boxes map[string]*fcBox, r1, r2 int) []*fcEdge {
	var out []*fcEdge
	for _, e := range edges {
		b1, ok1 := boxes[e.from]
		b2, ok2 := boxes[e.to]
		if ok1 && ok2 && b1.rank == r1 && b2.rank == r2 {
			out = append(out, e)
		}
	}
	return out
}

func verticalGapHeight(edges []*fcEdge, availW int) int {
	if len(edges) == 0 {
		return 1
	}
	hasLabel := false
	maxLblLines := 0
	labelW := max(16, min(46, availW/max(1, len(edges))-2))
	for _, e := range edges {
		if e.label != "" {
			hasLabel = true
			ls := WrapText(e.label, labelW)
			if len(ls) > maxLblLines {
				maxLblLines = len(ls)
			}
		}
	}
	// Check if any edge needs horizontal routing (srcX != dstX)
	if hasLabel {
		return max(3, maxLblLines+2)
	}
	return 3
}

func drawFlowNode(c *Canvas, n *fcNode, b *fcBox, opts Options, theme Theme) {
	borderStyle := theme.Border
	if n.shape == fcShapeDiamond || n.shape == fcShapeHexagon {
		borderStyle = theme.NodeAccent
	}

	var bs BoxStyle
	if opts.ASCII {
		bs = ASCIIBox(borderStyle)
	} else {
		switch n.shape {
		case fcShapeRounded, fcShapeStadium, fcShapeCircle:
			bs = RoundedBox(borderStyle)
		case fcShapeSubroutine:
			bs = DoubleBox(borderStyle)
		case fcShapeDiamond:
			bs = BoxStyle{
				TL: '◇', TR: '◇', BL: '◇', BR: '◇',
				H: '─', V: '│',
				BorderStyle:   borderStyle,
				ClearInterior: true,
			}
		case fcShapeCylinder:
			bs = RoundedBox(borderStyle)
		case fcShapeRect, fcShapeHexagon, fcShapeParallelogram:
			bs = SquareBox(borderStyle)
		}
	}

	c.DrawBox(b.x, b.y, b.w, b.h, bs)
	if n.shape == fcShapeCylinder && !opts.ASCII && b.h >= 4 {
		c.Set(b.x, b.y+1, '├', borderStyle)
		c.Set(b.x+b.w-1, b.y+1, '┤', borderStyle)
		for rx := b.x + 1; rx < b.x+b.w-1; rx++ {
			c.Set(rx, b.y+1, '─', borderStyle)
		}
		for li, ln := range b.lines {
			c.WriteTextCentered(b.x+2, b.y+2+li, b.w-4, ln, theme.NodeText)
		}
		return
	}

	innerH := b.h - 2
	vOff := max(0, (innerH-len(b.lines))/2)
	for li, ln := range b.lines {
		c.WriteTextCentered(b.x+2, b.y+1+vOff+li, b.w-4, ln, theme.NodeText)
	}
}

func drawVerticalGapEdges(c *Canvas, edges []*fcEdge, boxes map[string]*fcBox, yTop, yBot, minX, maxX int, reverseDir bool, opts Options, theme Theme) {
	if yBot <= yTop {
		return
	}
	busY := yTop + (yBot-yTop)/2
	if busY >= yBot {
		busY = yBot - 1
	}

	for _, e := range edges {
		bf := boxes[e.from]
		bt := boxes[e.to]
		if bf == nil || bt == nil {
			continue
		}
		x1, x2 := pickConnectorCols(bf, bt)
		drawOrthogonalVerticalEdge(c, x1, yTop, x2, yBot, busY, e, reverseDir, opts, theme)
	}

	// Render edge labels cleanly on top of connector shafts
	drawGapEdgeLabels(c, edges, boxes, yTop, yBot, minX, maxX, theme)
}

// pickConnectorCols chooses clean source/target X columns; if the two boxes
// overlap generously horizontally and centers are within 2 cols, snap to a
// single straight vertical spine instead of a tiny 1-col jog.
func pickConnectorCols(bf, bt *fcBox) (int, int) {
	x1 := bf.x + bf.w/2
	x2 := bt.x + bt.w/2
	if x1 != x2 && absInt(x1-x2) <= 2 {
		// Check if x2 sits cleanly inside bf's interior
		if x2 >= bf.x+2 && x2 <= bf.x+bf.w-3 {
			return x2, x2
		}
		if x1 >= bt.x+2 && x1 <= bt.x+bt.w-3 {
			return x1, x1
		}
	}
	return x1, x2
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func drawCrossTierGapEdges(c *Canvas, edges []*fcEdge, boxes map[string]*fcBox, srcTier, dstTier *fcTier, yTop, yBot, minX, maxX int, reverseDir bool, opts Options, theme Theme) {
	if yBot <= yTop {
		return
	}
	busY := yTop + (yBot-yTop)/2
	if busY >= yBot {
		busY = yBot - 1
	}

	for _, e := range edges {
		bf := boxes[e.from]
		bt := boxes[e.to]
		if bf == nil || bt == nil {
			continue
		}
		x1, x2 := pickConnectorCols(bf, bt)

		// Extend vertical line cleanly through source subgraph bottom border (if inside subgraph)
		startY := bf.y + bf.h
		if srcTier.isSubgraph {
			for y := startY; y < yTop; y++ {
				if y == srcTier.y+srcTier.h-1 && !opts.ASCII {
					if c.GetRune(x1, y) == '─' {
						c.Set(x1, y, '┼', theme.Edge)
					}
				} else if c.GetRune(x1, y) == ' ' {
					c.MergeLine(x1, y, dirUp|dirDown, theme.Edge)
				}
			}
		}

		// Draw edge down to the destination tier top border (yBot-1 arrowhead pointing cleanly in,
		// NEVER overwriting the destination subgraph's title text on row yBot!)
		drawOrthogonalVerticalEdge(c, x1, yTop, x2, yBot, busY, e, reverseDir, opts, theme)
		if dstTier.isSubgraph && !opts.ASCII {
			// If destination subgraph top border at x2 is plain horizontal border '─', notch it subtly with '┬'
			// while leaving title text 100% untouched.
			if c.GetRune(x2, yBot) == '─' {
				c.Set(x2, yBot, '┬', theme.subgraphBorder(dstTier.colorIdx))
			}
		}
	}

	drawGapEdgeLabels(c, edges, boxes, yTop, yBot, minX, maxX, theme)
}

func alignSingleChildUnderParent(nid string, rank int, edges []*fcEdge, boxes map[string]*fcBox, innerLeft, innerW, fallback int) int {
	var parentXs []int
	for _, e := range edges {
		if e.to != nid {
			continue
		}
		if pb, ok := boxes[e.from]; ok && pb.rank == rank-1 {
			parentXs = append(parentXs, pb.x+pb.w/2)
		}
	}
	if len(parentXs) != 1 {
		return fallback
	}
	targetX := parentXs[0] - boxes[nid].w/2
	if targetX >= innerLeft && targetX+boxes[nid].w <= innerLeft+innerW {
		return targetX
	}
	return fallback
}

func drawOrthogonalVerticalEdge(c *Canvas, x1, yTop, x2, yBot, busY int, e *fcEdge, reverseDir bool, opts Options, theme Theme) {
	style := theme.Edge
	if e.cross {
		style = theme.Danger
	}
	vCh, hCh := edgeLineRunes(e.style, opts.ASCII)
	merge := !opts.ASCII && e.style == fcEdgeSolid

	if x1 == x2 {
		c.DrawVLine(x1, yTop, yBot-1, vCh, style, merge)
	} else {
		drawVerticalBusConnector(c, x1, yTop, x2, yBot, busY, vCh, hCh, style, merge)
	}

	if !e.noHead {
		head := verticalArrowHeadRune(reverseDir, e.cross, opts.ASCII)
		if reverseDir {
			c.Set(x1, yTop, head, style)
		} else {
			c.Set(x2, yBot-1, head, style)
		}
	}
	if e.biDir && !opts.ASCII {
		c.Set(x1, yTop, '▲', style)
	}
}

func edgeLineRunes(st fcEdgeStyle, ascii bool) (vCh, hCh rune) {
	if ascii {
		return '|', '-'
	}
	switch st {
	case fcEdgeDashed:
		return '┆', '┄'
	case fcEdgeThick:
		return '┃', '━'
	case fcEdgeSolid, fcEdgeLine:
		return '│', '─'
	}
	return '│', '─'
}

func drawVerticalBusConnector(c *Canvas, x1, yTop, x2, yBot, busY int, vCh, hCh rune, style string, merge bool) {
	if busY > yTop {
		c.DrawVLine(x1, yTop, busY-1, vCh, style, merge)
	}
	setBusCorner(c, x1, busY, x2 > x1, true, style, merge)

	lo, hi := min(x1, x2), max(x1, x2)
	if hi-lo > 1 {
		c.DrawHLine(lo+1, hi-1, busY, hCh, style, merge)
	}
	setBusCorner(c, x2, busY, x2 > x1, false, style, merge)

	if yBot-1 > busY {
		c.DrawVLine(x2, busY+1, yBot-1, vCh, style, merge)
	}
}

func setBusCorner(c *Canvas, x, y int, goingRight, isTop bool, style string, merge bool) {
	if !merge {
		c.Set(x, y, '+', style)
		return
	}
	switch {
	case isTop && goingRight:
		c.MergeLine(x, y, dirUp|dirRight, style)
	case isTop:
		c.MergeLine(x, y, dirUp|dirLeft, style)
	case goingRight:
		c.MergeLine(x, y, dirLeft|dirDown, style)
	default:
		c.MergeLine(x, y, dirRight|dirDown, style)
	}
}

func verticalArrowHeadRune(reverseDir, cross, ascii bool) rune {
	if ascii {
		switch {
		case cross:
			return 'X'
		case reverseDir:
			return '^'
		default:
			return 'v'
		}
	}
	switch {
	case cross:
		return '✕'
	case reverseDir:
		return '▲'
	default:
		return '▼'
	}
}

func drawGapEdgeLabels(c *Canvas, edges []*fcEdge, boxes map[string]*fcBox, yTop, yBot, minX, maxX int, theme Theme) {
	labeled := []*fcEdge{}
	for _, e := range edges {
		if e.label != "" {
			labeled = append(labeled, e)
		}
	}
	if len(labeled) == 0 || yBot-yTop < 2 {
		return
	}
	availW := max(16, maxX-minX+1)
	perEdgeW := max(16, min(46, availW/len(labeled)-2))

	for idx, e := range labeled {
		bf, bt := boxes[e.from], boxes[e.to]
		if bf == nil || bt == nil {
			continue
		}
		anchorX := (bf.x + bf.w/2 + bt.x + bt.w/2) / 2
		wrapped := WrapText(e.label, perEdgeW)
		maxLW := maxLineWidth(wrapped)

		// Spread labels cleanly if multiple labeled edges exist in the same gap
		lx := anchorX - maxLW/2
		if len(labeled) > 1 {
			slot := availW / len(labeled)
			lx = minX + idx*slot + max(0, (slot-maxLW)/2)
		}
		if lx < minX+1 {
			lx = minX + 1
		}
		if lx+maxLW > maxX {
			lx = max(minX+1, maxX-maxLW)
		}

		// Place label lines above the arrowhead row (yBot-1)
		usableRows := yBot - 1 - yTop
		if usableRows < 1 {
			usableRows = 1
		}
		if len(wrapped) > usableRows {
			wrapped = wrapped[:usableRows]
		}
		startY := yTop + max(0, (usableRows-len(wrapped))/2)
		for li, ln := range wrapped {
			lw := StringWidth(ln)
			for cx := max(minX, lx-1); cx <= min(maxX, lx+lw); cx++ {
				c.Set(cx, startY+li, ' ', "")
			}
			c.WriteText(lx, startY+li, ln, theme.EdgeLabel, maxX-lx+1)
		}
	}
}

func drawBypassEdge(c *Canvas, e *fcEdge, bf, bt *fcBox, srcTier, dstTier *fcTier, railX, contentRight int, opts Options, theme Theme) {
	if bf == nil || bt == nil {
		return
	}
	style := theme.Edge
	if e.cross {
		style = theme.Danger
	}
	hCh, vCh := '─', '│'
	if e.style == fcEdgeDashed {
		hCh, vCh = '┄', '┆'
	}
	if opts.ASCII {
		hCh, vCh = '-', '|'
	}

	// Start from the right edge midpoint of bf
	startY := bf.y + bf.h/2
	startX := bf.x + bf.w
	// End at the right edge midpoint of bt
	endY := bt.y + bt.h/2
	endX := bt.x + bt.w

	c.EnsureSize(railX+1, max(startY, endY)+2)

	// Draw horizontal exit from bf right edge to railX
	for x := startX; x < railX; x++ {
		if srcTier.isSubgraph && x == srcTier.x+srcTier.w-1 && !opts.ASCII {
			c.Set(x, startY, '┼', style)
		} else {
			c.Set(x, startY, hCh, style)
		}
	}

	// Corner at (railX, startY) -> vertical run to (railX, endY) -> corner at (railX, endY)
	if endY >= startY {
		tr, br := '╮', '╯'
		if opts.ASCII {
			tr, br = '+', '+'
		}
		c.Set(railX, startY, tr, style)
		for y := startY + 1; y < endY; y++ {
			c.Set(railX, y, vCh, style)
		}
		c.Set(railX, endY, br, style)
	} else {
		br, tr := '╯', '╮'
		if opts.ASCII {
			br, tr = '+', '+'
		}
		c.Set(railX, startY, br, style)
		for y := endY + 1; y < startY; y++ {
			c.Set(railX, y, vCh, style)
		}
		c.Set(railX, endY, tr, style)
	}

	// Draw horizontal entry from railX back to bt right edge
	for x := endX + 1; x < railX; x++ {
		if dstTier.isSubgraph && x == dstTier.x+dstTier.w-1 && !opts.ASCII {
			c.Set(x, endY, '┼', style)
		} else {
			c.Set(x, endY, hCh, style)
		}
	}
	head := '◀'
	if opts.ASCII {
		head = '<'
	}
	if !e.noHead {
		c.Set(endX, endY, head, style)
	}

	// Place bypass edge label cleanly in the gap right below srcTier (aligned on the right side near railX!)
	if e.label != "" {
		gapY := srcTier.y + srcTier.h
		maxLblW := max(16, min(44, contentRight/2))
		wrapped := WrapText("↳ "+e.label, maxLblW)
		lw := maxLineWidth(wrapped)
		lx := max(1, contentRight-lw-1)
		for li, ln := range wrapped {
			y := gapY + li
			if y < c.Height()-1 && y < dstTier.y {
				// Avoid overwriting an existing arrow head if possible
				for cx := lx; cx < min(contentRight, lx+StringWidth(ln)); cx++ {
					if r := c.GetRune(cx, y); r == ' ' || r == '│' {
						c.Set(cx, y, ' ', "")
					}
				}
				c.WriteText(lx, y, ln, theme.EdgeLabel, contentRight-lx)
			}
		}
	}
}

// tryRenderHorizontalFlowchart renders clean LR/RL flowcharts horizontally if they fit in MaxWidth.
func tryRenderHorizontalFlowchart(g *fcGraph, opts Options, theme Theme) (string, bool) {
	reverse := g.dir == fcDirRL
	ranks := computeNodeRanks(g.nodeOrder, g.edges, reverse)
	numRanks := len(ranks)
	if numRanks <= 1 {
		return "", false
	}

	// Calculate if horizontal layout fits cleanly inside opts.MaxWidth
	arrowGap := 5
	// Check if any edge has a label to expand gap slightly
	maxEdgeLbl := 0
	for _, e := range g.edges {
		if lw := StringWidth(e.label); lw > maxEdgeLbl {
			maxEdgeLbl = lw
		}
	}
	if maxEdgeLbl > 0 {
		arrowGap = min(14, max(6, maxEdgeLbl+3))
	}

	availForBoxes := opts.MaxWidth - (numRanks-1)*arrowGap
	if availForBoxes < numRanks*10 {
		// Too narrow for clean LR layout -> fall back to vertical compact layout
		return "", false
	}

	colMaxW := availForBoxes / numRanks
	if colMaxW > 26 {
		colMaxW = 26
	}

	boxes := make(map[string]*fcBox, len(g.nodes))
	colW := make([]int, numRanks)
	colH := make([]int, numRanks)

	for r, colNodes := range ranks {
		for _, nid := range colNodes {
			n := g.nodes[nid]
			wrapped := WrapText(n.label, max(6, colMaxW-4))
			w := min(colMaxW, max(maxLineWidth(wrapped)+4, 10))
			h := len(wrapped) + 2
			boxes[nid] = &fcBox{
				nodeID: nid,
				w:      w,
				h:      h,
				lines:  wrapped,
				rank:   r,
			}
			if w > colW[r] {
				colW[r] = w
			}
			colH[r] += h + 1
		}
		if colH[r] > 0 {
			colH[r]--
		}
	}

	totalW := (numRanks - 1) * arrowGap
	for _, w := range colW {
		totalW += w
	}
	if totalW > opts.MaxWidth {
		return "", false
	}

	totalH := 0
	for _, h := range colH {
		if h > totalH {
			totalH = h
		}
	}

	canvas := NewCanvas(totalW, totalH+2)
	curX := 0
	for r, colNodes := range ranks {
		startY := (totalH - colH[r]) / 2
		curY := startY
		for _, nid := range colNodes {
			b := boxes[nid]
			b.w = colW[r] // align boxes within same column
			b.x = curX
			b.y = curY
			drawFlowNode(canvas, g.nodes[nid], b, opts, theme)
			curY += b.h + 1
		}
		curX += colW[r] + arrowGap
	}

	// Draw horizontal edges between ranks
	for _, e := range g.edges {
		bf, bt := boxes[e.from], boxes[e.to]
		if bf == nil || bt == nil {
			continue
		}
		if reverse {
			bf, bt = bt, bf
		}
		if bt.rank != bf.rank+1 {
			continue
		}
		x1 := bf.x + bf.w
		y1 := bf.y + bf.h/2
		x2 := bt.x - 1
		y2 := bt.y + bt.h/2
		midX := (x1 + x2) / 2

		style := theme.Edge
		vCh, hCh := edgeLineRunes(e.style, opts.ASCII)
		merge := !opts.ASCII && e.style == fcEdgeSolid

		if y1 == y2 {
			canvas.DrawHLine(x1, x2-1, y1, hCh, style, merge)
		} else {
			drawHorizontalBusConnector(canvas, x1, y1, x2, y2, midX, vCh, hCh, style, merge, opts.ASCII)
		}

		if !e.noHead {
			head := horizontalArrowHeadRune(reverse, opts.ASCII)
			if reverse {
				canvas.Set(x1, y1, head, style)
			} else {
				canvas.Set(x2, y2, head, style)
			}
		}

		if e.label != "" && y1 > 0 {
			lbl := TruncateWidth(e.label, max(4, arrowGap-1))
			canvas.WriteTextCentered(x1, y1-1, arrowGap, lbl, theme.EdgeLabel)
		}
	}

	return canvas.Render(), true
}

func drawHorizontalBusConnector(c *Canvas, x1, y1, x2, y2, midX int, vCh, hCh rune, style string, merge, ascii bool) {
	if midX > x1 {
		c.DrawHLine(x1, midX-1, y1, hCh, style, merge)
	}
	switch {
	case ascii:
		c.Set(midX, y1, '+', style)
		c.Set(midX, y2, '+', style)
	case y2 > y1:
		c.MergeLine(midX, y1, dirLeft|dirDown, style)
		c.MergeLine(midX, y2, dirUp|dirRight, style)
	default:
		c.MergeLine(midX, y1, dirLeft|dirUp, style)
		c.MergeLine(midX, y2, dirDown|dirRight, style)
	}
	loY, hiY := min(y1, y2), max(y1, y2)
	if hiY-loY > 1 {
		c.DrawVLine(midX, loY+1, hiY-1, vCh, style, merge)
	}
	if x2-1 > midX {
		c.DrawHLine(midX+1, x2-1, y2, hCh, style, merge)
	}
}

func horizontalArrowHeadRune(reverse, ascii bool) rune {
	if ascii {
		if reverse {
			return '<'
		}
		return '>'
	}
	if reverse {
		return '◀'
	}
	return '▶'
}

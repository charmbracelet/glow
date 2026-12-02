package mermaid

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// ============================================================================
// State Diagram (stateDiagram / stateDiagram-v2)
// ============================================================================

var (
	reStateAlias = regexp.MustCompile(`^state\s+"([^"]+)"\s+as\s+(\S+)`)
	reStateTrans = regexp.MustCompile(`^(\[\*\]|\S+)\s*-->\s*(\[\*\]|\S+)(?:\s*:\s*(.*))?$`)
)

func renderStateDiagram(src string, opts Options, theme Theme) (string, error) {
	// Convert stateDiagram cleanly into an fcGraph with start/end circle markers
	g := newFCGraph(fcDirTD)
	aliases := map[string]string{}
	startCount := 0
	endCount := 0
	var subStack []string
	curSub := func() string {
		if len(subStack) == 0 {
			return ""
		}
		return subStack[len(subStack)-1]
	}

	for _, raw := range strings.Split(src, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "%%") {
			continue
		}
		lower := strings.ToLower(line)
		if strings.HasPrefix(lower, "statediagram") {
			continue
		}
		if strings.HasPrefix(lower, "direction ") {
			switch strings.ToUpper(strings.TrimSpace(line[len("direction "):])) {
			case "LR":
				g.dir = fcDirLR
			case "RL":
				g.dir = fcDirRL
			}
			continue
		}
		if line == "}" {
			if len(subStack) > 0 {
				subStack = subStack[:len(subStack)-1]
			}
			continue
		}
		if strings.HasPrefix(lower, "state ") && strings.HasSuffix(line, "{") {
			title := strings.TrimSpace(strings.TrimSuffix(line[len("state "):], "{"))
			title = unquoteLabel(title)
			id := fmt.Sprintf("state_sub_%d", len(g.subOrder))
			g.subgraphs[id] = &fcSubgraph{
				id:       id,
				title:    title,
				parentID: curSub(),
				order:    len(g.subOrder),
			}
			g.subOrder = append(g.subOrder, id)
			subStack = append(subStack, id)
			continue
		}
		if m := reStateAlias.FindStringSubmatch(line); m != nil {
			aliases[m[2]] = m[1]
			g.ensureNode(m[2], m[1], fcShapeRounded, true, curSub())
			continue
		}
		if m := reStateTrans.FindStringSubmatch(line); m != nil {
			fromID := ensureStateEndpoint(g, aliases, m[1], true, &startCount, opts.ASCII, curSub())
			toID := ensureStateEndpoint(g, aliases, m[2], false, &endCount, opts.ASCII, curSub())
			g.edges = append(g.edges, &fcEdge{
				from:  fromID,
				to:    toID,
				label: strings.TrimSpace(m[3]),
				style: fcEdgeSolid,
				order: len(g.edges),
			})
			continue
		}
		// State description: StateName : description
		if idx := strings.Index(line, ":"); idx > 0 && !strings.HasPrefix(lower, "note ") {
			sid := strings.TrimSpace(line[:idx])
			desc := strings.TrimSpace(line[idx+1:])
			if !strings.Contains(sid, " ") && desc != "" {
				n := g.ensureNode(sid, sid+"\n"+desc, fcShapeRounded, true, curSub())
				aliases[sid] = n.label
			}
		}
	}

	if len(g.nodeOrder) == 0 {
		return "", fmt.Errorf("empty state diagram")
	}
	return renderVerticalFlowchart(g, opts, theme), nil
}

func ensureStateEndpoint(g *fcGraph, aliases map[string]string, id string, isStart bool, counter *int, ascii bool, sub string) string {
	if id == "[*]" {
		*counter++
		if isStart {
			nid := fmt.Sprintf("__start_%d", *counter)
			lbl := "◉ Start"
			if ascii {
				lbl = "(o) Start"
			}
			g.ensureNode(nid, lbl, fcShapeCircle, true, sub)
			return nid
		}
		nid := fmt.Sprintf("__end_%d", *counter)
		lbl := "◎ End"
		if ascii {
			lbl = "((x)) End"
		}
		g.ensureNode(nid, lbl, fcShapeCircle, true, sub)
		return nid
	}
	lbl := aliases[id]
	if lbl == "" {
		lbl = id
	}
	g.ensureNode(id, lbl, fcShapeRounded, aliases[id] != "", sub)
	return id
}

// ============================================================================
// Class Diagram (classDiagram)
// ============================================================================

type umlClass struct {
	name    string
	fields  []string
	methods []string
}

type umlRel struct {
	from, to, arrow, label string
}

var (
	reClassStart = regexp.MustCompile(`^class\s+(\S+)(?:\s*\{)?$`)
	reClassRel   = regexp.MustCompile(`^(\S+)\s+(<\|--|--\|>|\*--|o--|<--|\.\.\|>|<\|\.\.|\.\.>|-->|--)\s+(\S+)(?:\s*:\s*(.*))?$`)
)

func renderClassDiagram(src string, opts Options, theme Theme) (string, error) {
	classes := map[string]*umlClass{}
	var order []string
	var rels []umlRel

	ensureClass := func(name string) *umlClass {
		name = strings.TrimSpace(name)
		if c, ok := classes[name]; ok {
			return c
		}
		c := &umlClass{name: name}
		classes[name] = c
		order = append(order, name)
		return c
	}

	var curClass *umlClass
	for _, raw := range strings.Split(src, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "%%") {
			continue
		}
		lower := strings.ToLower(line)
		if strings.HasPrefix(lower, "classdiagram") || strings.HasPrefix(lower, "direction ") {
			continue
		}
		if curClass != nil {
			if line == "}" {
				curClass = nil
				continue
			}
			if strings.Contains(line, "(") {
				curClass.methods = append(curClass.methods, line)
			} else {
				curClass.fields = append(curClass.fields, line)
			}
			continue
		}
		if m := reClassStart.FindStringSubmatch(line); m != nil {
			c := ensureClass(m[1])
			if strings.HasSuffix(line, "{") {
				curClass = c
			}
			continue
		}
		if m := reClassRel.FindStringSubmatch(line); m != nil {
			ensureClass(m[1])
			ensureClass(m[3])
			rels = append(rels, umlRel{from: m[1], to: m[3], arrow: m[2], label: strings.TrimSpace(m[4])})
			continue
		}
		// Inline member: ClassName : +method()
		if idx := strings.Index(line, ":"); idx > 0 {
			cname := strings.TrimSpace(line[:idx])
			member := strings.TrimSpace(line[idx+1:])
			if !strings.Contains(cname, " ") && member != "" {
				c := ensureClass(cname)
				if strings.Contains(member, "(") {
					c.methods = append(c.methods, member)
				} else {
					c.fields = append(c.fields, member)
				}
			}
		}
	}

	if len(order) == 0 {
		return "", fmt.Errorf("empty class diagram")
	}

	// Render structured UML class cards arranged cleanly within MaxWidth, followed by relationship summary
	maxW := opts.MaxWidth
	cols := 2
	if len(order) == 1 || maxW < 62 {
		cols = 1
	} else if len(order) >= 3 && maxW >= 100 {
		cols = 3
	}
	gap := 2
	cardW := (maxW - gap*(cols-1)) / cols
	if cardW > 42 {
		cardW = 42
	}

	type renderedCard struct {
		lines []string
		w, h  int
	}
	cards := make([]renderedCard, len(order))
	for i, name := range order {
		cl := classes[name]
		innerW := max(10, cardW-4)
		var content []string
		content = append(content, TruncateWidth(cl.name, innerW))
		if len(cl.fields) > 0 {
			content = append(content, "---SEP---")
			for _, f := range cl.fields {
				content = append(content, WrapText(f, innerW)...)
			}
		}
		if len(cl.methods) > 0 {
			content = append(content, "---SEP---")
			for _, m := range cl.methods {
				content = append(content, WrapText(m, innerW)...)
			}
		}
		w := 14
		for _, ln := range content {
			if ln != "---SEP---" {
				if lw := StringWidth(ln) + 4; lw > w {
					w = lw
				}
			}
		}
		if w > cardW {
			w = cardW
		}
		cards[i] = renderedCard{lines: content, w: w, h: len(content) + 2}
	}

	canvas := NewCanvas(maxW, 40)
	curY := 0
	for rowStart := 0; rowStart < len(cards); rowStart += cols {
		rowEnd := min(len(cards), rowStart+cols)
		rowH := 0
		rowTotalW := (rowEnd - rowStart - 1) * gap
		for i := rowStart; i < rowEnd; i++ {
			if cards[i].h > rowH {
				rowH = cards[i].h
			}
			rowTotalW += cards[i].w
		}
		canvas.EnsureSize(maxW, curY+rowH+2)
		bx := max(0, (maxW-rowTotalW)/2)
		for i := rowStart; i < rowEnd; i++ {
			rc := cards[i]
			bs := SquareBox(theme.Border)
			if opts.ASCII {
				bs = ASCIIBox(theme.Border)
			}
			canvas.DrawBox(bx, curY, rc.w, rowH, bs)
			for li, ln := range rc.lines {
				y := curY + 1 + li
				if ln == "---SEP---" {
					ml, mr, hCh := '├', '┤', '─'
					if opts.ASCII {
						ml, mr, hCh = '+', '+', '-'
					}
					canvas.Set(bx, y, ml, theme.Border)
					canvas.Set(bx+rc.w-1, y, mr, theme.Border)
					for rx := bx + 1; rx < bx+rc.w-1; rx++ {
						canvas.Set(rx, y, hCh, theme.Border)
					}
				} else if li == 0 {
					canvas.WriteTextCentered(bx+2, y, rc.w-4, ln, theme.Header)
				} else {
					canvas.WriteText(bx+2, y, ln, theme.NodeText, rc.w-4)
				}
			}
			bx += rc.w + gap
		}
		curY += rowH + 1
	}

	if len(rels) > 0 {
		canvas.EnsureSize(maxW, curY+len(rels)+3)
		relHeader := "Relations:"
		canvas.WriteText(2, curY, relHeader, theme.Header, maxW-4)
		curY++
		for _, r := range rels {
			line := fmt.Sprintf("  %s  %s  %s", r.from, prettyUMLArrow(r.arrow, opts.ASCII), r.to)
			if r.label != "" {
				line += "  (" + r.label + ")"
			}
			canvas.WriteText(2, curY, TruncateWidth(line, maxW-4), theme.EdgeLabel, maxW-4)
			curY++
		}
	}

	return canvas.Render(), nil
}

func prettyUMLArrow(a string, ascii bool) string {
	if ascii {
		return a
	}
	switch a {
	case "<|--":
		return "◁──"
	case "--|>":
		return "──▷"
	case "*--":
		return "◆──"
	case "o--":
		return "◇──"
	case "..|>":
		return "┄┄▷"
	case "<|..":
		return "◁┄┄"
	case "..>":
		return "┄┄▶"
	case opArrowSolid:
		return "──▶"
	case "<--":
		return "◀──"
	default:
		return "───"
	}
}

// ============================================================================
// ER Diagram (erDiagram)
// ============================================================================

var reERRel = regexp.MustCompile(`^(\S+)\s+([}|o]{1,2}--[|{o]{1,2}|[}|o]{1,2}\.\.[|{o]{1,2})\s+(\S+)\s*:\s*(.*)$`)

func renderERDiagram(src string, opts Options, theme Theme) (string, error) {
	// Reuse UML card renderer semantics with ER entities + relationships
	entities := map[string]*umlClass{}
	var order []string
	var rels []umlRel

	ensureEnt := func(name string) *umlClass {
		name = strings.TrimSpace(name)
		if e, ok := entities[name]; ok {
			return e
		}
		e := &umlClass{name: name}
		entities[name] = e
		order = append(order, name)
		return e
	}

	var curEnt *umlClass
	for _, raw := range strings.Split(src, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "%%") || strings.HasPrefix(strings.ToLower(line), "erdiagram") {
			continue
		}
		if curEnt != nil {
			if line == "}" {
				curEnt = nil
				continue
			}
			curEnt.fields = append(curEnt.fields, line)
			continue
		}
		if strings.HasSuffix(line, "{") {
			name := strings.TrimSpace(strings.TrimSuffix(line, "{"))
			curEnt = ensureEnt(name)
			continue
		}
		if m := reERRel.FindStringSubmatch(line); m != nil {
			ensureEnt(m[1])
			ensureEnt(m[3])
			rels = append(rels, umlRel{from: m[1], to: m[3], arrow: m[2], label: unquoteLabel(m[4])})
		}
	}

	if len(order) == 0 {
		return "", fmt.Errorf("empty ER diagram")
	}

	// Render entities cleanly using a synthetic classDiagram representation
	var sb strings.Builder
	sb.WriteString("classDiagram\n")
	for _, name := range order {
		e := entities[name]
		sb.WriteString("class " + e.name + " {\n")
		for _, f := range e.fields {
			sb.WriteString("  " + f + "\n")
		}
		sb.WriteString("}\n")
	}
	for _, r := range rels {
		fmt.Fprintf(&sb, "%s --> %s : %s %s\n", r.from, r.to, r.arrow, r.label)
	}
	return renderClassDiagram(sb.String(), opts, theme)
}

// ============================================================================
// Pie Chart (pie)
// ============================================================================

var rePieSlice = regexp.MustCompile(`^"([^"]+)"\s*:\s*([0-9]+(?:\.[0-9]+)?)$`)

func renderPieChart(src string, opts Options, theme Theme) (string, error) {
	type slice struct {
		label string
		val   float64
	}
	title := ""
	var slices []slice
	total := 0.0

	for _, raw := range strings.Split(src, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "%%") {
			continue
		}
		lower := strings.ToLower(line)
		if strings.HasPrefix(lower, "pie") {
			if idx := strings.Index(lower, "title "); idx >= 0 {
				title = strings.TrimSpace(line[idx+6:])
			}
			continue
		}
		if strings.HasPrefix(lower, "title ") {
			title = strings.TrimSpace(line[6:])
			continue
		}
		if m := rePieSlice.FindStringSubmatch(line); m != nil {
			v, err := strconv.ParseFloat(m[2], 64)
			if err == nil && v >= 0 {
				slices = append(slices, slice{label: m[1], val: v})
				total += v
			}
		}
	}

	if len(slices) == 0 || total <= 0 {
		return "", fmt.Errorf("empty pie chart")
	}

	maxW := opts.MaxWidth
	boxW := min(maxW, 76)
	innerW := boxW - 4

	maxLblW := 0
	for _, s := range slices {
		if lw := StringWidth(s.label); lw > maxLblW {
			maxLblW = lw
		}
	}
	lblColW := min(maxLblW, innerW/3)
	if lblColW < 8 {
		lblColW = 8
	}
	statW := 16 // " 100.0% (1234)"
	barMaxW := max(10, innerW-lblColW-statW-2)

	h := len(slices) + 4
	if title == "" {
		title = "Pie Chart"
	}
	canvas := NewCanvas(boxW, h)
	bs := RoundedBox(theme.Border)
	if opts.ASCII {
		bs = ASCIIBox(theme.Border)
	}
	canvas.DrawBoxWithTitle(0, 0, boxW, h, title, bs, theme.Header)

	blocks := []rune{' ', '▏', '▎', '▍', '▌', '▋', '▊', '▉', '█'}
	for i, s := range slices {
		y := 2 + i
		pct := s.val / total * 100
		lbl := TruncateWidth(s.label, lblColW)
		canvas.WriteText(2, y, lbl, theme.NodeText, lblColW)

		// Bar
		barX := 2 + lblColW + 1
		exact := (s.val / total) * float64(barMaxW)
		full := int(math.Floor(exact))
		rem := int(math.Round((exact - float64(full)) * 8))
		if full == 0 && rem == 0 && s.val > 0 {
			rem = 1
		}
		var bar strings.Builder
		if opts.ASCII {
			bar.WriteString(strings.Repeat("#", max(1, int(math.Round(exact)))))
		} else {
			bar.WriteString(strings.Repeat("█", full))
			if rem > 0 && full < barMaxW {
				bar.WriteRune(blocks[min(rem, 8)])
			}
		}
		barStr := bar.String()
		canvas.WriteText(barX, y, barStr, theme.barColor(i), barMaxW)

		stat := fmt.Sprintf(" %5.1f%% (%g)", pct, s.val)
		canvas.WriteText(barX+StringWidth(barStr), y, stat, theme.Muted, boxW-2-(barX+StringWidth(barStr)))
	}

	return canvas.Render(), nil
}

// ============================================================================
// Gantt Chart (gantt)
// ============================================================================

func renderGanttChart(src string, opts Options, theme Theme) (string, error) {
	type task struct {
		section string
		name    string
		meta    string
	}
	title := "Gantt"
	curSection := ""
	var tasks []task

	for _, raw := range strings.Split(src, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "%%") {
			continue
		}
		lower := strings.ToLower(line)
		if strings.HasPrefix(lower, "gantt") || strings.HasPrefix(lower, "dateformat") ||
			strings.HasPrefix(lower, "axisformat") || strings.HasPrefix(lower, "excludes") ||
			strings.HasPrefix(lower, "todaymarker") {
			continue
		}
		if strings.HasPrefix(lower, "title ") {
			title = strings.TrimSpace(line[6:])
			continue
		}
		if strings.HasPrefix(lower, "section ") {
			curSection = strings.TrimSpace(line[8:])
			continue
		}
		if idx := strings.Index(line, ":"); idx > 0 {
			tasks = append(tasks, task{
				section: curSection,
				name:    strings.TrimSpace(line[:idx]),
				meta:    strings.TrimSpace(line[idx+1:]),
			})
		}
	}

	if len(tasks) == 0 {
		return "", fmt.Errorf("empty gantt chart")
	}

	maxW := opts.MaxWidth
	boxW := min(maxW, 88)
	innerW := boxW - 4
	nameW := min(28, innerW/3)
	trackW := max(16, innerW-nameW-2)

	// Calculate rows needed (tasks + section headers)
	type row struct {
		isSection bool
		text      string
		secIdx    int
		taskIdx   int
	}
	var rows []row
	lastSec := "\x00"
	secIdx := -1
	for i, t := range tasks {
		if t.section != lastSec && t.section != "" {
			secIdx++
			rows = append(rows, row{isSection: true, text: t.section, secIdx: secIdx})
			lastSec = t.section
		}
		rows = append(rows, row{isSection: false, text: t.name, secIdx: max(0, secIdx), taskIdx: i})
	}

	canvas := NewCanvas(boxW, len(rows)+3)
	bs := RoundedBox(theme.Border)
	if opts.ASCII {
		bs = ASCIIBox(theme.Border)
	}
	canvas.DrawBoxWithTitle(0, 0, boxW, len(rows)+3, title, bs, theme.Header)

	step := max(1, trackW/max(1, len(tasks)+1))
	barW := max(4, min(trackW/3, step*2))
	for ri, r := range rows {
		y := 2 + ri
		if r.isSection {
			canvas.WriteText(2, y, "▸ "+TruncateWidth(r.text, innerW-2), theme.subgraphTitle(r.secIdx), innerW)
			continue
		}
		canvas.WriteText(3, y, TruncateWidth(r.text, nameW-1), theme.NodeText, nameW-1)
		trackX := 2 + nameW + 1
		// Subtle track background
		trackCh := '·'
		if opts.ASCII {
			trackCh = '.'
		}
		for tx := 0; tx < trackW; tx++ {
			canvas.Set(trackX+tx, y, trackCh, theme.Muted)
		}
		// Staggered timeline bar
		start := (r.taskIdx * (trackW - barW)) / max(1, len(tasks)-1)
		if len(tasks) == 1 {
			start = 0
		}
		barCh := '█'
		if opts.ASCII {
			barCh = '#'
		}
		for bx := start; bx < min(trackW, start+barW); bx++ {
			canvas.Set(trackX+bx, y, barCh, theme.barColor(r.secIdx))
		}
	}

	return canvas.Render(), nil
}

// ============================================================================
// Mindmap (mindmap)
// ============================================================================

func renderMindmap(src string, opts Options, theme Theme) (string, error) {
	type mmNode struct {
		indent int
		label  string
	}
	var nodes []mmNode
	for _, raw := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "%%") || strings.EqualFold(trimmed, "mindmap") {
			continue
		}
		indent := len(raw) - len(strings.TrimLeft(raw, " \t"))
		// Strip shape delimiters like root((Title)), (Title), [Title], {{Title}}
		lbl := trimmed
		if strings.HasPrefix(lbl, "root") {
			lbl = strings.TrimSpace(lbl[4:])
		}
		for _, pair := range [][2]string{{"((", "))"}, {"{{", "}}"}, {"(", ")"}, {"[", "]"}} {
			if strings.HasPrefix(lbl, pair[0]) && strings.HasSuffix(lbl, pair[1]) && len(lbl) > len(pair[0])+len(pair[1]) {
				lbl = lbl[len(pair[0]) : len(lbl)-len(pair[1])]
				break
			}
		}
		nodes = append(nodes, mmNode{indent: indent, label: unquoteLabel(lbl)})
	}
	if len(nodes) == 0 {
		return "", fmt.Errorf("empty mindmap")
	}

	// Normalize indentation depths
	var indentStack []int
	depths := make([]int, len(nodes))
	for i, n := range nodes {
		for len(indentStack) > 0 && indentStack[len(indentStack)-1] >= n.indent {
			indentStack = indentStack[:len(indentStack)-1]
		}
		depths[i] = len(indentStack)
		indentStack = append(indentStack, n.indent)
	}

	maxW := opts.MaxWidth
	hasSibling := func(idx, depth int) bool {
		for j := idx + 1; j < len(nodes); j++ {
			if depths[j] < depth {
				return false
			}
			if depths[j] == depth {
				return true
			}
		}
		return false
	}
	var lines []string
	for i, n := range nodes {
		line := mindmapBranchPrefix(i, depths, hasSibling, opts.ASCII) + n.label
		lines = append(lines, TruncateWidth(line, maxW-4))
	}

	boxW := min(maxW, maxLineWidth(lines)+4)
	canvas := NewCanvas(boxW, len(lines)+2)
	bs := RoundedBox(theme.Border)
	if opts.ASCII {
		bs = ASCIIBox(theme.Border)
	}
	canvas.DrawBoxWithTitle(0, 0, boxW, len(lines)+2, "Mindmap", bs, theme.Header)
	for i, ln := range lines {
		st := theme.NodeText
		switch depths[i] {
		case 0:
			st = theme.Header
		case 1:
			st = theme.subgraphTitle(i)
		}
		canvas.WriteText(2, 1+i, ln, st, boxW-4)
	}
	return canvas.Render(), nil
}

func mindmapBranchPrefix(idx int, depths []int, hasSibling func(int, int) bool, ascii bool) string {
	d := depths[idx]
	if d <= 0 {
		return ""
	}
	bar, branchMid, branchEnd := "│  ", "├─ ", "╰─ "
	if ascii {
		bar, branchMid, branchEnd = "|  ", "|- ", "`- "
	}
	var prefix strings.Builder
	for lv := 1; lv < d; lv++ {
		anc := idx - 1
		for anc >= 0 && depths[anc] > lv {
			anc--
		}
		if anc >= 0 && hasSibling(anc, lv) {
			prefix.WriteString(bar)
		} else {
			prefix.WriteString("   ")
		}
	}
	if hasSibling(idx, d) {
		prefix.WriteString(branchMid)
	} else {
		prefix.WriteString(branchEnd)
	}
	return prefix.String()
}

// ============================================================================
// Git Graph (gitGraph)
// ============================================================================

func renderGitGraph(src string, opts Options, theme Theme) (string, error) {
	type gitRow struct {
		branchIdx int
		kind      string // "commit", "branch", "merge"
		label     string
		mergeFrom int
	}
	branches := []string{"main"}
	branchMap := map[string]int{"main": 0}
	curBranch := 0
	commitNum := 0
	var rows []gitRow

	reID := regexp.MustCompile(`id:\s*"([^"]+)"`)
	for _, raw := range strings.Split(src, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "%%") || strings.HasPrefix(strings.ToLower(line), "gitgraph") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		switch strings.ToLower(fields[0]) {
		case "commit":
			commitNum++
			lbl := fmt.Sprintf("c%d", commitNum)
			if m := reID.FindStringSubmatch(line); m != nil {
				lbl = m[1]
			}
			rows = append(rows, gitRow{branchIdx: curBranch, kind: "commit", label: lbl})
		case gitKindBr:
			if len(fields) >= 2 {
				bname := fields[1]
				if _, ok := branchMap[bname]; !ok {
					branchMap[bname] = len(branches)
					branches = append(branches, bname)
				}
				curBranch = branchMap[bname]
				rows = append(rows, gitRow{branchIdx: curBranch, kind: gitKindBr, label: "branch " + bname})
			}
		case "checkout", "switch":
			if len(fields) >= 2 {
				if idx, ok := branchMap[fields[1]]; ok {
					curBranch = idx
				}
			}
		case gitKindMerge:
			if len(fields) >= 2 {
				srcIdx := branchMap[fields[1]]
				rows = append(rows, gitRow{
					branchIdx: curBranch,
					kind:      gitKindMerge,
					label:     "merge " + fields[1] + " → " + branches[curBranch],
					mergeFrom: srcIdx,
				})
			}
		}
	}

	if len(rows) == 0 {
		return "", fmt.Errorf("empty gitGraph")
	}

	railW := len(branches)*3 + 2
	maxW := opts.MaxWidth
	boxW := min(maxW, max(railW+32, 44))
	canvas := NewCanvas(boxW, len(rows)+3)
	bs := RoundedBox(theme.Border)
	if opts.ASCII {
		bs = ASCIIBox(theme.Border)
	}
	canvas.DrawBoxWithTitle(0, 0, boxW, len(rows)+3, "Git Graph", bs, theme.Header)

	for ri, r := range rows {
		y := 2 + ri
		for bi := range branches {
			rx := 3 + bi*3
			col := theme.barColor(bi)
			if bi == r.branchIdx {
				canvas.Set(rx, y, gitCommitRune(r.kind, opts.ASCII), col)
			} else if ri > 0 {
				ch := '│'
				if opts.ASCII {
					ch = '|'
				}
				canvas.Set(rx, y, ch, theme.Muted)
			}
		}
		textX := 3 + len(branches)*3 + 1
		badge := fmt.Sprintf("[%s] %s", branches[r.branchIdx], r.label)
		canvas.WriteText(textX, y, TruncateWidth(badge, boxW-textX-2), theme.barColor(r.branchIdx), boxW-textX-2)
	}
	return canvas.Render(), nil
}

func gitCommitRune(kind string, ascii bool) rune {
	if ascii {
		return '*'
	}
	switch kind {
	case gitKindMerge:
		return '◆'
	case gitKindBr:
		return '╭'
	default:
		return '●'
	}
}

package mermaid

import (
	"fmt"
	"regexp"
	"strings"
)

type seqParticipant struct {
	id      string
	label   string
	isActor bool
}

type seqEventKind int

const (
	seqEventMessage seqEventKind = iota
	seqEventNote
	seqEventBlockStart
	seqEventBlockElse
	seqEventBlockEnd
	seqEventActivate
	seqEventDeactivate
)

type seqArrowStyle int

const (
	seqArrowSolid seqArrowStyle = iota
	seqArrowDashed
	seqArrowSolidOpen
	seqArrowDashedOpen
	seqArrowSolidCross
	seqArrowDashedCross
	seqArrowSolidAsync
	seqArrowDashedAsync
)

type seqEvent struct {
	kind seqEventKind

	// Message fields
	from       string
	to         string
	text       string
	arrow      seqArrowStyle
	activate   bool
	deactivate bool

	// Note fields
	notePos    string // "over", "left", "right"
	noteTarget []string

	// Block fields (alt/else/opt/loop/par/and/critical/option/break/rect)
	blockKind  string
	blockLabel string
	depth      int // 1-based nesting depth for block borders
}

type seqDiagram struct {
	title        string
	autonumber   bool
	participants []*seqParticipant
	partIndex    map[string]int
	events       []seqEvent
}

var (
	reSeqParticipant = regexp.MustCompile(`(?i)^(participant|actor)\s+([^\s]+)(?:\s+as\s+(.+))?$`)
	reSeqNote        = regexp.MustCompile(`(?i)^note\s+(left\s+of|right\s+of|over)\s+([^:]+):\s*(.*)$`)
	reSeqActivate    = regexp.MustCompile(`(?i)^(activate|deactivate)\s+(.+)$`)
	reSeqBlockStart  = regexp.MustCompile(`(?i)^(alt|opt|loop|par|critical|break|rect)\b(.*)$`)
	reSeqBlockElse   = regexp.MustCompile(`(?i)^(else|and|option)\b(.*)$`)
	// Arrow regex ordered longest-match-first so -->> matches before --> and --x matches without spaces!
	reSeqMessage = regexp.MustCompile(`^([^:\s<>-]+?)\s*(-->>|->>|-->|->|--x|-x|--\)|-\))\s*([+-])?\s*([^:\s<>-]+?)\s*:\s*(.*)$`)
)

func parseSequenceDiagram(src string) (*seqDiagram, error) {
	d := &seqDiagram{
		partIndex: make(map[string]int),
	}

	ensureParticipant := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		if _, ok := d.partIndex[id]; !ok {
			d.partIndex[id] = len(d.participants)
			d.participants = append(d.participants, &seqParticipant{
				id:    id,
				label: id,
			})
		}
	}

	depth := 0
	lines := strings.Split(src, "\n")
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "%%") {
			continue
		}
		lower := strings.ToLower(line)
		if strings.HasPrefix(lower, "sequencediagram") {
			continue
		}
		if strings.HasPrefix(lower, "autonumber") {
			d.autonumber = true
			continue
		}
		if strings.HasPrefix(lower, "title ") || strings.HasPrefix(lower, "title:") {
			d.title = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(line, "title"), ":"))
			continue
		}
		if strings.HasPrefix(lower, "box ") || strings.HasPrefix(lower, "create ") || strings.HasPrefix(lower, "destroy ") {
			continue
		}

		// Participant / actor declaration
		if m := reSeqParticipant.FindStringSubmatch(line); m != nil {
			isActor := strings.EqualFold(m[1], "actor")
			id := strings.TrimSpace(m[2])
			label := strings.TrimSpace(m[3])
			if label == "" {
				label = id
			}
			label = unquoteLabel(label)
			if idx, ok := d.partIndex[id]; ok {
				d.participants[idx].label = label
				d.participants[idx].isActor = isActor
			} else {
				d.partIndex[id] = len(d.participants)
				d.participants = append(d.participants, &seqParticipant{
					id:      id,
					label:   label,
					isActor: isActor,
				})
			}
			continue
		}

		// Block end
		if lower == "end" {
			if depth > 0 {
				d.events = append(d.events, seqEvent{
					kind:  seqEventBlockEnd,
					depth: depth,
				})
				depth--
			}
			continue
		}

		// Block start (alt/opt/loop/par/critical/break/rect)
		if m := reSeqBlockStart.FindStringSubmatch(line); m != nil {
			depth++
			d.events = append(d.events, seqEvent{
				kind:       seqEventBlockStart,
				blockKind:  strings.ToLower(m[1]),
				blockLabel: strings.TrimSpace(m[2]),
				depth:      depth,
			})
			continue
		}

		// Block else / and / option
		if m := reSeqBlockElse.FindStringSubmatch(line); m != nil {
			d.events = append(d.events, seqEvent{
				kind:       seqEventBlockElse,
				blockKind:  strings.ToLower(m[1]),
				blockLabel: strings.TrimSpace(m[2]),
				depth:      max(depth, 1),
			})
			continue
		}

		// Note
		if m := reSeqNote.FindStringSubmatch(line); m != nil {
			pos := strings.ToLower(strings.Join(strings.Fields(m[1]), " "))
			targets := strings.Split(m[2], ",")
			var cleanTargets []string
			for _, t := range targets {
				t = strings.TrimSpace(t)
				if t != "" {
					ensureParticipant(t)
					cleanTargets = append(cleanTargets, t)
				}
			}
			d.events = append(d.events, seqEvent{
				kind:       seqEventNote,
				notePos:    pos,
				noteTarget: cleanTargets,
				text:       unquoteLabel(strings.TrimSpace(m[3])),
				depth:      depth,
			})
			continue
		}

		// Activate / deactivate
		if m := reSeqActivate.FindStringSubmatch(line); m != nil {
			target := strings.TrimSpace(m[2])
			ensureParticipant(target)
			evKind := seqEventActivate
			if strings.EqualFold(m[1], "deactivate") {
				evKind = seqEventDeactivate
			}
			d.events = append(d.events, seqEvent{
				kind:  evKind,
				from:  target,
				depth: depth,
			})
			continue
		}

		// Message arrow
		if m := reSeqMessage.FindStringSubmatch(line); m != nil {
			from := strings.TrimSpace(m[1])
			arrowStr := m[2]
			mod := m[3]
			to := strings.TrimSpace(m[4])
			text := unquoteLabel(strings.TrimSpace(m[5]))

			ensureParticipant(from)
			ensureParticipant(to)

			var arrow seqArrowStyle
			switch arrowStr {
			case "->>":
				arrow = seqArrowSolid
			case "-->>":
				arrow = seqArrowDashed
			case "->":
				arrow = seqArrowSolidOpen
			case opArrowSolid:
				arrow = seqArrowDashedOpen
			case "-x":
				arrow = seqArrowSolidCross
			case opArrowCross:
				arrow = seqArrowDashedCross
			case "-)":
				arrow = seqArrowSolidAsync
			case "--)":
				arrow = seqArrowDashedAsync
			}

			d.events = append(d.events, seqEvent{
				kind:       seqEventMessage,
				from:       from,
				to:         to,
				text:       text,
				arrow:      arrow,
				activate:   mod == "+",
				deactivate: mod == "-",
				depth:      depth,
			})
			continue
		}
	}

	if len(d.participants) == 0 {
		return nil, fmt.Errorf("no participants found in sequence diagram")
	}
	return d, nil
}

func renderSequenceDiagram(src string, opts Options, theme Theme) (string, error) {
	d, err := parseSequenceDiagram(src)
	if err != nil {
		return "", err
	}

	n := len(d.participants)
	maxW := opts.MaxWidth

	// Compute max nesting depth of combined fragments
	maxDepth := 0
	for _, ev := range d.events {
		if ev.depth > maxDepth {
			maxDepth = ev.depth
		}
	}

	// Reserve outer margin for nested alt/else frames so frame vertical walls never collide with boxes/lifelines.
	frameStep := 2
	if maxW < 96 && maxDepth >= 2 {
		frameStep = 1
	}
	outerPad := maxDepth * frameStep
	if outerPad > 0 {
		outerPad++ // 1 col inner breathing room inside deepest frame
	}
	// Ensure we leave enough room for participants even with deep nesting
	for outerPad > 0 && maxW-2*outerPad < n*10 {
		if frameStep > 1 {
			frameStep = 1
			outerPad = maxDepth*frameStep + 1
		} else {
			outerPad = max(0, (maxW-n*10)/2)
			break
		}
	}

	availInner := maxW - 2*outerPad
	if availInner < n*8 {
		availInner = n * 8
		outerPad = max(0, (maxW-availInner)/2)
	}

	// Compute participant box widths & center X positions
	gap := 2
	if availInner/n < 14 {
		gap = 1
	}
	boxW := (availInner - gap*(n-1)) / n
	if boxW > 26 {
		boxW = 26
	}
	if boxW < 7 {
		boxW = 7
	}

	// Cap box width to longest participant label if diagram is small and sparse
	longestLabel := 0
	for _, p := range d.participants {
		if lw := StringWidth(p.label); lw > longestLabel {
			longestLabel = lw
		}
	}
	// Only shrink if there are few participants and no wide messages/notes
	if n <= 3 && longestLabel+4 < boxW && maxW > 80 {
		// Still keep comfortable spacing for message labels
		if boxW > 24 {
			boxW = 24
		}
	}

	totalInner := n*boxW + (n-1)*gap
	totalW := min(maxW, totalInner+2*outerPad)
	// Center participant grid inside totalW
	startX := (totalW - totalInner) / 2
	if startX < outerPad {
		startX = outerPad
	}

	partX := make([]int, n)      // box left X
	partCenter := make([]int, n) // lifeline center X
	partLines := make([][]string, n)
	headerInnerH := 1

	boxInnerPad := 1
	if boxW <= 11 {
		boxInnerPad = 0
	}
	textW := max(4, boxW-2-2*boxInnerPad)

	for i, p := range d.participants {
		partX[i] = startX + i*(boxW+gap)
		partCenter[i] = partX[i] + boxW/2
		display := p.label
		if p.isActor {
			display = "◉ " + display
		}
		wrapped := WrapText(display, textW)
		partLines[i] = wrapped
		if len(wrapped) > headerInnerH {
			headerInnerH = len(wrapped)
		}
	}
	headerH := headerInnerH + 2

	// Helper for frame bounds at nesting depth d (1 = outermost, maxDepth = innermost)
	frameBounds := func(depth int) (int, int) {
		if depth <= 0 {
			return 0, totalW - 1
		}
		left := (depth - 1) * frameStep
		right := totalW - 1 - left
		if right-left < 10 {
			left = 0
			right = totalW - 1
		}
		return left, right
	}

	// First pass: render onto a dynamically growing canvas
	canvas := NewCanvas(totalW, headerH+40)
	curY := 0

	// Optional title bar
	if d.title != "" {
		canvas.WriteTextCentered(0, curY, totalW, d.title, theme.Header)
		curY += 2
	}

	// Draw top participant headers
	drawParticipantBoxes := func(y int, isTop bool) {
		canvas.EnsureSize(totalW, y+headerH+1)
		for i := range d.participants {
			bs := RoundedBox(theme.Border)
			if opts.ASCII {
				bs = ASCIIBox(theme.Border)
			}
			canvas.DrawBox(partX[i], y, boxW, headerH, bs)
			lines := partLines[i]
			vOff := (headerInnerH - len(lines)) / 2
			for li, ln := range lines {
				canvas.WriteTextCentered(partX[i]+1+boxInnerPad, y+1+vOff+li, textW, ln, theme.NodeText)
			}
			// Lifeline connector notch on bottom of top box / top of bottom box
			if !opts.ASCII {
				if isTop {
					canvas.Set(partCenter[i], y+headerH-1, '┬', theme.Border)
				} else {
					canvas.Set(partCenter[i], y, '┴', theme.Border)
				}
			}
		}
	}

	drawParticipantBoxes(curY, true)
	curY += headerH

	// Track active blocks and participant activation counts
	activeDepths := []int{}
	activeCount := make([]int, n)

	lifelineChar := '│'
	actChar := '┃'
	if opts.ASCII {
		lifelineChar = '|'
		actChar = '#'
	}

	// drawLifelinesRow paints lifelines + open frame vertical walls on rows [y1, y2]
	drawRowScaffolding := func(y1, y2 int) {
		canvas.EnsureSize(totalW, y2+1)
		for y := y1; y <= y2; y++ {
			for i := 0; i < n; i++ {
				if activeCount[i] > 0 {
					canvas.Set(partCenter[i], y, actChar, theme.Activation)
				} else {
					canvas.Set(partCenter[i], y, lifelineChar, theme.Lifeline)
				}
			}
			for _, dep := range activeDepths {
				fl, fr := frameBounds(dep)
				fStyle := theme.subgraphBorder(dep - 1)
				vCh := '│'
				if opts.ASCII {
					vCh = '|'
				}
				canvas.Set(fl, y, vCh, fStyle)
				canvas.Set(fr, y, vCh, fStyle)
			}
		}
	}

	// Add 1 spacer row after headers
	drawRowScaffolding(curY, curY)
	curY++

	msgNum := 0

	for _, ev := range d.events {
		switch ev.kind {
		case seqEventActivate:
			if idx, ok := d.partIndex[ev.from]; ok {
				activeCount[idx]++
			}

		case seqEventDeactivate:
			if idx, ok := d.partIndex[ev.from]; ok && activeCount[idx] > 0 {
				activeCount[idx]--
			}

		case seqEventBlockStart:
			fl, fr := frameBounds(ev.depth)
			fBorder := theme.subgraphBorder(ev.depth - 1)
			fTitle := theme.subgraphTitle(ev.depth - 1)
			frameW := fr - fl + 1

			tag := fmt.Sprintf("[%s]", ev.blockKind)
			headerText := tag
			if ev.blockLabel != "" {
				headerText = tag + " " + ev.blockLabel
			}
			wrapped := WrapText(headerText, max(8, frameW-6))

			// Draw scaffolding for top border + any wrapped continuation lines
			rowsNeeded := len(wrapped)
			drawRowScaffolding(curY, curY+rowsNeeded)

			// Draw frame top bar
			tl, tr, hCh, vCh := '┌', '┐', '─', '│'
			if opts.ASCII {
				tl, tr, hCh, vCh = '+', '+', '-', '|'
			}
			canvas.Set(fl, curY, tl, fBorder)
			canvas.Set(fr, curY, tr, fBorder)
			for x := fl + 1; x < fr; x++ {
				canvas.Set(x, curY, hCh, fBorder)
			}
			// Write first line of tag + label right into the top bar
			firstLine := " " + wrapped[0] + " "
			canvas.WriteText(fl+2, curY, firstLine, fTitle, frameW-4)

			// Record active depth now so subsequent rows draw this frame's walls
			activeDepths = append(activeDepths, ev.depth)

			// If condition wrapped onto extra lines, draw them cleanly below the top bar
			for li := 1; li < len(wrapped); li++ {
				y := curY + li
				drawRowScaffolding(y, y)
				// Clear behind continuation label for clean readability
				label := wrapped[li]
				lw := StringWidth(label)
				for rx := fl + 2; rx < min(fr, fl+4+lw); rx++ {
					canvas.Set(rx, y, ' ', "")
				}
				canvas.WriteText(fl+3, y, label, fTitle, frameW-6)
				canvas.Set(fl, y, vCh, fBorder)
				canvas.Set(fr, y, vCh, fBorder)
			}

			curY += rowsNeeded
			// Blank breathing row inside block
			drawRowScaffolding(curY, curY)
			curY++

		case seqEventBlockElse:
			fl, fr := frameBounds(ev.depth)
			fBorder := theme.subgraphBorder(ev.depth - 1)
			fTitle := theme.subgraphTitle(ev.depth - 1)
			frameW := fr - fl + 1

			tag := fmt.Sprintf("[%s]", ev.blockKind)
			headerText := tag
			if ev.blockLabel != "" {
				headerText = tag + " " + ev.blockLabel
			}
			wrapped := WrapText(headerText, max(8, frameW-6))

			drawRowScaffolding(curY, curY+len(wrapped))
			ml, mr, hCh := '├', '┤', '┄'
			if opts.ASCII {
				ml, mr, hCh = '+', '+', '-'
			}
			canvas.Set(fl, curY, ml, fBorder)
			canvas.Set(fr, curY, mr, fBorder)
			for x := fl + 1; x < fr; x++ {
				canvas.Set(x, curY, hCh, fBorder)
			}
			firstLine := " " + wrapped[0] + " "
			canvas.WriteText(fl+2, curY, firstLine, fTitle, frameW-4)

			for li := 1; li < len(wrapped); li++ {
				y := curY + li
				drawRowScaffolding(y, y)
				label := wrapped[li]
				lw := StringWidth(label)
				for rx := fl + 2; rx < min(fr, fl+4+lw); rx++ {
					canvas.Set(rx, y, ' ', "")
				}
				canvas.WriteText(fl+3, y, label, fTitle, frameW-6)
			}

			curY += len(wrapped)
			drawRowScaffolding(curY, curY)
			curY++

		case seqEventBlockEnd:
			fl, fr := frameBounds(ev.depth)
			fBorder := theme.subgraphBorder(ev.depth - 1)

			// Pop depth from activeDepths
			for i := len(activeDepths) - 1; i >= 0; i-- {
				if activeDepths[i] == ev.depth {
					activeDepths = append(activeDepths[:i], activeDepths[i+1:]...)
					break
				}
			}

			drawRowScaffolding(curY, curY)
			bl, br, hCh := '└', '┘', '─'
			if opts.ASCII {
				bl, br, hCh = '+', '+', '-'
			}
			canvas.Set(fl, curY, bl, fBorder)
			canvas.Set(fr, curY, br, fBorder)
			for x := fl + 1; x < fr; x++ {
				canvas.Set(x, curY, hCh, fBorder)
			}
			curY++
			drawRowScaffolding(curY, curY)
			curY++

		case seqEventNote:
			innerLeft, innerRight := 1, totalW-2
			if len(activeDepths) > 0 {
				fl, fr := frameBounds(activeDepths[len(activeDepths)-1])
				innerLeft = fl + 2
				innerRight = fr - 2
			}
			availNoteW := innerRight - innerLeft + 1
			if availNoteW < 12 {
				availNoteW = 12
			}

			// Compute anchor X for the note
			anchorCenter := (innerLeft + innerRight) / 2
			if len(ev.noteTarget) == 1 {
				if idx, ok := d.partIndex[ev.noteTarget[0]]; ok {
					switch ev.notePos {
					case "left of":
						anchorCenter = partCenter[idx] - availNoteW/4
					case "right of":
						anchorCenter = partCenter[idx] + availNoteW/4
					default:
						anchorCenter = partCenter[idx]
					}
				}
			} else if len(ev.noteTarget) >= 2 {
				i1, ok1 := d.partIndex[ev.noteTarget[0]]
				i2, ok2 := d.partIndex[ev.noteTarget[len(ev.noteTarget)-1]]
				if ok1 && ok2 {
					anchorCenter = (partCenter[i1] + partCenter[i2]) / 2
				}
			}

			maxNoteTextW := min(52, availNoteW-4)
			if maxNoteTextW < 8 {
				maxNoteTextW = 8
			}
			wrapped := WrapText(ev.text, maxNoteTextW)
			noteBoxW := min(availNoteW, max(maxLineWidth(wrapped)+4, 12))
			noteBoxH := len(wrapped) + 2

			noteX := anchorCenter - noteBoxW/2
			if noteX < innerLeft {
				noteX = innerLeft
			}
			if noteX+noteBoxW-1 > innerRight {
				noteX = innerRight - noteBoxW + 1
			}
			if noteX < innerLeft {
				noteX = innerLeft
			}

			drawRowScaffolding(curY, curY+noteBoxH)
			bs := RoundedBox(theme.NoteBorder)
			if opts.ASCII {
				bs = ASCIIBox(theme.NoteBorder)
			}
			canvas.DrawBoxWithTitle(noteX, curY, noteBoxW, noteBoxH, "Note", bs, theme.NoteBorder)
			for li, ln := range wrapped {
				canvas.WriteText(noteX+2, curY+1+li, ln, theme.NoteText, noteBoxW-4)
			}
			curY += noteBoxH
			drawRowScaffolding(curY, curY)
			curY++

		case seqEventMessage:
			fromIdx := d.partIndex[ev.from]
			toIdx := d.partIndex[ev.to]
			x1 := partCenter[fromIdx]
			x2 := partCenter[toIdx]

			label := ev.text
			if d.autonumber {
				msgNum++
				label = fmt.Sprintf("%d. %s", msgNum, label)
			}

			// Determine enclosing frame interior bounds
			innerLeft, innerRight := 1, totalW-2
			if len(activeDepths) > 0 {
				fl, fr := frameBounds(activeDepths[len(activeDepths)-1])
				innerLeft = fl + 2
				innerRight = fr - 2
			}
			frameInnerW := max(10, innerRight-innerLeft+1)

			isDashed := ev.arrow == seqArrowDashed || ev.arrow == seqArrowDashedOpen ||
				ev.arrow == seqArrowDashedCross || ev.arrow == seqArrowDashedAsync
			isCross := ev.arrow == seqArrowSolidCross || ev.arrow == seqArrowDashedCross
			isOpen := ev.arrow == seqArrowSolidOpen || ev.arrow == seqArrowDashedOpen
			isAsync := ev.arrow == seqArrowSolidAsync || ev.arrow == seqArrowDashedAsync

			arrowStyle := theme.Edge
			labelStyle := theme.EdgeLabel
			if isCross {
				arrowStyle = theme.Danger
				labelStyle = theme.Danger
			}

			lineCh := '─'
			if isDashed {
				lineCh = '┄'
			}
			if opts.ASCII {
				lineCh = '-'
				if isDashed {
					lineCh = '.'
				}
			}

			if fromIdx == toIdx {
				// Self-message loop
				loopW := 4
				if x1+loopW > innerRight {
					loopW = max(2, innerRight-x1)
				}
				labelMaxW := max(8, innerRight-(x1+loopW+2))
				wrapped := WrapText(label, labelMaxW)
				rows := max(2, len(wrapped))
				drawRowScaffolding(curY, curY+rows)
				// Top horizontal segment
				for rx := x1 + 1; rx < x1+loopW; rx++ {
					canvas.Set(rx, curY, lineCh, arrowStyle)
				}
				tr, br, vCh, headL := '┐', '┘', '│', '◀'
				if opts.ASCII {
					tr, br, vCh, headL = '+', '+', '|', '<'
				}
				canvas.Set(x1+loopW, curY, tr, arrowStyle)
				for ry := curY + 1; ry < curY+rows-1; ry++ {
					canvas.Set(x1+loopW, ry, vCh, arrowStyle)
				}
				canvas.Set(x1+loopW, curY+rows-1, br, arrowStyle)
				for rx := x1 + 2; rx < x1+loopW; rx++ {
					canvas.Set(rx, curY+rows-1, lineCh, arrowStyle)
				}
				canvas.Set(x1+1, curY+rows-1, headL, arrowStyle)

				for li, ln := range wrapped {
					canvas.WriteText(x1+loopW+2, curY+li, ln, labelStyle, labelMaxW)
				}
				curY += rows
				drawRowScaffolding(curY, curY)
				curY++
				continue
			}

			leftX, rightX := x1, x2
			if leftX > rightX {
				leftX, rightX = rightX, leftX
			}
			span := rightX - leftX

			// Allow message label to breathe cleanly inside the enclosing frame even if
			// participants are adjacent (span ~14-21 cols), preventing awkward tall slivers!
			maxLabelW := max(span-2, min(frameInnerW-2, 54))
			if maxLabelW > frameInnerW {
				maxLabelW = frameInnerW
			}
			wrapped := WrapText(label, maxLabelW)
			actualLabelW := maxLineWidth(wrapped)

			// Position label centered on arrow midpoint, clamped cleanly within enclosing frame
			midX := (leftX + rightX) / 2
			labelX := midX - actualLabelW/2
			if labelX < innerLeft {
				labelX = innerLeft
			}
			if labelX+actualLabelW-1 > innerRight {
				labelX = innerRight - actualLabelW + 1
			}
			if labelX < innerLeft {
				labelX = innerLeft
			}

			// Draw scaffolding for label lines + arrow line + spacer
			drawRowScaffolding(curY, curY+len(wrapped)+1)

			// Write label lines cleanly (clearing lifelines directly behind characters so text is crisp)
			for li, ln := range wrapped {
				lw := StringWidth(ln)
				lx := labelX + (actualLabelW-lw)/2
				if lx < innerLeft {
					lx = innerLeft
				}
				// Clear 1 padding space around text so lifelines don't jam against glyphs
				clearStart := max(innerLeft, lx-1)
				clearEnd := min(innerRight, lx+lw)
				for cx := clearStart; cx <= clearEnd; cx++ {
					canvas.Set(cx, curY+li, ' ', "")
				}
				canvas.WriteText(lx, curY+li, ln, labelStyle, innerRight-lx+1)
			}

			arrowY := curY + len(wrapped)
			// Draw horizontal arrow shaft between leftX and rightX
			for rx := leftX + 1; rx < rightX; rx++ {
				canvas.Set(rx, arrowY, lineCh, arrowStyle)
			}

			// Source lifeline junction & arrowhead.
			drawSeqArrowEndpoints(canvas, x1, x2, leftX, rightX, arrowY, lineCh, arrowStyle, isCross, isAsync, isOpen, opts.ASCII)

			if ev.activate {
				activeCount[toIdx]++
			}
			if ev.deactivate && activeCount[fromIdx] > 0 {
				activeCount[fromIdx]--
			}

			curY = arrowY + 1
			// Spacer row between messages
			drawRowScaffolding(curY, curY)
			curY++
		}
	}

	// Close any unclosed frames defensively
	for len(activeDepths) > 0 {
		dep := activeDepths[len(activeDepths)-1]
		activeDepths = activeDepths[:len(activeDepths)-1]
		fl, fr := frameBounds(dep)
		fBorder := theme.subgraphBorder(dep - 1)
		drawRowScaffolding(curY, curY)
		canvas.Set(fl, curY, '└', fBorder)
		canvas.Set(fr, curY, '┘', fBorder)
		for x := fl + 1; x < fr; x++ {
			canvas.Set(x, curY, '─', fBorder)
		}
		curY++
	}

	// Draw bottom participant footer boxes.
	drawParticipantBoxes(curY, false)
	return canvas.Render(), nil
}

func drawSeqArrowEndpoints(canvas *Canvas, x1, x2, leftX, rightX, arrowY int, lineCh rune, arrowStyle string, isCross, isAsync, isOpen, ascii bool) {
	ltr := x1 < x2
	if !ascii {
		if ltr {
			canvas.Set(x1, arrowY, '├', arrowStyle)
		} else {
			canvas.Set(x1, arrowY, '┤', arrowStyle)
		}
	}
	head := seqArrowHeadRune(ltr, lineCh, isCross, isAsync, isOpen, ascii)
	if ltr && rightX-1 > leftX {
		canvas.Set(rightX-1, arrowY, head, arrowStyle)
	} else if !ltr && leftX+1 < rightX {
		canvas.Set(leftX+1, arrowY, head, arrowStyle)
	}
}

func seqArrowHeadRune(ltr bool, lineCh rune, isCross, isAsync, isOpen, ascii bool) rune {
	if ascii {
		switch {
		case isCross:
			return 'X'
		case isOpen:
			return '-'
		case ltr:
			return '>'
		default:
			return '<'
		}
	}
	switch {
	case isCross:
		return '✕'
	case isOpen:
		return lineCh
	case isAsync && ltr:
		return '›'
	case isAsync:
		return '‹'
	case ltr:
		return '▶'
	default:
		return '◀'
	}
}

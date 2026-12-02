// Package mermaid renders Mermaid diagrams into CJK-aware, ANSI-styled
// Unicode terminal graphics with zero external dependencies.
package mermaid

import (
	"strings"
)

const (
	opArrowSolid = "-->"
	opLineSolid  = "---"
	opLineThick  = "==="
	opArrowCross = "--x"
	gitKindBr    = "branch"
	gitKindMerge = "merge"
)

// Theme defines ANSI color escape sequences for diagram elements.
// All fields are empty in PlainTheme (for notty / monochrome output).
type Theme struct {
	Plain bool

	Header       string   // Diagram type badge / title
	Border       string   // Default node box border
	NodeText     string   // Node label text
	NodeAccent   string   // Decision / special node border
	Subgraph     []string // Rotating subgraph / nested frame border colors
	SubgraphText []string // Rotating subgraph / frame title colors
	Edge         string   // Connector lines and arrows
	EdgeLabel    string   // Edge / message label text
	Danger       string   // Cross/error arrows (--x, -x)
	Lifeline     string   // Sequence diagram vertical lifelines
	Activation   string   // Sequence diagram activation bar
	NoteBorder   string   // Note box border
	NoteText     string   // Note text
	Muted        string   // Secondary metadata / axis / ticks
	BarColors    []string // Palette for pie / gantt / git branches
}

// Options configures Mermaid diagram rendering.
type Options struct {
	MaxWidth int
	Style    string // Glow/Glamour style name (e.g. "tokyo-night", "dark", "light", "notty")
	ASCII    bool   // Use pure ASCII box-drawing characters instead of Unicode
}

// ThemeForStyle returns an ANSI Theme tailored to the given Glow/Glamour style name.
func ThemeForStyle(style string) Theme {
	switch strings.ToLower(strings.TrimSpace(style)) {
	case "notty", "ascii", "plain":
		return Theme{Plain: true}
	case "light":
		return Theme{
			Header:     fg24Bold(30, 64, 175),
			Border:     fg24(37, 99, 235),
			NodeText:   fg24(15, 23, 42),
			NodeAccent: fg24(180, 83, 9),
			Subgraph: []string{
				fg24(14, 116, 144),
				fg24(109, 40, 217),
				fg24(4, 120, 87),
				fg24(180, 83, 9),
			},
			SubgraphText: []string{
				fg24Bold(14, 116, 144),
				fg24Bold(109, 40, 217),
				fg24Bold(4, 120, 87),
				fg24Bold(180, 83, 9),
			},
			Edge:       fg24(71, 85, 105),
			EdgeLabel:  fg24Italic(124, 58, 237),
			Danger:     fg24Bold(220, 38, 38),
			Lifeline:   fg24(148, 163, 184),
			Activation: fg24(37, 99, 235),
			NoteBorder: fg24(202, 138, 4),
			NoteText:   fg24(113, 63, 18),
			Muted:      fg24(100, 116, 139),
			BarColors: []string{
				fg24(37, 99, 235),
				fg24(16, 185, 129),
				fg24(217, 119, 6),
				fg24(147, 51, 234),
				fg24(225, 29, 72),
				fg24(8, 145, 178),
			},
		}
	case "dracula", "pink":
		return Theme{
			Header:     fg24Bold(255, 121, 198),
			Border:     fg24(139, 233, 253),
			NodeText:   fg24(248, 248, 242),
			NodeAccent: fg24(255, 184, 108),
			Subgraph: []string{
				fg24(189, 147, 249),
				fg24(139, 233, 253),
				fg24(80, 250, 123),
				fg24(255, 184, 108),
			},
			SubgraphText: []string{
				fg24Bold(189, 147, 249),
				fg24Bold(139, 233, 253),
				fg24Bold(80, 250, 123),
				fg24Bold(255, 184, 108),
			},
			Edge:       fg24(98, 114, 164),
			EdgeLabel:  fg24Italic(241, 250, 140),
			Danger:     fg24Bold(255, 85, 85),
			Lifeline:   fg24(98, 114, 164),
			Activation: fg24(189, 147, 249),
			NoteBorder: fg24(241, 250, 140),
			NoteText:   fg24(241, 250, 140),
			Muted:      fg24(98, 114, 164),
			BarColors: []string{
				fg24(189, 147, 249),
				fg24(80, 250, 123),
				fg24(139, 233, 253),
				fg24(255, 121, 198),
				fg24(255, 184, 108),
				fg24(241, 250, 140),
			},
		}
	default:
		// Tokyo Night / Dark palette (high contrast, gorgeous on dark terminals)
		return Theme{
			Header:     fg24Bold(122, 162, 247),
			Border:     fg24(122, 162, 247),
			NodeText:   fg24(192, 202, 245),
			NodeAccent: fg24(224, 175, 104),
			Subgraph: []string{
				fg24(125, 207, 255), // cyan
				fg24(187, 154, 247), // purple
				fg24(158, 206, 106), // green
				fg24(255, 158, 100), // orange
			},
			SubgraphText: []string{
				fg24Bold(125, 207, 255),
				fg24Bold(187, 154, 247),
				fg24Bold(158, 206, 106),
				fg24Bold(255, 158, 100),
			},
			Edge:       fg24(115, 218, 202), // teal
			EdgeLabel:  fg24Italic(224, 175, 104),
			Danger:     fg24Bold(247, 118, 142), // coral red
			Lifeline:   fg24(86, 95, 137),
			Activation: fg24(122, 162, 247),
			NoteBorder: fg24(224, 175, 104),
			NoteText:   fg24(224, 175, 104),
			Muted:      fg24(86, 95, 137),
			BarColors: []string{
				fg24(122, 162, 247),
				fg24(158, 206, 106),
				fg24(187, 154, 247),
				fg24(255, 158, 100),
				fg24(125, 207, 255),
				fg24(247, 118, 142),
				fg24(224, 175, 104),
			},
		}
	}
}

func (t Theme) subgraphBorder(idx int) string {
	if t.Plain || len(t.Subgraph) == 0 {
		return ""
	}
	return t.Subgraph[idx%len(t.Subgraph)]
}

func (t Theme) subgraphTitle(idx int) string {
	if t.Plain || len(t.SubgraphText) == 0 {
		return ""
	}
	return t.SubgraphText[idx%len(t.SubgraphText)]
}

func (t Theme) barColor(idx int) string {
	if t.Plain || len(t.BarColors) == 0 {
		return ""
	}
	return t.BarColors[idx%len(t.BarColors)]
}

// Render parses a Mermaid diagram source and renders it into a styled Unicode
// diagram guaranteed to fit within opts.MaxWidth display columns.
func Render(source string, opts Options) string {
	if opts.MaxWidth <= 0 {
		opts.MaxWidth = 80
	}
	if opts.MaxWidth < 36 {
		opts.MaxWidth = 36
	}
	theme := ThemeForStyle(opts.Style)
	cleaned := preprocessSource(source)
	headerLine := firstMeaningfulLine(cleaned)
	lower := strings.ToLower(headerLine)

	var out string
	var err error

	switch {
	case strings.HasPrefix(lower, "flowchart"), strings.HasPrefix(lower, "graph"):
		out, err = renderFlowchart(cleaned, opts, theme)
	case strings.HasPrefix(lower, "sequencediagram"):
		out, err = renderSequenceDiagram(cleaned, opts, theme)
	case strings.HasPrefix(lower, "statediagram"):
		out, err = renderStateDiagram(cleaned, opts, theme)
	case strings.HasPrefix(lower, "classdiagram"):
		out, err = renderClassDiagram(cleaned, opts, theme)
	case strings.HasPrefix(lower, "erdiagram"):
		out, err = renderERDiagram(cleaned, opts, theme)
	case strings.HasPrefix(lower, "pie"):
		out, err = renderPieChart(cleaned, opts, theme)
	case strings.HasPrefix(lower, "gantt"):
		out, err = renderGanttChart(cleaned, opts, theme)
	case strings.HasPrefix(lower, "mindmap"):
		out, err = renderMindmap(cleaned, opts, theme)
	case strings.HasPrefix(lower, "gitgraph"):
		out, err = renderGitGraph(cleaned, opts, theme)
	default:
		out = renderFallbackDiagram(source, headerLine, opts, theme)
	}

	if err != nil || strings.TrimSpace(out) == "" {
		return renderFallbackDiagram(source, headerLine, opts, theme)
	}
	return out
}

// preprocessSource normalizes line endings and strips Mermaid init directives and comments.
func preprocessSource(src string) string {
	src = strings.ReplaceAll(src, "\r\n", "\n")
	src = strings.ReplaceAll(src, "\r", "\n")

	lines := strings.Split(src, "\n")
	var out []string
	inDirective := false
	for _, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if inDirective {
			if strings.Contains(trimmed, "}%%") {
				inDirective = false
			}
			continue
		}
		if strings.HasPrefix(trimmed, "%%{") {
			if !strings.Contains(trimmed, "}%%") {
				inDirective = true
			}
			continue
		}
		if strings.HasPrefix(trimmed, "%%") {
			continue
		}
		out = append(out, raw)
	}
	return strings.Join(out, "\n")
}

func firstMeaningfulLine(src string) string {
	for _, line := range strings.Split(src, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "%%") {
			continue
		}
		// Skip YAML frontmatter inside mermaid block if present
		if t == opLineSolid {
			continue
		}
		if strings.HasPrefix(strings.ToLower(t), "title:") {
			continue
		}
		return t
	}
	return ""
}

func renderFallbackDiagram(source, header string, opts Options, theme Theme) string {
	title := "mermaid"
	if header != "" {
		fields := strings.Fields(header)
		if len(fields) > 0 {
			title = "mermaid: " + fields[0]
		}
	}
	maxW := opts.MaxWidth
	innerW := maxW - 4
	if innerW < 20 {
		innerW = 20
	}
	var lines []string
	for _, raw := range strings.Split(strings.TrimSpace(source), "\n") {
		wrapped := WrapText(raw, innerW)
		lines = append(lines, wrapped...)
	}
	boxW := min(maxW, maxLineWidth(lines)+4)
	if boxW < StringWidth(title)+6 {
		boxW = min(maxW, StringWidth(title)+6)
	}
	c := NewCanvas(boxW, len(lines)+2)
	bs := RoundedBox(theme.Border)
	if opts.ASCII {
		bs = ASCIIBox(theme.Border)
	}
	c.DrawBoxWithTitle(0, 0, boxW, len(lines)+2, title, bs, theme.Header)
	for i, ln := range lines {
		c.WriteText(2, 1+i, ln, theme.NodeText, boxW-4)
	}
	return c.Render()
}

func maxLineWidth(lines []string) int {
	m := 0
	for _, ln := range lines {
		if w := StringWidth(ln); w > m {
			m = w
		}
	}
	return m
}

func unquoteLabel(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			s = s[1 : len(s)-1]
		}
	}
	// Basic HTML entity unescaping used in Mermaid labels
	replacer := strings.NewReplacer(
		"&quot;", `"`,
		"&lt;", "<",
		"&gt;", ">",
		"&amp;", "&",
		"#quot;", `"`,
	)
	return replacer.Replace(s)
}

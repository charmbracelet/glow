package ui

// Numbered code blocks: each fenced block is shown in a quote with its number,
// and can be copied from the markdown source by that number.

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"charm.land/glow/v3/utils"
	"github.com/atotto/clipboard"
	"github.com/muesli/termenv"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
)

const promptCopy = 'y'

// blockLabel matches a rendered label line, behind the quote bar.
var blockLabel = regexp.MustCompile(`^[\s\d]*(?:[│|] *)+\[\d+\]`)

type codeBlock struct {
	lang        string
	lines       []string // source lines, without container indentation
	first, last int      // source line range of the content
}

// findCodeBlocks returns the non-empty fenced code blocks in document order.
func findCodeBlocks(source []byte) []codeBlock {
	doc := goldmark.New(goldmark.WithExtensions(extension.GFM)).Parser().Parse(text.NewReader(source))
	var blocks []codeBlock
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		c, ok := n.(*ast.FencedCodeBlock)
		if !ok || !entering || c.Lines().Len() == 0 {
			return ast.WalkContinue, nil
		}
		block := codeBlock{lang: string(c.Language(source))}
		for i := range c.Lines().Len() {
			segment := c.Lines().At(i)
			block.lines = append(block.lines, string(segment.Value(source)))
		}
		block.first = bytes.Count(source[:c.Lines().At(0).Start], []byte("\n"))
		block.last = block.first + len(block.lines) - 1
		blocks = append(blocks, block)
		return ast.WalkContinue, nil
	})
	return blocks
}

// numberCodeBlocks rewrites the markdown so that every code block is quoted
// under its number.
func numberCodeBlocks(markdown string) string {
	blocks := findCodeBlocks([]byte(markdown))
	if len(blocks) == 0 {
		return markdown
	}
	source := strings.Split(markdown, "\n")
	var out []string
	next := 0 // first source line not yet copied
	for i, b := range blocks {
		if b.first == 0 {
			continue
		}
		opening := source[b.first-1]
		at := strings.IndexAny(opening, "`~")
		if at < 0 {
			continue
		}
		fence := opening[at : at+len(opening[at:])-len(strings.TrimLeft(opening[at:], opening[at:at+1]))]
		// The opening line may carry a list marker; later lines indent instead.
		prefix := opening[:at]
		indent := strings.Map(func(r rune) rune {
			if r == '>' || r == '\t' {
				return r
			}
			return ' '
		}, prefix)

		label := fmt.Sprintf(`**\[%d\]**`, i+1)
		if lang := strings.ReplaceAll(b.lang, "`", ""); lang != "" {
			label += " `" + lang + "`"
		}
		out = append(out, source[next:b.first-1]...)
		out = append(out, prefix+"> "+label, indent+">", indent+"> "+opening[at:])
		for _, line := range b.lines {
			out = append(out, indent+"> "+strings.TrimRight(line, "\r\n"))
		}
		out = append(out, indent+"> "+fence, indent)

		next = b.last + 1
		if next < len(source) && strings.HasPrefix(strings.TrimLeft(source[next], "> \t"), fence) {
			next++
		}
	}
	return strings.Join(append(out, source[min(next, len(source)):]...), "\n")
}

// copyCodeBlock puts block n (counted from 1) on the clipboard.
func (m *pagerModel) copyCodeBlock(input string) pagerStatusMessage {
	var blocks []codeBlock
	if utils.IsMarkdownFile(m.currentDocument.Note) {
		blocks = findCodeBlocks(utils.RemoveFrontmatter([]byte(m.currentDocument.Body)))
	}
	n, err := strconv.Atoi(strings.TrimSpace(input))
	if err != nil || n < 1 || n > len(blocks) {
		return pagerStatusMessage{fmt.Sprintf("No code block %q (there are %d)", input, len(blocks)), true}
	}
	// Without the final newline, pasting into a shell doesn't run the command.
	code := strings.TrimRight(strings.Join(blocks[n-1].lines, ""), "\r\n")
	// OSC 52 and the native clipboard, as for copying the whole document.
	termenv.Copy(code)
	_ = clipboard.WriteAll(code)
	return pagerStatusMessage{fmt.Sprintf("Copied block %d (%d lines)", n, len(blocks[n-1].lines)), false}
}

// labelLines returns the rendered lines that hold a code block label.
func labelLines(rendered []string) []int {
	var found []int
	for i, line := range rendered {
		if blockLabel.MatchString(line) {
			found = append(found, i)
		}
	}
	return found
}

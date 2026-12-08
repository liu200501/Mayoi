package main

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

// aiMarkdownSpans turns an answer's Markdown into the spans a span paints:
// the code blocks, the headings and the lists as paragraphs, and the
// emphasis within them as spans of their own. It is deliberate about what
// it does not do: tables, links and images stay as they read, which an
// answer rarely needs and a sidebar has no room for.
func aiMarkdownSpans(text string, p *palette, mono string, base float32) []ui.Span {
	var spans []ui.Span
	inCode := false
	var code []string
	flushCode := func() {
		if len(code) == 0 {
			return
		}
		body := strings.Join(code, "\n")
		code = code[:0]
		spans = append(spans, ui.Span{Text: body, Font: mono, Size: base - 0.5, Color: p.text, Background: p.text.Alpha(0.06), Radius: 4})
		spans = append(spans, ui.Span{Text: "\n"})
	}
	for _, line := range strings.Split(text, "\n") {
		if fence := strings.HasPrefix(strings.TrimSpace(line), "```"); fence {
			if inCode {
				flushCode()
				inCode = false
			} else {
				inCode = true
			}
			continue
		}
		if inCode {
			code = append(code, line)
			continue
		}
		// A heading keeps its text, at the size of its level.
		if h, ok := headingOf(line); ok {
			spans = append(spans, ui.Span{Text: h.text + "\n", Size: base + h.grow, Weight: 650, Color: p.text})
			continue
		}
		// A bullet of a list keeps the bullet, at the indent of its nest.
		if b, ok := bulletOf(line); ok {
			spans = append(spans, ui.Span{Text: strings.Repeat("  ", b.depth) + b.mark + " "})
			spans = append(spans, aiInlineSpans(b.text, p, mono, base)...)
			spans = append(spans, ui.Span{Text: "\n"})
			continue
		}
		spans = append(spans, aiInlineSpans(line, p, mono, base)...)
		spans = append(spans, ui.Span{Text: "\n"})
	}
	flushCode()
	return spans
}

// aiHeading is a heading of a Markdown line: its text, and how much bigger
// its level is.
type aiHeading struct {
	text string
	grow float32
}

// headingOf tells whether a line is a heading, "#" first and "######" last.
func headingOf(line string) (aiHeading, bool) {
	level := 0
	for level < len(line) && line[level] == '#' {
		level++
	}
	if level == 0 || level > 6 || level >= len(line) || line[level] != ' ' {
		return aiHeading{}, false
	}
	grow := float32(4) - float32(level-1)*0.7
	if grow < 0.5 {
		grow = 0.5
	}
	return aiHeading{text: strings.TrimSpace(line[level+1:]), grow: grow}, true
}

// aiBullet is a bulleted or numbered line of a Markdown list: its indent,
// the mark it shows and the text after it.
type aiBullet struct {
	depth int
	mark  string
	text  string
}

// bulletOf tells whether a line is a list's, "-" or "*" or "1." first.
func bulletOf(line string) (aiBullet, bool) {
	trim := strings.TrimLeft(line, " ")
	depth := (len(line) - len(trim)) / 2
	switch {
	case strings.HasPrefix(trim, "- "), strings.HasPrefix(trim, "* "), strings.HasPrefix(trim, "+ "):
		return aiBullet{depth: depth, mark: "•", text: strings.TrimSpace(trim[2:])}, true
	}
	// A numbered line: its digits and the dot after them.
	i := 0
	for i < len(trim) && trim[i] >= '0' && trim[i] <= '9' {
		i++
	}
	if i > 0 && i < len(trim) && trim[i] == '.' {
		return aiBullet{depth: depth, mark: trim[:i] + ".", text: strings.TrimSpace(trim[i+1:])}, true
	}
	return aiBullet{}, false
}

// aiInlineSpans turns the emphasis of a line into spans: the code of it
// with a background, the bold with a weight and the italic with a slant.
// What reads as none of them stays as it is.
func aiInlineSpans(line string, p *palette, mono string, base float32) []ui.Span {
	var spans []ui.Span
	var plain strings.Builder
	flush := func() {
		if plain.Len() == 0 {
			return
		}
		spans = append(spans, ui.Span{Text: plain.String()})
		plain.Reset()
	}
	for i := 0; i < len(line); {
		switch {
		// The code of a line, between one tick and the next.
		case line[i] == '`':
			if j := strings.IndexByte(line[i+1:], '`'); j >= 0 {
				flush()
				spans = append(spans, ui.Span{
					Text: line[i+1 : i+1+j], Font: mono, Size: base - 0.5,
					Color: p.text, Background: p.text.Alpha(0.08), Radius: 3,
				})
				i += j + 2
				continue
			}
		// The bold of a line, between two pairs of stars or of underscores.
		case strings.HasPrefix(line[i:], "**"), strings.HasPrefix(line[i:], "__"):
			mark := line[i : i+2]
			if j := strings.Index(line[i+2:], mark); j >= 0 {
				flush()
				spans = append(spans, ui.Span{Text: line[i+2 : i+2+j], Weight: 650, Color: p.text})
				i += j + 4
				continue
			}
		// The italic of a line, between a star or an underscore and the next.
		case line[i] == '*', line[i] == '_':
			mark := line[i : i+1]
			if j := strings.Index(line[i+1:], mark); j > 0 {
				flush()
				spans = append(spans, ui.Span{Text: line[i+1 : i+1+j], Italic: true, Color: p.text})
				i += j + 2
				continue
			}
		}
		plain.WriteByte(line[i])
		i++
	}
	flush()
	return spans
}
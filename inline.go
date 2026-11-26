package md2pdf

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark/ast"
	east "github.com/yuin/goldmark/extension/ast"
)

// run is a piece of inline text in a single font, or a hard line break.
type run struct {
	text     string
	style    string
	size     float64
	link     string  // link target, if the text is part of a link
	raise    float64 // baseline shift (superscript)
	footnote int     // footnote number, if the text is a footnote reference
	brk      bool
}

// inlineRuns flattens the inline children of n into runs, keeping emphasis,
// inline code, links and footnote references. style and size are those of
// the enclosing text.
func (r *renderer) inlineRuns(n ast.Node, style string, size float64, out []run) []run {
	return r.inlineRunsIn(n, style, size, "", out)
}

func (r *renderer) inlineRunsIn(n ast.Node, style string, size float64, link string, out []run) []run {
	text := func(s, st string, sz float64) run { return run{text: s, style: st, size: sz, link: link} }
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch c := c.(type) {
		case *ast.Text:
			out = append(out, text(string(c.Segment.Value(r.source)), style, size))
			switch {
			case c.HardLineBreak():
				out = append(out, run{brk: true})
			case c.SoftLineBreak():
				out = append(out, text(" ", style, size))
			}
		case *ast.String:
			out = append(out, text(string(c.Value), style, size))
		case *ast.CodeSpan:
			out = append(out, text(r.codeSpanText(c), string(FontMono), size*r.st.Code.InlineScale))
		case *ast.Emphasis:
			out = r.inlineRunsIn(c, emphasize(style, c.Level), size, link, out)
		case *ast.Link:
			out = r.inlineRunsIn(c, style, size, string(c.Destination), out)
		case *ast.AutoLink:
			url := string(c.URL(r.source))
			rn := text(url, style, size)
			rn.link = autoLinkTarget(c, url)
			out = append(out, rn)
		case *east.FootnoteLink:
			out = append(out, run{
				text: strconv.Itoa(c.Index), style: style,
				size: size * supScale, raise: size * supRaise,
				footnote: c.Index, link: fmt.Sprintf("#fn:%d", c.Index),
			})
		case *east.FootnoteBacklink:
			// The footnote number links back instead.
		case *ast.RawHTML:
			if r.isLineBreakHTML(c) {
				out = append(out, run{brk: true})
			}
		default:
			// Images (alt text) and anything else: render the children.
			out = r.inlineRunsIn(c, style, size, link, out)
		}
	}
	return out
}

// codeSpanText returns the literal text of an inline code span.
func (r *renderer) codeSpanText(n *ast.CodeSpan) string {
	var buf bytes.Buffer
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch c := c.(type) {
		case *ast.Text:
			buf.Write(c.Segment.Value(r.source))
		case *ast.String:
			buf.Write(c.Value)
		}
	}
	return buf.String()
}

// isLineBreakHTML reports whether n is a <br> tag (<br>, <br/>, <br />).
func (r *renderer) isLineBreakHTML(n *ast.RawHTML) bool {
	var buf bytes.Buffer
	for i := 0; i < n.Segments.Len(); i++ {
		seg := n.Segments.At(i)
		buf.Write(seg.Value(r.source))
	}
	tag := strings.ToLower(strings.Join(strings.Fields(buf.String()), ""))
	return tag == "<br>" || tag == "<br/>"
}

// piece is the part of a word that uses one font.
type piece struct {
	text     string
	style    string
	size     float64
	link     string
	raise    float64
	footnote int
	w        float64 // width without trailing whitespace
	full     float64 // width including trailing whitespace
}

// word is a unit that is only broken across lines when it is wider than the
// line. A word can mix fonts, e.g. "`Publish`," is one word of two pieces.
type word struct {
	pieces []piece
	w      float64 // width without trailing whitespace
	brk    bool    // hard line break marker; no pieces
}

// words splits runs into words, measuring each piece in its own font.
func (r *renderer) words(runs []run) []word {
	var out []word
	var cur word
	flush := func() {
		if len(cur.pieces) == 0 {
			return
		}
		last := cur.pieces[len(cur.pieces)-1]
		for _, p := range cur.pieces[:len(cur.pieces)-1] {
			cur.w += p.full
		}
		cur.w += last.w
		out = append(out, cur)
		cur = word{}
	}
	for _, rn := range runs {
		if rn.brk {
			flush()
			out = append(out, word{brk: true})
			continue
		}
		r.setFont(rn.style, rn.size)
		for _, s := range splitWords(rn.text) {
			trimmed := strings.TrimRight(s, " \t")
			cur.pieces = append(cur.pieces, piece{
				text: s, style: rn.style, size: rn.size,
				link: rn.link, raise: rn.raise, footnote: rn.footnote,
				w: r.textWidth(trimmed), full: r.textWidth(s),
			})
			if trimmed != s {
				flush() // whitespace ends the word
			}
		}
	}
	flush()
	return out
}

// measureWords returns the width of the widest single word and of the widest
// line when nothing wraps.
func measureWords(words []word) (minW, maxW float64) {
	line := 0.0
	for _, wd := range words {
		if wd.brk {
			line = 0
			continue
		}
		minW = max(minW, wd.w)
		maxW = max(maxW, line+wd.w)
		last := wd.pieces[len(wd.pieces)-1]
		line += wd.w + (last.full - last.w)
	}
	return minW, maxW
}

// frag is text in one font placed at x on a line.
type frag struct {
	x        float64
	text     string
	style    string
	size     float64
	link     string
	raise    float64
	footnote int
}

// textLine is one laid-out line of inline text.
type textLine struct {
	frags []frag
	width float64 // excluding trailing whitespace
	end   float64 // x after the last fragment, including trailing whitespace
}

// add places p at the end of the line, merging it into the previous fragment
// when the font is the same.
func (l *textLine) add(p piece, text string, w, full float64) {
	if n := len(l.frags); n > 0 && l.frags[n-1].style == p.style && l.frags[n-1].size == p.size &&
		l.frags[n-1].link == p.link && l.frags[n-1].raise == p.raise && l.frags[n-1].footnote == 0 && p.footnote == 0 {
		l.frags[n-1].text += text
	} else {
		l.frags = append(l.frags, frag{
			x: l.end, text: text, style: p.style, size: p.size,
			link: p.link, raise: p.raise, footnote: p.footnote,
		})
	}
	l.width = max(l.width, l.end+w)
	l.end += full
}

// layoutEps absorbs floating-point error when a word is exactly as wide as
// the space for it (e.g. a column sized to its longest word).
const layoutEps = 0.01

// layoutWords wraps words into lines no wider than width.
func (r *renderer) layoutWords(words []word, width float64) []textLine {
	width += layoutEps
	var lines []textLine
	var line textLine
	newLine := func() {
		lines = append(lines, line)
		line = textLine{}
	}
	for _, wd := range words {
		switch {
		case wd.brk:
			newLine()
			continue
		case wd.w == 0 && len(line.frags) == 0:
			continue // whitespace at the start of a line
		case line.end > 0 && line.end+wd.w > width:
			newLine()
		}
		if wd.w <= width-line.end {
			for _, p := range wd.pieces {
				line.add(p, p.text, p.w, p.full)
			}
			continue
		}
		// The word is wider than the line: break it, piece by piece.
		for _, p := range wd.pieces {
			r.setFont(p.style, p.size)
			text := p.text
			for text != "" {
				trimmed := strings.TrimRight(text, " \t")
				if w := r.textWidth(trimmed); w <= width-line.end {
					line.add(p, text, w, r.textWidth(text))
					break
				}
				n := r.breakPoint(text, width-line.end)
				if n == 0 {
					if line.end > 0 {
						newLine()
						continue
					}
					_, n = utf8.DecodeRuneInString(text) // always make progress
				}
				w := r.textWidth(text[:n])
				line.add(p, text[:n], w, w)
				newLine()
				text = text[n:]
			}
		}
	}
	if len(line.frags) > 0 || len(lines) == 0 {
		lines = append(lines, line)
	}
	return lines
}

// fitPrefix returns the byte length of the longest rune-aligned prefix of s
// whose rendered width does not exceed avail.
func (r *renderer) fitPrefix(s string, avail float64) int {
	w := 0.0
	for i, ch := range s {
		w += r.textWidth(string(ch))
		if w > avail {
			return i
		}
	}
	return len(s)
}

// breakPoint returns where to break s so the first part fits in avail. It
// prefers breaking after a separator such as \ / . - so that paths, URLs and
// identifiers split at natural points instead of mid-name.
func (r *renderer) breakPoint(s string, avail float64) int {
	n := r.fitPrefix(s, avail)
	if n == len(s) || n == 0 {
		return n
	}
	for i := n; i > n/3 && i > 0; i-- {
		if strings.IndexByte(`\/.-_,;:|=&?`, s[i-1]) >= 0 {
			return i
		}
	}
	return n
}

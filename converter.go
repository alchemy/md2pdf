package md2pdf

import (
	"bytes"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/signintech/gopdf"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
)

const (
	defaultFontSize    = 12.0
	h1FontSize         = 28.0
	h2FontSize         = 22.0
	h3FontSize         = 18.0
	h4FontSize         = 16.0
	h5FontSize         = 14.0
	h6FontSize         = 13.0
	codeFontSize       = 10.0
	pageWidth          = 595.28 // A4
	pageHeight         = 841.89 // A4
	marginLeft         = 50.0
	marginRight        = 50.0
	marginTop          = 50.0
	marginBottom       = 50.0
	lineSpacing        = 1.4
	paragraphSpacing   = 8.0
	headingSpaceBefore = 14.0
	headingSpaceAfter  = 6.0
	listIndent         = 20.0
	blockquoteIndent   = 20.0
	quoteBarOffset     = 4.0 // bar x relative to the quote's outer edge
	quoteBarWidth      = 2.0
	codeBlockPadding   = 8.0
	codeTabWidth       = 4
	hrHeight           = 1.0
	tableCellPadding   = 5.0
	tableBorderWidth   = 0.5
)

// Option configures the converter.
type Option func(*Converter)

// WithRegularFont sets the path for the regular TTF font.
func WithRegularFont(path string) Option {
	return func(c *Converter) { c.regularFontPath = path }
}

// WithBoldFont sets the path for the bold TTF font.
func WithBoldFont(path string) Option {
	return func(c *Converter) { c.boldFontPath = path }
}

// WithMonoFont sets the path for the monospace TTF font.
func WithMonoFont(path string) Option {
	return func(c *Converter) { c.monoFontPath = path }
}

// WithItalicFont sets the path for the italic TTF font.
func WithItalicFont(path string) Option {
	return func(c *Converter) { c.italicFontPath = path }
}

// WithBoldItalicFont sets the path for the bold-italic TTF font.
func WithBoldItalicFont(path string) Option {
	return func(c *Converter) { c.boldItalicFontPath = path }
}

// Converter converts Markdown to PDF.
type Converter struct {
	regularFontPath    string
	boldFontPath       string
	monoFontPath       string
	italicFontPath     string
	boldItalicFontPath string
}

// New creates a new Converter with the given options.
func New(opts ...Option) *Converter {
	c := &Converter{}
	for _, o := range opts {
		o(c)
	}
	return c
}

// listState tracks one level of (possibly nested) list.
type listState struct {
	ordered bool
	marker  byte // '.' or ')' for ordered lists
	next    int  // number of the next ordered item
}

// quoteSpan tracks where an open blockquote's content starts and ends, so
// its bar can be drawn when the quote closes.
type quoteSpan struct {
	started            bool
	startPage, endPage int
	startY, endY       float64
}

// quoteBar is one drawn segment of a blockquote bar (one per page spanned).
type quoteBar struct {
	page   int
	x      float64
	y1, y2 float64
}

// drawCall records one piece of text placed on the page. It exists so tests
// can verify layout without parsing the generated PDF.
type drawCall struct {
	page  int
	x, y  float64
	width float64 // rendered width, excluding trailing whitespace
	style string  // logical font style in effect
	text  string
}

type renderer struct {
	pdf        *gopdf.GoPdf
	source     []byte
	curX, curY float64
	fontSize   float64
	fontStyle  string // "regular", "bold", "italic", "bold-italic", "mono"
	page       int
	lists      []listState
	quoteDepth int // nesting depth of blockquotes
	quotes     []quoteSpan
	quoteBars  []quoteBar // bars drawn so far (inspected by tests)
	styleStack []string   // font styles to restore when emphasis ends

	hasBold       bool
	hasItalic     bool
	hasBoldItalic bool
	hasMono       bool

	// Table state
	tableLeft  float64          // x of the table's left edge
	tableColW  []float64        // computed column widths
	tableAlign []east.Alignment // column alignments

	onDraw func(drawCall) // test hook; nil in production
}

func (r *renderer) setFont(style string, size float64) {
	r.fontSize = size
	r.fontStyle = style
	switch style {
	case "bold":
		if r.hasBold {
			_ = r.pdf.SetFont("bold", "", size)
			return
		}
		_ = r.pdf.SetFont("regular", "", size)
	case "italic":
		if r.hasItalic {
			_ = r.pdf.SetFont("italic", "", size)
			return
		}
		_ = r.pdf.SetFont("regular", "", size)
	case "bold-italic":
		if r.hasBoldItalic {
			_ = r.pdf.SetFont("bold-italic", "", size)
			return
		}
		if r.hasBold {
			_ = r.pdf.SetFont("bold", "", size)
			return
		}
		_ = r.pdf.SetFont("regular", "", size)
	case "mono":
		if r.hasMono {
			_ = r.pdf.SetFont("mono", "", size)
			return
		}
		_ = r.pdf.SetFont("regular", "", size)
	default:
		_ = r.pdf.SetFont("regular", "", size)
	}
}

func (r *renderer) textWidth(text string) float64 {
	w, _ := r.pdf.MeasureTextWidth(text)
	return w
}

func (r *renderer) lineHeight() float64 {
	return r.fontSize * lineSpacing
}

// ensureSpace starts a new page if height does not fit above the bottom margin.
func (r *renderer) ensureSpace(height float64) {
	if r.curY+height > pageHeight-marginBottom {
		r.pdf.AddPage()
		r.page++
		r.curY = marginTop
	}
}

// blockLeft is the left edge of the current block, indented by any
// enclosing blockquotes.
func (r *renderer) blockLeft() float64 {
	return marginLeft + blockquoteIndent*float64(r.quoteDepth)
}

// lineStartX is the x position where a continuation line of body text begins.
func (r *renderer) lineStartX() float64 {
	return r.blockLeft() + listIndent*float64(len(r.lists))
}

// emphasize combines the current style with bold (level 2) or italic.
func emphasize(style string, level int) string {
	bold := style == "bold" || style == "bold-italic" || level == 2
	italic := style == "italic" || style == "bold-italic" || level != 2
	switch {
	case style == "mono":
		return style
	case bold && italic:
		return "bold-italic"
	case bold:
		return "bold"
	default:
		return "italic"
	}
}

// newLine moves to the start of the next line, breaking the page if needed.
func (r *renderer) newLine() {
	r.curY += r.lineHeight()
	r.curX = r.lineStartX()
	r.ensureSpace(r.lineHeight())
}

// drawText places s with its upper-left corner at (x, y) in the current font.
func (r *renderer) drawText(x, y float64, s string) {
	if r.onDraw != nil {
		r.onDraw(drawCall{
			page:  r.page,
			x:     x,
			y:     y,
			width: r.textWidth(strings.TrimRight(s, " \t")),
			style: r.fontStyle,
			text:  s,
		})
	}
	r.pdf.SetX(x)
	r.pdf.SetY(y)
	_ = r.pdf.Cell(nil, s)
	r.markQuoteContent(y, y+r.fontSize*1.2)
}

// markQuoteContent extends every open blockquote to cover y1..y2 on the
// current page.
func (r *renderer) markQuoteContent(y1, y2 float64) {
	for i := range r.quotes {
		q := &r.quotes[i]
		if !q.started {
			q.started, q.startPage, q.startY = true, r.page, y1
		}
		if r.page > q.endPage || (r.page == q.endPage && y2 > q.endY) {
			q.endPage, q.endY = r.page, y2
		}
	}
}

// drawQuoteBar draws the vertical bar beside a closed blockquote, one segment
// per page it spans, then returns to the current page.
func (r *renderer) drawQuoteBar(q quoteSpan, x float64) {
	if !q.started {
		return // empty quote
	}
	r.pdf.SetLineWidth(quoteBarWidth)
	r.pdf.SetStrokeColor(200, 200, 200)
	for p := q.startPage; p <= q.endPage; p++ {
		y1, y2 := marginTop, pageHeight-marginBottom
		if p == q.startPage {
			y1 = q.startY
		}
		if p == q.endPage {
			y2 = q.endY
		}
		if y2 <= y1 {
			continue
		}
		_ = r.pdf.SetPage(p)
		r.pdf.Line(x, y1, x, y2)
		r.quoteBars = append(r.quoteBars, quoteBar{page: p, x: x, y1: y1, y2: y2})
	}
	_ = r.pdf.SetPage(r.page)
	r.pdf.SetStrokeColor(0, 0, 0)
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

// writeWrappedText flows text from the current position, wrapping at word
// boundaries and breaking words that are wider than a full line.
func (r *renderer) writeWrappedText(text string) {
	right := pageWidth - marginRight
	for _, word := range splitWords(text) {
		fitW := r.textWidth(strings.TrimRight(word, " \t"))
		if r.curX+fitW > right && r.curX > r.lineStartX()+1 {
			r.newLine()
		}
		for word != "" && r.curX+fitW > right {
			n := r.fitPrefix(word, right-r.curX)
			if n == 0 {
				if r.curX > r.lineStartX()+1 {
					r.newLine()
					continue
				}
				_, n = utf8.DecodeRuneInString(word) // always make progress
			}
			r.drawText(r.curX, r.curY, word[:n])
			word = word[n:]
			r.newLine()
			fitW = r.textWidth(strings.TrimRight(word, " \t"))
		}
		if word == "" {
			continue
		}
		r.drawText(r.curX, r.curY, word)
		r.curX += r.textWidth(word)
	}
}

// wrapLines splits text into lines no wider than width in the current font.
// Leading whitespace is preserved; words wider than width are broken.
func (r *renderer) wrapLines(text string, width float64) []string {
	var lines []string
	line := ""
	for _, word := range splitWords(text) {
		cand := line + word
		if r.textWidth(strings.TrimRight(cand, " \t")) <= width {
			line = cand
			continue
		}
		if strings.TrimSpace(line) != "" {
			lines = append(lines, strings.TrimRight(line, " \t"))
			line = ""
		}
		for r.textWidth(strings.TrimRight(word, " \t")) > width {
			n := r.fitPrefix(word, width)
			if n == 0 {
				_, n = utf8.DecodeRuneInString(word)
			}
			lines = append(lines, word[:n])
			word = word[n:]
		}
		line += word
	}
	if line != "" || len(lines) == 0 {
		lines = append(lines, strings.TrimRight(line, " \t"))
	}
	return lines
}

func splitWords(s string) []string {
	var words []string
	current := []byte{}
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' || s[i] == '\t' {
			current = append(current, s[i])
			words = append(words, string(current))
			current = current[:0]
		} else {
			current = append(current, s[i])
		}
	}
	if len(current) > 0 {
		words = append(words, string(current))
	}
	return words
}

// collectCellText extracts the plain-text content of a table cell.
func (r *renderer) collectCellText(cell ast.Node) string {
	var buf bytes.Buffer
	for child := cell.FirstChild(); child != nil; child = child.NextSibling() {
		r.collectText(child, &buf)
	}
	return buf.String()
}

func (r *renderer) collectText(node ast.Node, buf *bytes.Buffer) {
	switch n := node.(type) {
	case *ast.Text:
		seg := n.Segment
		buf.Write(r.source[seg.Start:seg.Stop])
	case *ast.String:
		buf.Write(n.Value)
	case *ast.CodeSpan:
		for child := n.FirstChild(); child != nil; child = child.NextSibling() {
			r.collectText(child, buf)
		}
		return // don't recurse children again
	}
	for child := node.FirstChild(); child != nil; child = child.NextSibling() {
		r.collectText(child, buf)
	}
}

// precomputeTableColumns measures every cell and returns column widths that fit
// within the available page width. If the content fits, leftover space is
// distributed proportionally. Otherwise each column keeps room for its longest
// word (so short cells don't break mid-word) and the rest is shared in
// proportion to how much each column would still like to grow.
func (r *renderer) precomputeTableColumns(table *east.Table) []float64 {
	numCols := len(table.Alignments)
	if numCols == 0 {
		return nil
	}
	maxW := make([]float64, numCols) // width of widest cell, unwrapped
	minW := make([]float64, numCols) // width of longest single word

	// Save/restore font state so measurement doesn't disturb rendering.
	prevStyle, prevSize := r.fontStyle, r.fontSize
	r.setFont("regular", defaultFontSize)

	for row := table.FirstChild(); row != nil; row = row.NextSibling() {
		col := 0
		for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
			if col >= numCols {
				break
			}
			txt := r.collectCellText(cell)
			w := r.textWidth(txt) + tableCellPadding*2
			if w > maxW[col] {
				maxW[col] = w
			}
			for _, word := range strings.Fields(txt) {
				if ww := r.textWidth(word) + tableCellPadding*2; ww > minW[col] {
					minW[col] = ww
				}
			}
			col++
		}
	}
	r.setFont(prevStyle, prevSize)

	available := pageWidth - r.blockLeft() - marginRight
	total, minTotal := 0.0, 0.0
	for i := range maxW {
		total += maxW[i]
		minTotal += minW[i]
	}
	switch {
	case total <= available:
		// Distribute leftover space proportionally.
		extra := available - total
		for i := range maxW {
			maxW[i] += extra * (maxW[i] / total)
		}
	case minTotal <= available:
		// Keep every column at least as wide as its longest word.
		extra := available - minTotal
		want := total - minTotal
		for i := range maxW {
			maxW[i] = minW[i] + extra*((maxW[i]-minW[i])/want)
		}
	default:
		// Even single words don't fit: shrink proportionally.
		for i := range maxW {
			maxW[i] = maxW[i] / total * available
		}
	}
	return maxW
}

// renderTableRow draws a header or body row. Cell text wraps within its
// column, and the row grows tall enough for the cell with the most lines.
func (r *renderer) renderTableRow(row ast.Node, header bool) {
	style := "regular"
	if header {
		style = "bold"
	}
	r.setFont(style, defaultFontSize)
	lh := r.lineHeight()

	cells := make([][]string, len(r.tableColW))
	maxLines := 1
	col := 0
	for cell := row.FirstChild(); cell != nil && col < len(r.tableColW); cell = cell.NextSibling() {
		cells[col] = r.wrapLines(r.collectCellText(cell), r.tableColW[col]-tableCellPadding*2)
		if len(cells[col]) > maxLines {
			maxLines = len(cells[col])
		}
		col++
	}

	rowH := float64(maxLines)*lh + tableCellPadding*2
	r.ensureSpace(rowH)
	rowY := r.curY

	if header {
		r.pdf.SetFillColor(230, 230, 230)
		r.pdf.RectFromUpperLeftWithStyle(r.tableLeft, rowY, pageWidth-r.tableLeft-marginRight, rowH, "F")
		r.pdf.SetFillColor(0, 0, 0)
	}

	x := r.tableLeft
	for col, lines := range cells {
		colW := r.tableColW[col]
		align := east.AlignLeft
		if col < len(r.tableAlign) {
			align = r.tableAlign[col]
		}
		for i, ln := range lines {
			tw := r.textWidth(ln)
			var textX float64
			switch align {
			case east.AlignCenter:
				textX = x + (colW-tw)/2
			case east.AlignRight:
				textX = x + colW - tableCellPadding - tw
			default:
				textX = x + tableCellPadding
			}
			r.drawText(textX, rowY+tableCellPadding+float64(i)*lh, ln)
		}
		x += colW
	}

	r.pdf.SetLineWidth(tableBorderWidth)
	r.pdf.SetStrokeColor(180, 180, 180)
	x = r.tableLeft
	for _, colW := range r.tableColW {
		r.pdf.RectFromUpperLeftWithStyle(x, rowY, colW, rowH, "D")
		x += colW
	}
	r.pdf.SetStrokeColor(0, 0, 0)

	r.markQuoteContent(rowY, rowY+rowH)
	r.curY += rowH
	r.curX = r.blockLeft()
	r.setFont("regular", defaultFontSize)
}

// renderCode draws a code block line by line, wrapping lines wider than the
// page. When shaded, the background is drawn per line so it follows the block
// across page breaks.
func (r *renderer) renderCode(lines *text.Segments, shaded bool) {
	r.setFont("mono", codeFontSize)
	left := r.blockLeft()
	boxW := pageWidth - left - marginRight
	textW := boxW - codeBlockPadding*2
	lh := r.lineHeight()
	pad := 0.0
	if shaded {
		pad = codeBlockPadding
	}
	shade := func(y, h float64) {
		if !shaded || h <= 0 {
			return
		}
		r.pdf.SetFillColor(240, 240, 240)
		r.pdf.RectFromUpperLeftWithStyle(left, y, boxW, h, "F")
		r.pdf.SetFillColor(0, 0, 0)
		r.markQuoteContent(y, y+h)
	}

	r.ensureSpace(pad + lh)
	shade(r.curY, pad)
	r.curY += pad
	for i := 0; i < lines.Len(); i++ {
		seg := lines.At(i)
		line := strings.TrimRight(string(seg.Value(r.source)), "\r\n")
		line = strings.ReplaceAll(line, "\t", strings.Repeat(" ", codeTabWidth))
		for _, visual := range r.wrapLines(line, textW) {
			r.ensureSpace(lh)
			shade(r.curY, lh)
			r.drawText(left+codeBlockPadding, r.curY, visual)
			r.curY += lh
		}
	}
	r.ensureSpace(pad)
	shade(r.curY, pad)
	r.curY += pad

	r.curX = marginLeft
	r.setFont("regular", defaultFontSize)
}

func (r *renderer) renderNode(node ast.Node, entering bool) {
	switch n := node.(type) {
	case *ast.Document:
		// nothing

	case *ast.Heading:
		if entering {
			r.curY += headingSpaceBefore
			r.curX = r.blockLeft()
			size := headingSize(n.Level)
			r.setFont("bold", size)
			r.ensureSpace(size * lineSpacing)
		} else {
			r.curY += r.lineHeight() + headingSpaceAfter
			r.curX = marginLeft
			r.setFont("regular", defaultFontSize)
		}

	case *ast.Paragraph:
		if entering {
			r.curX = r.lineStartX()
			r.ensureSpace(r.lineHeight())
		} else {
			r.curY += r.lineHeight() + paragraphSpacing
			r.curX = marginLeft
		}

	case *ast.TextBlock:
		if entering {
			r.curX = r.lineStartX()
		} else {
			r.curY += r.lineHeight()
			r.curX = marginLeft
		}

	case *ast.Text:
		if entering {
			s := string(n.Segment.Value(r.source))
			switch {
			case n.HardLineBreak():
				r.writeWrappedText(s)
				r.newLine()
			case n.SoftLineBreak():
				// CommonMark: a soft line break renders as a space.
				r.writeWrappedText(s + " ")
			default:
				r.writeWrappedText(s)
			}
		}

	case *ast.String:
		if entering {
			r.writeWrappedText(string(n.Value))
		}

	case *ast.CodeSpan:
		if entering {
			prevStyle := r.fontStyle
			prevSize := r.fontSize
			r.setFont("mono", codeFontSize)
			var buf bytes.Buffer
			for child := n.FirstChild(); child != nil; child = child.NextSibling() {
				if t, ok := child.(*ast.Text); ok {
					seg := t.Segment
					buf.Write(r.source[seg.Start:seg.Stop])
				}
			}
			r.writeWrappedText(buf.String())
			r.setFont(prevStyle, prevSize)
		}

	case *ast.Emphasis:
		// Emphasis nests (e.g. ***x***, or **x** in a heading), so restore the
		// enclosing style on exit rather than resetting to regular.
		if entering {
			r.styleStack = append(r.styleStack, r.fontStyle)
			r.setFont(emphasize(r.fontStyle, n.Level), r.fontSize)
		} else if k := len(r.styleStack); k > 0 {
			r.setFont(r.styleStack[k-1], r.fontSize)
			r.styleStack = r.styleStack[:k-1]
		}

	case *ast.Link:
		// Link text is rendered by its children; gopdf doesn't support clickable links easily.

	case *ast.AutoLink:
		if entering {
			url := string(n.URL(r.source))
			r.writeWrappedText(url)
		}

	case *ast.List:
		if entering {
			r.lists = append(r.lists, listState{
				ordered: n.IsOrdered(),
				marker:  n.Marker,
				next:    n.Start,
			})
		} else {
			r.lists = r.lists[:len(r.lists)-1]
		}

	case *ast.ListItem:
		if entering {
			ls := &r.lists[len(r.lists)-1]
			bullet := "• "
			if ls.ordered {
				bullet = strconv.Itoa(ls.next) + string(ls.marker) + " "
				ls.next++
			}
			indent := r.blockLeft() + listIndent*float64(len(r.lists)-1)
			r.ensureSpace(r.lineHeight())
			r.drawText(indent, r.curY, bullet)
			r.curX = indent + r.textWidth(bullet)
		}

	case *ast.Blockquote:
		if entering {
			r.quotes = append(r.quotes, quoteSpan{})
			r.quoteDepth++
		} else {
			q := r.quotes[len(r.quotes)-1]
			r.quotes = r.quotes[:len(r.quotes)-1]
			r.quoteDepth--
			r.drawQuoteBar(q, r.blockLeft()+quoteBarOffset)
		}
		r.curX = r.blockLeft()

	case *ast.FencedCodeBlock:
		if entering {
			r.curY += paragraphSpacing
			r.renderCode(n.Lines(), true)
			r.curY += paragraphSpacing
		}

	case *ast.CodeBlock:
		if entering {
			r.renderCode(n.Lines(), false)
		}

	case *ast.ThematicBreak:
		if entering {
			r.curY += paragraphSpacing
			r.ensureSpace(hrHeight + paragraphSpacing*2)
			r.pdf.SetLineWidth(hrHeight)
			r.pdf.SetStrokeColor(180, 180, 180)
			r.pdf.Line(marginLeft, r.curY, pageWidth-marginRight, r.curY)
			r.pdf.SetStrokeColor(0, 0, 0)
			r.curY += paragraphSpacing
			r.curX = marginLeft
		}

	case *east.Table:
		if entering {
			r.curY += paragraphSpacing
			r.tableAlign = n.Alignments
			r.tableLeft = r.blockLeft()
			r.tableColW = r.precomputeTableColumns(n)
		} else {
			r.tableColW = nil
			r.tableAlign = nil
			r.curY += paragraphSpacing
			r.curX = marginLeft
		}

	case *east.TableHeader:
		if entering {
			r.renderTableRow(n, true)
		}

	case *east.TableRow:
		if entering {
			r.renderTableRow(n, false)
		}

	case *east.TableCell:
		// Cell content is rendered by renderTableRow.

	case *ast.HTMLBlock, *ast.RawHTML:
		// skip raw HTML
	}
}

func headingSize(level int) float64 {
	switch level {
	case 1:
		return h1FontSize
	case 2:
		return h2FontSize
	case 3:
		return h3FontSize
	case 4:
		return h4FontSize
	case 5:
		return h5FontSize
	default:
		return h6FontSize
	}
}

// Convert reads Markdown from src and writes PDF to w.
func (c *Converter) Convert(src io.Reader, w io.Writer) error {
	mdBytes, err := io.ReadAll(src)
	if err != nil {
		return err
	}
	r, err := c.render(mdBytes, nil)
	if err != nil {
		return err
	}
	return r.pdf.Write(w)
}

// render lays out the Markdown document into a PDF held by the returned
// renderer. onDraw, if non-nil, is called for every piece of text placed.
func (c *Converter) render(mdBytes []byte, onDraw func(drawCall)) (*renderer, error) {
	pdf := &gopdf.GoPdf{}
	pdf.Start(gopdf.Config{PageSize: *gopdf.PageSizeA4})
	pdf.AddPage()

	if err := c.loadFonts(pdf); err != nil {
		return nil, err
	}

	r := &renderer{
		pdf:           pdf,
		source:        mdBytes,
		curX:          marginLeft,
		curY:          marginTop,
		fontSize:      defaultFontSize,
		fontStyle:     "regular",
		page:          1,
		hasBold:       c.boldFontPath != "",
		hasItalic:     c.italicFontPath != "",
		hasBoldItalic: c.boldItalicFontPath != "",
		hasMono:       c.monoFontPath != "",
		onDraw:        onDraw,
	}

	r.setFont("regular", defaultFontSize)

	md := goldmark.New(goldmark.WithExtensions(extension.Table))
	doc := md.Parser().Parse(text.NewReader(mdBytes))

	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		// Children of code spans are rendered by the CodeSpan case.
		if _, ok := node.Parent().(*ast.CodeSpan); ok {
			if _, ok := node.(*ast.Text); ok {
				return ast.WalkSkipChildren, nil
			}
		}
		// Code blocks and table rows render their own content.
		switch node.Kind() {
		case ast.KindFencedCodeBlock, ast.KindCodeBlock, east.KindTableHeader, east.KindTableRow:
			if entering {
				r.renderNode(node, entering)
			}
			return ast.WalkSkipChildren, nil
		}
		r.renderNode(node, entering)
		return ast.WalkContinue, nil
	})

	return r, nil
}

func (c *Converter) loadFonts(pdf *gopdf.GoPdf) error {
	// Use discovered system fonts for any paths not explicitly set.
	if c.regularFontPath == "" {
		found := discoverFonts()
		if found.regular == "" {
			return fmt.Errorf("md2pdf: no TTF font found; install Noto Sans or pass WithRegularFont()")
		}
		if c.regularFontPath == "" {
			c.regularFontPath = found.regular
		}
		if c.boldFontPath == "" {
			c.boldFontPath = found.bold
		}
		if c.italicFontPath == "" {
			c.italicFontPath = found.italic
		}
		if c.boldItalicFontPath == "" {
			c.boldItalicFontPath = found.boldItalic
		}
		if c.monoFontPath == "" {
			c.monoFontPath = found.mono
		}
	}

	if err := pdf.AddTTFFont("regular", c.regularFontPath); err != nil {
		return fmt.Errorf("md2pdf: loading regular font: %w", err)
	}
	if c.boldFontPath != "" {
		if err := pdf.AddTTFFont("bold", c.boldFontPath); err != nil {
			return fmt.Errorf("md2pdf: loading bold font: %w", err)
		}
	}
	if c.italicFontPath != "" {
		if err := pdf.AddTTFFont("italic", c.italicFontPath); err != nil {
			return fmt.Errorf("md2pdf: loading italic font: %w", err)
		}
	}
	if c.boldItalicFontPath != "" {
		if err := pdf.AddTTFFont("bold-italic", c.boldItalicFontPath); err != nil {
			return fmt.Errorf("md2pdf: loading bold-italic font: %w", err)
		}
	}
	if c.monoFontPath != "" {
		if err := pdf.AddTTFFont("mono", c.monoFontPath); err != nil {
			return fmt.Errorf("md2pdf: loading mono font: %w", err)
		}
	}
	return nil
}

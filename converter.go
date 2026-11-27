package md2pdf

import (
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/signintech/gopdf"
	"github.com/signintech/gopdf/fontmaker/core"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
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

// WithFallbackFont sets the TTF font used for characters the other fonts
// lack (default: the bundled DejaVu Sans).
func WithFallbackFont(path string) Option {
	return func(c *Converter) { c.fallbackFontPath = path }
}

// WithSystemFonts makes the converter look for installed fonts (Noto Sans,
// DejaVu, Liberation, Arial or Segoe UI) instead of using the bundled text fonts.
func WithSystemFonts() Option {
	return func(c *Converter) { c.systemFonts = true }
}

// WithBaseDir sets the directory that relative image paths are resolved
// against, normally the directory of the Markdown file (default: the
// current directory).
func WithBaseDir(dir string) Option {
	return func(c *Converter) { c.baseDir = dir }
}

// WithWarnings registers a function that receives non-fatal problems, such
// as images that cannot be loaded or links to unknown anchors.
func WithWarnings(f func(string)) Option {
	return func(c *Converter) { c.warn = f }
}

// WithTitle sets the {title} used in headers and footers (default: the text
// of the document's first level-1 heading).
func WithTitle(title string) Option {
	return func(c *Converter) { c.title = title }
}

// WithStyle sets the layout and decoration style. The style is copied, so
// later changes to s do not affect the converter. Default: DefaultStyle().
func WithStyle(s *Style) Option {
	return func(c *Converter) {
		cp := *s
		c.style = &cp
	}
}

// Converter converts Markdown to PDF.
type Converter struct {
	style              *Style
	regularFontPath    string
	boldFontPath       string
	monoFontPath       string
	italicFontPath     string
	boldItalicFontPath string
	fallbackFontPath   string
	systemFonts        bool
	baseDir            string
	warn               func(string)
	title              string
	now                func() time.Time // for tests; nil means time.Now
}

// New creates a new Converter with the given options.
func New(opts ...Option) *Converter {
	c := &Converter{}
	for _, o := range opts {
		o(c)
	}
	if c.style == nil {
		c.style = DefaultStyle()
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
	x, y  float64 // y is the top of the line the text belongs to
	slot  string  // font actually used ("fallback" for substituted characters)
	top   float64 // y actually passed to the PDF, after baseline alignment
	size  float64 // font size
	width float64 // rendered width, excluding trailing whitespace
	style string  // logical font style in effect
	link  string  // link target, if the text is a link
	note  bool    // drawn in the footnote area at the page bottom
	frame bool    // drawn as a running header or footer
	text  string
}

type renderer struct {
	st         *Style
	pdf        *gopdf.GoPdf
	source     []byte
	curX, curY float64
	fontSize   float64
	fontStyle  string // "regular", "bold", "italic", "bold-italic", "mono"
	fontSlot   string // font file actually selected, after fallbacks
	ascent     map[string]float64
	baseStyle  string  // style of the current block's text, for baseline alignment
	baseSize   float64 // size of the current block's text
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
	hasFallback   bool
	glyphs        map[string]map[rune]bool // per font slot: does it have the rune?

	// Table state
	tableLeft     float64          // x of the table's left edge
	tableColW     []float64        // computed column widths
	tableAlign    []east.Alignment // column alignments
	tableHead     ast.Node         // header row, repeated after page breaks
	tableWords    map[ast.Node][]word
	tableHeadH    float64 // height of the header row
	tableFreshTop float64 // y below a header drawn at the top of the current page

	// Links and anchors
	link        string          // target of the link being drawn: URL or "#anchor"
	pendingLink *linkArea       // clickable area still growing along the line
	raise       float64         // baseline shift for superscripts (footnote references)
	anchorNames map[string]bool // anchors that exist in the document
	anchorSet   map[string]bool // anchors already placed

	// Footnotes
	footnoteDefs map[int]*east.Footnote
	fnSeen       map[int]bool // footnotes already placed or deferred
	fnPage       []footnote   // footnotes at the bottom of the current page
	fnDeferred   []footnote   // footnotes that did not fit; go on the next page
	fnReserve    float64      // height reserved at the page bottom for fnPage
	inFootnotes  bool
	inFurniture  bool // drawing headers and footers
	title, date  string
	pageBottoms  map[int]float64 // content bottom of finished pages

	// Images
	baseDir string
	images  map[string]*loadedImage

	warn   func(string)
	warned map[string]bool

	onDraw func(drawCall) // test hook; nil in production
}

// warnf reports a non-fatal problem once.
func (r *renderer) warnf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if r.warn == nil || r.warned[msg] {
		return
	}
	r.warned[msg] = true
	r.warn(msg)
}

// slotFor returns the loaded font used for style, applying fallbacks when
// a style's font file was not provided.
func (r *renderer) slotFor(style string) string {
	switch style {
	case "bold":
		if r.hasBold {
			return "bold"
		}
	case "italic":
		if r.hasItalic {
			return "italic"
		}
	case "bold-italic":
		if r.hasBoldItalic {
			return "bold-italic"
		}
		if r.hasBold {
			return "bold"
		}
	case "mono":
		if r.hasMono {
			return "mono"
		}
	}
	return "regular"
}

func (r *renderer) setFont(style string, size float64) {
	r.fontSize = size
	r.fontStyle = style
	r.fontSlot = r.slotFor(style)
	_ = r.pdf.SetFont(r.fontSlot, "", size)
}

// setBase sets the font of the current block's text, which defines where the
// baseline of each line sits.
func (r *renderer) setBase(style string, size float64) {
	r.baseStyle, r.baseSize = style, size
	r.setFont(style, size)
}

// textWidth measures text in the current font, using the fallback font's
// widths for characters the current font lacks.
func (r *renderer) textWidth(text string) float64 {
	w := 0.0
	for _, seg := range r.fallbackSegments(text) {
		if seg.fallback {
			_ = r.pdf.SetFont("fallback", "", r.fontSize)
		}
		sw, _ := r.pdf.MeasureTextWidth(seg.text)
		w += sw
		if seg.fallback {
			_ = r.pdf.SetFont(r.fontSlot, "", r.fontSize)
		}
	}
	return w
}

// textSegment is a run of text drawn with the current font or the fallback.
type textSegment struct {
	text     string
	fallback bool
}

// fallbackSegments splits s into runs the current font can draw and runs of
// characters it lacks that the fallback font has.
func (r *renderer) fallbackSegments(s string) []textSegment {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii || !r.hasFallback || r.fontSlot == "fallback" {
		return []textSegment{{text: s}}
	}
	var segs []textSegment
	start, cur := 0, false
	for i, ch := range s {
		fb := !r.hasGlyph(r.fontSlot, ch) && r.hasGlyph("fallback", ch)
		if i > start && fb != cur {
			segs = append(segs, textSegment{s[start:i], cur})
			start = i
		}
		cur = fb
	}
	return append(segs, textSegment{s[start:], cur})
}

// hasGlyph reports whether the font in slot has a glyph for ch.
func (r *renderer) hasGlyph(slot string, ch rune) bool {
	if ch < 0x80 {
		return true
	}
	m := r.glyphs[slot]
	if m == nil {
		m = map[rune]bool{}
		r.glyphs[slot] = m
	}
	ok, seen := m[ch]
	if !seen {
		if slot != r.fontSlot {
			_ = r.pdf.SetFont(slot, "", r.fontSize)
		}
		ok, _ = r.pdf.IsCurrFontContainGlyph(ch)
		if slot != r.fontSlot {
			_ = r.pdf.SetFont(r.fontSlot, "", r.fontSize)
		}
		m[ch] = ok
	}
	return ok
}

func (r *renderer) lineHeight() float64 {
	return r.baseSize * r.st.Body.LineHeight
}

func (r *renderer) setFillColor(c Color) { r.pdf.SetFillColor(c.R, c.G, c.B) }

func (r *renderer) setStrokeColor(c Color) { r.pdf.SetStrokeColor(c.R, c.G, c.B) }

// pageBottom is the lowest y content may reach: the bottom margin, raised
// by the footnotes placed on this page.
func (r *renderer) pageBottom() float64 {
	return r.st.Page.Height - r.st.Page.Margins.Bottom - r.fnReserve
}

// newPage draws the current page's footnotes and starts a new page, carrying
// over footnotes that did not fit.
func (r *renderer) newPage() {
	r.flushFootnotes()
	r.flushLink() // links belong to the page they are on
	r.pdf.AddPage()
	r.page++
	r.curY = r.st.Page.Margins.Top
	deferred := r.fnDeferred
	r.fnDeferred = nil
	for _, fn := range deferred {
		r.reserveFootnote(fn)
	}
}

// ensureSpace starts a new page if height does not fit above the bottom margin.
func (r *renderer) ensureSpace(height float64) {
	if r.curY+height > r.pageBottom() {
		r.newPage()
	}
}

// blockLeft is the left edge of the current block, indented by any
// enclosing blockquotes.
func (r *renderer) blockLeft() float64 {
	return r.st.Page.Margins.Left + r.st.Blockquote.Indent*float64(r.quoteDepth)
}

// lineStartX is the x position where a continuation line of body text begins.
func (r *renderer) lineStartX() float64 {
	return r.blockLeft() + r.st.List.Indent*float64(len(r.lists))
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

// drawText places s on the line whose top is y, in the current font. Text in
// a different font or size than the block's (such as inline code) is shifted
// so that all text on the line shares the same baseline.
//
// Characters the current font lacks are drawn with the fallback font.
func (r *renderer) drawText(x, y float64, s string) {
	baseline := y + r.ascent[r.slotFor(r.baseStyle)]*r.baseSize
	for _, seg := range r.fallbackSegments(s) {
		slot := r.fontSlot
		if seg.fallback {
			slot = "fallback"
			_ = r.pdf.SetFont(slot, "", r.fontSize)
		}
		top := baseline - r.ascent[slot]*r.fontSize - r.raise
		w, _ := r.pdf.MeasureTextWidth(seg.text)
		if r.onDraw != nil {
			tw, _ := r.pdf.MeasureTextWidth(strings.TrimRight(seg.text, " \t"))
			r.onDraw(drawCall{
				page:  r.page,
				x:     x,
				y:     y,
				slot:  slot,
				top:   top,
				size:  r.fontSize,
				width: tw,
				style: r.fontStyle,
				link:  r.link,
				note:  r.inFootnotes,
				frame: r.inFurniture,
				text:  seg.text,
			})
		}
		r.pdf.SetX(x)
		r.pdf.SetY(top)
		if r.link != "" {
			c := r.st.Link.Color
			r.pdf.SetTextColor(c.R, c.G, c.B)
		}
		_ = r.pdf.Cell(nil, seg.text)
		if r.link != "" {
			r.pdf.SetTextColor(0, 0, 0)
			tw, _ := r.pdf.MeasureTextWidth(strings.TrimRight(seg.text, " \t"))
			r.addLink(x, y, w, r.baseSize*r.st.Body.LineHeight)
			if r.st.Link.Underline && tw > 0 {
				uy := baseline - r.raise + r.fontSize*0.12
				r.pdf.SetLineWidth(r.fontSize * 0.06)
				r.setStrokeColor(r.st.Link.Color)
				r.pdf.Line(x, uy, x+tw, uy)
				r.pdf.SetStrokeColor(0, 0, 0)
			}
		}
		x += w
		if seg.fallback {
			_ = r.pdf.SetFont(r.fontSlot, "", r.fontSize)
		}
	}
	if !r.inFootnotes && !r.inFurniture {
		r.markQuoteContent(y, y+r.baseSize*1.2)
	}
}

// linkArea is a clickable rectangle waiting to be added to the page.
type linkArea struct {
	target     string
	x, y, w, h float64
}

// addLink makes the rectangle at (x, y) clickable, pointing at r.link.
// Adjacent rectangles of the same link on the same line (text is drawn word
// by word) are merged into one.
func (r *renderer) addLink(x, y, w, h float64) {
	if w <= 0 || r.link == "" {
		return
	}
	if p := r.pendingLink; p != nil && p.target == r.link && p.y == y && p.h == h && math.Abs(p.x+p.w-x) < 0.5 {
		p.w = x + w - p.x
		return
	}
	r.flushLink()
	r.pendingLink = &linkArea{target: r.link, x: x, y: y, w: w, h: h}
}

// flushLink adds the pending link rectangle to the current page. Internal
// links ("#name") are only added for anchors that exist, since a dangling
// one would produce an invalid PDF.
func (r *renderer) flushLink() {
	p := r.pendingLink
	if p == nil {
		return
	}
	r.pendingLink = nil
	if name, ok := strings.CutPrefix(p.target, "#"); ok {
		if !r.anchorNames[name] {
			r.warnf("link to unknown anchor %q", p.target)
			return
		}
		r.pdf.AddInternalLink(name, p.x, p.y, p.w, p.h)
		return
	}
	r.pdf.AddExternalLink(p.target, p.x, p.y, p.w, p.h)
}

// setAnchor makes y on the current page the destination of internal links to
// name. Only the first placement of a name counts.
func (r *renderer) setAnchor(name string, y float64) {
	if name == "" || r.anchorSet[name] {
		return
	}
	r.anchorSet[name] = true
	r.pdf.SetY(y)
	r.pdf.SetAnchor(name)
}

// headingID returns the anchor name generated for a heading.
func headingID(n *ast.Heading) string {
	if v, ok := n.AttributeString("id"); ok {
		if b, ok := v.([]byte); ok {
			return string(b)
		}
	}
	return ""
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
	r.pdf.SetLineWidth(r.st.Blockquote.BarWidth)
	r.setStrokeColor(r.st.Blockquote.BarColor)
	for p := q.startPage; p <= q.endPage; p++ {
		y1, y2 := r.st.Page.Margins.Top, r.st.Page.Height-r.st.Page.Margins.Bottom
		if b, ok := r.pageBottoms[p]; ok {
			y2 = b
		}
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

// writeWrappedText flows text from the current position, wrapping at word
// boundaries and breaking words that are wider than a full line.
func (r *renderer) writeWrappedText(text string) {
	right := r.st.Page.Width - r.st.Page.Margins.Right
	for _, word := range splitWords(text) {
		fitW := r.textWidth(strings.TrimRight(word, " \t"))
		if r.curX+fitW > right && r.curX > r.lineStartX()+1 {
			r.newLine()
		}
		for word != "" && r.curX+fitW > right {
			n := r.breakPoint(word, right-r.curX)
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
			n := r.breakPoint(word, width)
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

// renderCode draws a code block line by line, wrapping lines wider than the
// page. When shaded, the background is drawn per line so it follows the block
// across page breaks.
func (r *renderer) renderCode(lines *text.Segments, shaded bool) {
	r.setBase("mono", r.st.Code.FontSize)
	left := r.blockLeft()
	boxW := r.st.Page.Width - left - r.st.Page.Margins.Right
	textW := boxW - r.st.Code.Block.Padding*2
	lh := r.lineHeight()
	pad := 0.0
	if shaded {
		pad = r.st.Code.Block.Padding
	}
	shade := func(y, h float64) {
		if !shaded || h <= 0 {
			return
		}
		r.setFillColor(r.st.Code.Block.Background)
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
		line = strings.ReplaceAll(line, "\t", strings.Repeat(" ", r.st.Code.TabWidth))
		for _, visual := range r.wrapLines(line, textW) {
			r.ensureSpace(lh)
			shade(r.curY, lh)
			r.drawText(left+r.st.Code.Block.Padding, r.curY, visual)
			r.curY += lh
		}
	}
	r.ensureSpace(pad)
	shade(r.curY, pad)
	r.curY += pad

	r.curX = r.st.Page.Margins.Left
	r.setBase("regular", r.st.Body.FontSize)
}

func (r *renderer) renderNode(node ast.Node, entering bool) {
	switch n := node.(type) {
	case *ast.Document:
		// nothing

	case *ast.Heading:
		if entering {
			r.curY += r.st.Headings.SpaceBefore
			r.curX = r.blockLeft()
			size := r.headingSize(n.Level)
			// Keep the whole heading, wrapped lines included, on the same page
			// as the start of what follows it.
			r.ensureSpace(r.headingHeight(n, size) + r.st.Headings.SpaceAfter + r.keepWithNext(n.NextSibling()))
			r.setBase(string(r.st.Headings.Font), size)
			r.setAnchor(headingID(n), r.curY)
		} else {
			r.curY += r.lineHeight() + r.st.Headings.SpaceAfter
			r.curX = r.st.Page.Margins.Left
			r.setBase("regular", r.st.Body.FontSize)
		}

	case *ast.Paragraph:
		if entering {
			r.curX = r.lineStartX()
			r.ensureSpace(r.lineHeight())
		} else {
			r.curY += r.lineHeight() + r.st.Body.ParagraphSpacing
			r.curX = r.st.Page.Margins.Left
		}

	case *ast.TextBlock:
		if entering {
			r.curX = r.lineStartX()
		} else {
			r.curY += r.lineHeight()
			r.curX = r.st.Page.Margins.Left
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
			// Inline code is sized relative to the text around it (body,
			// heading or table cell) and shares its baseline.
			prevStyle := r.fontStyle
			prevSize := r.fontSize
			r.setFont("mono", prevSize*r.st.Code.InlineScale)
			r.writeWrappedText(r.codeSpanText(n))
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
		// The children draw the link text; drawText makes it clickable.
		if entering {
			r.link = string(n.Destination)
		} else {
			r.link = ""
		}

	case *ast.AutoLink:
		if entering {
			url := string(n.URL(r.source))
			r.link = autoLinkTarget(n, url)
			r.writeWrappedText(url)
			r.link = ""
		}

	case *ast.Image:
		if entering {
			r.drawImage(n)
		}

	case *east.FootnoteLink:
		if entering {
			r.footnoteRef(n.Index)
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
			bullet := r.st.List.Bullet + " "
			if ls.ordered {
				bullet = strconv.Itoa(ls.next) + string(ls.marker) + " "
				ls.next++
			}
			indent := r.blockLeft() + r.st.List.Indent*float64(len(r.lists)-1)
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
			r.drawQuoteBar(q, r.blockLeft()+r.st.Blockquote.BarOffset)
		}
		r.curX = r.blockLeft()

	case *ast.FencedCodeBlock:
		if entering {
			r.curY += r.st.Body.ParagraphSpacing
			r.renderCode(n.Lines(), true)
			r.curY += r.st.Body.ParagraphSpacing
		}

	case *ast.CodeBlock:
		if entering {
			r.renderCode(n.Lines(), false)
		}

	case *ast.ThematicBreak:
		if entering {
			r.curY += r.st.Body.ParagraphSpacing
			r.ensureSpace(r.st.Rule.Thickness + r.st.Body.ParagraphSpacing*2)
			r.pdf.SetLineWidth(r.st.Rule.Thickness)
			r.setStrokeColor(r.st.Rule.Color)
			r.pdf.Line(r.st.Page.Margins.Left, r.curY, r.st.Page.Width-r.st.Page.Margins.Right, r.curY)
			r.pdf.SetStrokeColor(0, 0, 0)
			r.curY += r.st.Body.ParagraphSpacing
			r.curX = r.st.Page.Margins.Left
		}

	case *east.Table:
		if entering {
			r.curY += r.st.Body.ParagraphSpacing
			r.startTable(n)
		} else {
			r.tableColW, r.tableAlign, r.tableHead, r.tableWords = nil, nil, nil, nil
			r.curY += r.st.Body.ParagraphSpacing
			r.curX = r.st.Page.Margins.Left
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

	case *ast.RawHTML:
		// <br> is the usual way to force a line break; other HTML is dropped.
		if entering && r.isLineBreakHTML(n) {
			r.newLine()
		}

	case *ast.HTMLBlock:
		// skip raw HTML
	}
}

// headingHeight returns the height of heading n once wrapped to the page.
func (r *renderer) headingHeight(n *ast.Heading, size float64) float64 {
	font := string(r.st.Headings.Font)
	width := r.st.Page.Width - r.st.Page.Margins.Right - r.blockLeft()
	lines := r.layoutWords(r.words(r.inlineRuns(n, font, size, nil)), width)
	r.setFont(r.baseStyle, r.baseSize) // measuring changed the current font
	return float64(len(lines)) * size * r.st.Body.LineHeight
}

// keepWithNext returns how much of the block after a heading must fit on the
// heading's page: a table's header and first row (or the first lines of a row
// taller than a page), a code block's first lines, or two lines of text.
func (r *renderer) keepWithNext(next ast.Node) float64 {
	lh := r.st.Body.FontSize * r.st.Body.LineHeight
	switch n := next.(type) {
	case nil:
		return 0
	case *east.Table:
		r.startTable(n) // measures columns; the table is measured again when drawn
		need := r.st.Body.ParagraphSpacing + r.tableHeadH
		if r.tableHead != nil {
			if body := r.tableHead.NextSibling(); body != nil {
				pad := r.st.Table.CellPadding
				bodyLines := int((r.pageBottom() - r.st.Page.Margins.Top - r.tableHeadH - 2*pad + 1e-6) / lh)
				_, rows := r.layoutRow(body)
				if rows > bodyLines {
					rows = minSplitLines // too tall for any page: it splits anyway
				}
				need += float64(rows)*lh + 2*pad
			}
		}
		r.setFont(r.baseStyle, r.baseSize)
		return need
	case *ast.FencedCodeBlock:
		return r.st.Body.ParagraphSpacing + r.st.Code.Block.Padding + 2*r.st.Code.FontSize*r.st.Body.LineHeight
	default:
		return 2 * lh
	}
}

func (r *renderer) headingSize(level int) float64 {
	h := r.st.Headings.Sizes
	switch level {
	case 1:
		return h.H1
	case 2:
		return h.H2
	case 3:
		return h.H3
	case 4:
		return h.H4
	case 5:
		return h.H5
	default:
		return h.H6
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
	st := c.style
	if err := st.Validate(); err != nil {
		return nil, fmt.Errorf("md2pdf: %w", err)
	}

	pdf := &gopdf.GoPdf{}
	pdf.Start(gopdf.Config{
		Unit:     gopdf.UnitPT,
		PageSize: gopdf.Rect{W: st.Page.Width, H: st.Page.Height},
	})
	pdf.AddPage()

	fonts, err := c.resolveFonts()
	if err != nil {
		return nil, err
	}
	ascent, err := loadFonts(pdf, fonts)
	if err != nil {
		return nil, err
	}

	r := &renderer{
		st:            st,
		pdf:           pdf,
		source:        mdBytes,
		curX:          st.Page.Margins.Left,
		curY:          st.Page.Margins.Top,
		fontSize:      st.Body.FontSize,
		fontStyle:     string(FontRegular),
		ascent:        ascent,
		page:          1,
		hasBold:       fonts["bold"] != nil,
		hasItalic:     fonts["italic"] != nil,
		hasBoldItalic: fonts["bold-italic"] != nil,
		hasMono:       fonts["mono"] != nil,
		hasFallback:   fonts["fallback"] != nil,
		glyphs:        map[string]map[rune]bool{},
		anchorNames:   map[string]bool{},
		anchorSet:     map[string]bool{},
		footnoteDefs:  map[int]*east.Footnote{},
		fnSeen:        map[int]bool{},
		pageBottoms:   map[int]float64{},
		baseDir:       c.baseDir,
		images:        map[string]*loadedImage{},
		warn:          c.warn,
		warned:        map[string]bool{},
		title:         c.title,
		onDraw:        onDraw,
	}
	now := time.Now
	if c.now != nil {
		now = c.now
	}
	r.date = now().Format("2006-01-02")

	r.setBase("regular", r.st.Body.FontSize)

	md := goldmark.New(
		goldmark.WithExtensions(extension.Table, extension.Footnote),
		goldmark.WithParserOptions(parser.WithAutoHeadingID()),
	)
	doc := md.Parser().Parse(text.NewReader(mdBytes))

	// Collect link targets before drawing, so links to later headings and
	// footnotes can be made clickable.
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := node.(type) {
		case *ast.Heading:
			if id := headingID(n); id != "" {
				r.anchorNames[id] = true
			}
			if n.Level == 1 && r.title == "" {
				r.title = strings.TrimSpace(plainText(r, n))
			}
		case *east.Footnote:
			r.footnoteDefs[n.Index] = n
			r.anchorNames[fmt.Sprintf("fn:%d", n.Index)] = true
			r.anchorNames[fmt.Sprintf("fnref:%d", n.Index)] = true
		}
		return ast.WalkContinue, nil
	})

	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		// Children of code spans are rendered by the CodeSpan case.
		if _, ok := node.Parent().(*ast.CodeSpan); ok {
			if _, ok := node.(*ast.Text); ok {
				return ast.WalkSkipChildren, nil
			}
		}
		// Code blocks, table rows and images render their own content;
		// footnote definitions are drawn at the bottom of the pages that
		// reference them.
		switch node.Kind() {
		case ast.KindFencedCodeBlock, ast.KindCodeBlock, east.KindTableHeader, east.KindTableRow, ast.KindImage:
			if entering {
				r.renderNode(node, entering)
			}
			return ast.WalkSkipChildren, nil
		case east.KindFootnoteList:
			return ast.WalkSkipChildren, nil
		}
		r.renderNode(node, entering)
		return ast.WalkContinue, nil
	})

	// Footnotes of the last page, and any that still did not fit.
	r.flushFootnotes()
	for len(r.fnDeferred) > 0 {
		r.newPage()
		r.flushFootnotes()
	}
	r.flushLink()
	r.drawHeadersFooters()
	return r, nil
}

// autoLinkTarget returns the link target of an autolink.
func autoLinkTarget(n *ast.AutoLink, url string) string {
	if n.AutoLinkType == ast.AutoLinkEmail && !strings.HasPrefix(url, "mailto:") {
		return "mailto:" + url
	}
	return url
}

// loadFonts registers the fonts with the PDF and returns each font's
// ascender as a fraction of the font size.
func loadFonts(pdf *gopdf.GoPdf, fonts map[string][]byte) (map[string]float64, error) {
	ascent := map[string]float64{}
	for _, slot := range fontSlots {
		data := fonts[slot]
		if data == nil {
			continue
		}
		if err := pdf.AddTTFFontData(slot, data); err != nil {
			return nil, fmt.Errorf("md2pdf: loading %s font: %w", slot, err)
		}
		var ttf core.TTFParser
		if err := ttf.ParseFontData(data); err != nil {
			return nil, fmt.Errorf("md2pdf: reading %s font metrics: %w", slot, err)
		}
		ascent[slot] = float64(ttf.TypoAscender()) / float64(ttf.UnitsPerEm())
	}
	return ascent, nil
}

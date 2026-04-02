package md2pdf

import (
	"bytes"
	"fmt"
	"io"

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
	codeBlockPadding   = 8.0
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

type renderer struct {
	pdf        *gopdf.GoPdf
	source     []byte
	curX, curY float64
	maxWidth   float64
	fontSize   float64
	fontStyle  string // "regular", "bold", "italic", "bold-italic", "mono"
	inList     bool
	listDepth  int
	ordered    bool
	itemIndex  int

	hasBold       bool
	hasItalic     bool
	hasBoldItalic bool
	hasMono       bool

	// Table state
	inTable      bool
	tableColW    []float64        // computed column widths
	tableAlign   []east.Alignment // column alignments
	tableCellIdx int              // current cell index within a row
	tableIsHead  bool             // currently rendering header row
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

func (r *renderer) ensureSpace(height float64) {
	if r.curY+height > pageHeight-marginBottom {
		r.pdf.AddPage()
		r.curY = marginTop
	}
}

func (r *renderer) writeWrappedText(text string) {
	words := splitWords(text)
	for _, word := range words {
		ww := r.textWidth(word)
		if r.curX+ww > pageWidth-marginRight && r.curX > marginLeft+1 {
			r.curY += r.lineHeight()
			r.curX = marginLeft
			if r.inList {
				r.curX += listIndent * float64(r.listDepth)
			}
			r.ensureSpace(r.lineHeight())
		}
		r.pdf.SetX(r.curX)
		r.pdf.SetY(r.curY)
		_ = r.pdf.Cell(nil, word)
		r.curX += ww
	}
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
// within the available page width. Each column gets at least its header width,
// then remaining space is distributed proportionally to the widest content.
func (r *renderer) precomputeTableColumns(table *east.Table) []float64 {
	numCols := len(table.Alignments)
	if numCols == 0 {
		return nil
	}
	maxW := make([]float64, numCols)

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
			col++
		}
	}
	r.setFont(prevStyle, prevSize)

	available := pageWidth - marginLeft - marginRight
	total := 0.0
	for _, w := range maxW {
		total += w
	}
	if total <= available {
		// Distribute leftover space proportionally.
		extra := available - total
		for i := range maxW {
			maxW[i] += extra * (maxW[i] / total)
		}
	} else {
		// Shrink proportionally to fit.
		for i := range maxW {
			maxW[i] = maxW[i] / total * available
		}
	}
	return maxW
}

func (r *renderer) renderNode(node ast.Node, entering bool) {
	switch n := node.(type) {
	case *ast.Document:
		// nothing

	case *ast.Heading:
		if entering {
			r.curY += headingSpaceBefore
			r.curX = marginLeft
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
			r.curX = marginLeft
			if r.inList {
				r.curX += listIndent * float64(r.listDepth)
			}
			r.ensureSpace(r.lineHeight())
		} else {
			r.curY += r.lineHeight() + paragraphSpacing
			r.curX = marginLeft
		}

	case *ast.TextBlock:
		if entering {
			r.curX = marginLeft
			if r.inList {
				r.curX += listIndent * float64(r.listDepth)
			}
		} else {
			r.curY += r.lineHeight()
			r.curX = marginLeft
		}

	case *ast.Text:
		if entering {
			seg := n.Segment
			text := string(r.source[seg.Start:seg.Stop])
			r.writeWrappedText(text)
			if n.HardLineBreak() || n.SoftLineBreak() {
				r.curY += r.lineHeight()
				r.curX = marginLeft
				if r.inList {
					r.curX += listIndent * float64(r.listDepth)
				}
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
		if entering {
			if n.Level == 2 {
				r.setFont("bold", r.fontSize)
			} else {
				r.setFont("italic", r.fontSize)
			}
		} else {
			r.setFont("regular", r.fontSize)
		}

	case *ast.Link:
		if entering {
			// render link text in regular style; gopdf doesn't support clickable links easily
		}

	case *ast.AutoLink:
		if entering {
			url := string(n.URL(r.source))
			r.writeWrappedText(url)
		}

	case *ast.List:
		if entering {
			r.listDepth++
			r.inList = true
			r.ordered = n.IsOrdered()
			r.itemIndex = 0
		} else {
			r.listDepth--
			if r.listDepth == 0 {
				r.inList = false
			}
		}

	case *ast.ListItem:
		if entering {
			r.itemIndex++
			indent := marginLeft + listIndent*float64(r.listDepth-1)
			r.curX = indent
			r.ensureSpace(r.lineHeight())
			r.pdf.SetX(r.curX)
			r.pdf.SetY(r.curY)
			if r.ordered {
				_ = r.pdf.Cell(nil, formatOrderedBullet(r.itemIndex))
			} else {
				_ = r.pdf.Cell(nil, "\u2022 ")
			}
			bulletW := r.textWidth("\u2022 ")
			if r.ordered {
				bulletW = r.textWidth(formatOrderedBullet(r.itemIndex))
			}
			r.curX = indent + bulletW
		}

	case *ast.Blockquote:
		if entering {
			r.curX = marginLeft + listIndent
		} else {
			r.curX = marginLeft
		}

	case *ast.FencedCodeBlock:
		if entering {
			r.curY += paragraphSpacing
			r.setFont("mono", codeFontSize)
			// Draw background
			lines := n.Lines()
			totalLines := lines.Len()
			blockH := float64(totalLines)*r.lineHeight() + codeBlockPadding*2
			r.ensureSpace(blockH)
			r.pdf.SetFillColor(240, 240, 240)
			r.pdf.RectFromUpperLeftWithStyle(
				marginLeft, r.curY,
				pageWidth-marginLeft-marginRight, blockH,
				"F",
			)
			r.pdf.SetFillColor(0, 0, 0)

			r.curY += codeBlockPadding
			for i := 0; i < lines.Len(); i++ {
				seg := lines.At(i)
				line := string(r.source[seg.Start:seg.Stop])
				// trim trailing newline
				if len(line) > 0 && line[len(line)-1] == '\n' {
					line = line[:len(line)-1]
				}
				r.curX = marginLeft + codeBlockPadding
				r.ensureSpace(r.lineHeight())
				r.pdf.SetX(r.curX)
				r.pdf.SetY(r.curY)
				_ = r.pdf.Cell(nil, line)
				r.curY += r.lineHeight()
			}
			r.curY += codeBlockPadding + paragraphSpacing
			r.curX = marginLeft
			r.setFont("regular", defaultFontSize)
		}

	case *ast.CodeBlock:
		if entering {
			r.setFont("mono", codeFontSize)
			lines := n.Lines()
			for i := 0; i < lines.Len(); i++ {
				seg := lines.At(i)
				line := string(r.source[seg.Start:seg.Stop])
				if len(line) > 0 && line[len(line)-1] == '\n' {
					line = line[:len(line)-1]
				}
				r.curX = marginLeft + codeBlockPadding
				r.ensureSpace(r.lineHeight())
				r.pdf.SetX(r.curX)
				r.pdf.SetY(r.curY)
				_ = r.pdf.Cell(nil, line)
				r.curY += r.lineHeight()
			}
			r.curX = marginLeft
			r.setFont("regular", defaultFontSize)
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
			r.inTable = true
			r.tableAlign = n.Alignments
			r.tableColW = r.precomputeTableColumns(n)
		} else {
			r.inTable = false
			r.tableColW = nil
			r.tableAlign = nil
			r.curY += paragraphSpacing
			r.curX = marginLeft
		}

	case *east.TableHeader:
		if entering {
			r.tableIsHead = true
			r.tableCellIdx = 0
			r.curX = marginLeft
			r.ensureSpace(r.lineHeight() + tableCellPadding*2)
		} else {
			// Draw header row background and borders.
			rowH := r.lineHeight() + tableCellPadding*2
			rowY := r.curY
			r.pdf.SetFillColor(230, 230, 230)
			r.pdf.RectFromUpperLeftWithStyle(marginLeft, rowY, pageWidth-marginLeft-marginRight, rowH, "F")
			r.pdf.SetFillColor(0, 0, 0)

			// Re-render header text on top of background.
			r.setFont("bold", defaultFontSize)
			x := marginLeft
			col := 0
			for cell := n.FirstChild(); cell != nil; cell = cell.NextSibling() {
				if col >= len(r.tableColW) {
					break
				}
				colW := r.tableColW[col]
				txt := r.collectCellText(cell)
				tw := r.textWidth(txt)
				var textX float64
				align := east.AlignLeft
				if col < len(r.tableAlign) {
					align = r.tableAlign[col]
				}
				switch align {
				case east.AlignCenter:
					textX = x + (colW-tw)/2
				case east.AlignRight:
					textX = x + colW - tableCellPadding - tw
				default:
					textX = x + tableCellPadding
				}
				r.pdf.SetX(textX)
				r.pdf.SetY(rowY + tableCellPadding)
				_ = r.pdf.Cell(nil, txt)
				x += colW
				col++
			}
			r.setFont("regular", defaultFontSize)

			// Draw cell borders for header.
			r.pdf.SetLineWidth(tableBorderWidth)
			r.pdf.SetStrokeColor(180, 180, 180)
			x = marginLeft
			for _, colW := range r.tableColW {
				r.pdf.RectFromUpperLeftWithStyle(x, rowY, colW, rowH, "D")
				x += colW
			}
			r.pdf.SetStrokeColor(0, 0, 0)

			r.curY += rowH
			r.curX = marginLeft
			r.tableIsHead = false
		}

	case *east.TableRow:
		if entering {
			r.tableCellIdx = 0
			r.curX = marginLeft
			r.ensureSpace(r.lineHeight() + tableCellPadding*2)
		} else {
			rowH := r.lineHeight() + tableCellPadding*2
			rowY := r.curY

			// Render body row text.
			r.setFont("regular", defaultFontSize)
			x := marginLeft
			col := 0
			for cell := n.FirstChild(); cell != nil; cell = cell.NextSibling() {
				if col >= len(r.tableColW) {
					break
				}
				colW := r.tableColW[col]
				txt := r.collectCellText(cell)
				tw := r.textWidth(txt)
				var textX float64
				align := east.AlignLeft
				if col < len(r.tableAlign) {
					align = r.tableAlign[col]
				}
				switch align {
				case east.AlignCenter:
					textX = x + (colW-tw)/2
				case east.AlignRight:
					textX = x + colW - tableCellPadding - tw
				default:
					textX = x + tableCellPadding
				}
				r.pdf.SetX(textX)
				r.pdf.SetY(rowY + tableCellPadding)
				_ = r.pdf.Cell(nil, txt)
				x += colW
				col++
			}

			// Draw cell borders.
			r.pdf.SetLineWidth(tableBorderWidth)
			r.pdf.SetStrokeColor(180, 180, 180)
			x = marginLeft
			for _, colW := range r.tableColW {
				r.pdf.RectFromUpperLeftWithStyle(x, rowY, colW, rowH, "D")
				x += colW
			}
			r.pdf.SetStrokeColor(0, 0, 0)

			r.curY += rowH
			r.curX = marginLeft
		}

	case *east.TableCell:
		// Cell content is rendered in the TableHeader/TableRow exit handlers above,
		// so we skip inline rendering here to avoid double-drawing.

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

func formatOrderedBullet(index int) string {
	return string(rune('0'+index)) + ". "
}

// Convert reads Markdown from src and writes PDF to w.
func (c *Converter) Convert(src io.Reader, w io.Writer) error {
	mdBytes, err := io.ReadAll(src)
	if err != nil {
		return err
	}

	pdf := &gopdf.GoPdf{}
	pdf.Start(gopdf.Config{PageSize: *gopdf.PageSizeA4})
	pdf.AddPage()

	if err := c.loadFonts(pdf); err != nil {
		return err
	}

	r := &renderer{
		pdf:           pdf,
		source:        mdBytes,
		curX:          marginLeft,
		curY:          marginTop,
		maxWidth:      pageWidth - marginLeft - marginRight,
		fontSize:      defaultFontSize,
		fontStyle:     "regular",
		hasBold:       c.boldFontPath != "",
		hasItalic:     c.italicFontPath != "",
		hasBoldItalic: c.boldItalicFontPath != "",
		hasMono:       c.monoFontPath != "",
	}

	r.setFont("regular", defaultFontSize)

	md := goldmark.New(goldmark.WithExtensions(extension.Table))
	doc := md.Parser().Parse(text.NewReader(mdBytes))

	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		// Skip children of code spans — handled inline
		if _, ok := node.Parent().(*ast.CodeSpan); ok {
			if _, ok := node.(*ast.Text); ok {
				return ast.WalkSkipChildren, nil
			}
		}
		// Skip children of fenced code blocks — handled in block
		if node.Kind() == ast.KindFencedCodeBlock || node.Kind() == ast.KindCodeBlock {
			if entering {
				r.renderNode(node, entering)
			}
			return ast.WalkSkipChildren, nil
		}
		// Skip children of table header/row — cells are rendered in exit handler
		if node.Kind() == east.KindTableHeader || node.Kind() == east.KindTableRow {
			r.renderNode(node, entering)
			if entering {
				return ast.WalkSkipChildren, nil
			}
			return ast.WalkContinue, nil
		}
		r.renderNode(node, entering)
		return ast.WalkContinue, nil
	})

	return pdf.Write(w)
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

package md2pdf

import (
	"fmt"
	"strconv"
)

// Footnote references are superscript numbers: smaller and raised.
const (
	supScale = 0.65 // size relative to the surrounding text
	supRaise = 0.35 // baseline shift, as a fraction of the surrounding size
)

// footnote is a footnote laid out for the bottom of a page.
type footnote struct {
	index  int
	lines  []textLine
	height float64
}

func (r *renderer) fnLineHeight() float64 { return r.st.Footnotes.FontSize * r.st.Body.LineHeight }

// fnIndent is the space for the footnote number before its text.
func (r *renderer) fnIndent() float64 { return r.st.Footnotes.FontSize * 2 }

// fnSeparator is the space taken by the short rule above a page's footnotes.
func (r *renderer) fnSeparator() float64 { return r.st.Footnotes.FontSize * 1.5 }

// fontState is the font and link state that drawing elsewhere must restore.
type fontState struct {
	style, baseStyle string
	size, baseSize   float64
	link             string
	raise            float64
}

func (r *renderer) saveFont() fontState {
	return fontState{r.fontStyle, r.baseStyle, r.fontSize, r.baseSize, r.link, r.raise}
}

func (r *renderer) restoreFont(s fontState) {
	r.baseStyle, r.baseSize, r.link, r.raise = s.baseStyle, s.baseSize, s.link, s.raise
	r.setFont(s.style, s.size)
}

// layoutFootnote wraps the text of footnote idx for the footnote area.
func (r *renderer) layoutFootnote(idx int) footnote {
	size := r.st.Footnotes.FontSize
	var runs []run
	if def := r.footnoteDefs[idx]; def != nil {
		for c := def.FirstChild(); c != nil; c = c.NextSibling() {
			if len(runs) > 0 {
				runs = append(runs, run{brk: true}) // paragraphs of the note
			}
			runs = r.inlineRuns(c, string(FontRegular), size, runs)
		}
	}
	width := r.st.Page.Width - r.st.Page.Margins.Left - r.st.Page.Margins.Right - r.fnIndent()
	saved := r.saveFont()
	lines := r.layoutWords(r.words(runs), width)
	r.restoreFont(saved)
	return footnote{index: idx, lines: lines, height: float64(len(lines)) * r.fnLineHeight()}
}

// fnCost is the height a footnote adds to the current page's footnote area.
func (r *renderer) fnCost(fn footnote) float64 {
	if len(r.fnPage) == 0 {
		return fn.height + r.fnSeparator()
	}
	return fn.height
}

// reserveFootnote adds fn to the current page's footnote area.
func (r *renderer) reserveFootnote(fn footnote) {
	r.fnReserve += r.fnCost(fn)
	r.fnPage = append(r.fnPage, fn)
}

// placeFootnote puts footnote idx on the current page, whose content must
// still reach needBottom (the bottom of the line or row with the reference).
// If the note does not fit below that, it moves to the next page.
func (r *renderer) placeFootnote(idx int, needBottom float64) {
	if r.fnSeen[idx] || r.footnoteDefs[idx] == nil {
		return
	}
	r.fnSeen[idx] = true
	fn := r.layoutFootnote(idx)
	if r.pageBottom()-r.fnCost(fn) >= needBottom-1e-6 {
		r.reserveFootnote(fn)
	} else {
		r.fnDeferred = append(r.fnDeferred, fn)
	}
}

// footnoteSpace is the height the not yet placed footnotes idxs would add to
// the current page.
func (r *renderer) footnoteSpace(idxs []int) float64 {
	total, first := 0.0, len(r.fnPage) == 0
	seen := map[int]bool{}
	for _, idx := range idxs {
		if r.fnSeen[idx] || seen[idx] || r.footnoteDefs[idx] == nil {
			continue
		}
		seen[idx] = true
		total += r.layoutFootnote(idx).height
		if first {
			total += r.fnSeparator()
			first = false
		}
	}
	return total
}

// flushFootnotes draws the current page's footnotes in the space reserved at
// its bottom, below a short rule, and clears the reservation.
func (r *renderer) flushFootnotes() {
	r.pageBottoms[r.page] = r.pageBottom()
	if len(r.fnPage) == 0 {
		return
	}
	saved := r.saveFont()
	r.inFootnotes = true

	left := r.st.Page.Margins.Left
	contentW := r.st.Page.Width - left - r.st.Page.Margins.Right
	size, lh := r.st.Footnotes.FontSize, r.fnLineHeight()
	y := r.pageBottom()

	sepY := y + r.fnSeparator()/2
	r.pdf.SetLineWidth(0.5)
	r.setStrokeColor(r.st.Rule.Color)
	r.pdf.Line(left, sepY, left+contentW/3, sepY)
	r.pdf.SetStrokeColor(0, 0, 0)
	y += r.fnSeparator()

	r.raise = 0
	r.setBase(string(FontRegular), size)
	for _, fn := range r.fnPage {
		// The number links back to the reference, the reference to here.
		r.setAnchor(fmt.Sprintf("fn:%d", fn.index), y)
		r.link = fmt.Sprintf("#fnref:%d", fn.index)
		r.setFont(string(FontRegular), size)
		r.drawText(left, y, strconv.Itoa(fn.index))
		for i, ln := range fn.lines {
			for _, f := range ln.frags {
				r.setFont(f.style, f.size)
				r.link, r.raise = f.link, f.raise
				r.drawText(left+r.fnIndent()+f.x, y+float64(i)*lh, f.text)
			}
			r.link, r.raise = "", 0
		}
		y += fn.height
	}

	r.inFootnotes = false
	r.fnPage, r.fnReserve = nil, 0
	r.restoreFont(saved)
}

// footnoteRef draws the superscript reference to footnote idx in running
// text and places the footnote on the page.
func (r *renderer) footnoteRef(idx int) {
	text := strconv.Itoa(idx)
	saved := r.saveFont()
	r.setFont(saved.style, saved.size*supScale)
	w := r.textWidth(text)
	if right := r.st.Page.Width - r.st.Page.Margins.Right; r.curX+w > right && r.curX > r.lineStartX()+1 {
		r.newLine()
		r.setFont(saved.style, saved.size*supScale)
	}
	r.placeFootnote(idx, r.curY+r.lineHeight())
	r.setAnchor(fmt.Sprintf("fnref:%d", idx), r.curY)
	r.link, r.raise = fmt.Sprintf("#fn:%d", idx), saved.size*supRaise
	r.drawText(r.curX, r.curY, text)
	r.curX += w
	r.restoreFont(saved)
}

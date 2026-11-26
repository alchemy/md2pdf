package md2pdf

import (
	"fmt"
	"slices"

	"github.com/yuin/goldmark/ast"
	east "github.com/yuin/goldmark/extension/ast"
)

// startTable measures the table and prepares the state used to draw its rows.
func (r *renderer) startTable(table *east.Table) {
	r.tableAlign = table.Alignments
	r.tableLeft = r.blockLeft()
	r.tableHead = nil
	r.tableHeadH = 0
	r.tableFreshTop = -1
	r.tableWords = map[ast.Node][]word{}

	numCols := len(table.Alignments)
	if numCols == 0 {
		r.tableColW = nil
		return
	}
	pad := r.st.Table.CellPadding * 2
	minW := make([]float64, numCols) // longest word in each column
	maxW := make([]float64, numCols) // widest unwrapped line in each column

	for row := table.FirstChild(); row != nil; row = row.NextSibling() {
		style := string(FontRegular)
		if row.Kind() == east.KindTableHeader {
			style = string(r.st.Table.HeaderFont)
			r.tableHead = row
		}
		col := 0
		for cell := row.FirstChild(); cell != nil && col < numCols; cell = cell.NextSibling() {
			words := r.words(r.inlineRuns(cell, style, r.st.Body.FontSize, nil))
			r.tableWords[cell] = words
			lo, hi := measureWords(words)
			minW[col] = max(minW[col], lo+pad)
			maxW[col] = max(maxW[col], hi+pad)
			col++
		}
	}
	r.setFont(string(FontRegular), r.st.Body.FontSize)

	r.tableColW = columnWidths(minW, maxW, r.st.Page.Width-r.tableLeft-r.st.Page.Margins.Right)
	if r.tableHead != nil {
		_, n := r.layoutRow(r.tableHead)
		r.tableHeadH = float64(n)*r.st.Body.FontSize*r.st.Body.LineHeight + pad
	}
}

// columnWidths distributes the available width among columns:
//   - if every column fits unwrapped, the spare width is shared in proportion;
//   - else, if every column can be as wide as its longest word, it is, and the
//     rest is shared in proportion to how much each column would still grow;
//   - else, columns with short words keep them whole, and only the columns
//     with the longest words are narrowed (to a common cap) and break them.
func columnWidths(minW, maxW []float64, avail float64) []float64 {
	n := len(minW)
	w := make([]float64, n)
	var minTotal, maxTotal float64
	for i := range n {
		minTotal += minW[i]
		maxTotal += maxW[i]
	}
	switch {
	case maxTotal <= avail:
		for i := range n {
			w[i] = maxW[i] + (avail-maxTotal)*(maxW[i]/maxTotal)
		}
	case minTotal <= avail:
		grow := maxTotal - minTotal
		for i := range n {
			w[i] = minW[i] + (avail-minTotal)*((maxW[i]-minW[i])/grow)
		}
	default:
		sorted := slices.Clone(minW)
		slices.Sort(sorted)
		capW, used := 0.0, 0.0
		for i, m := range sorted {
			if used+m*float64(n-i) >= avail {
				capW = (avail - used) / float64(n-i)
				break
			}
			used += m
		}
		for i := range n {
			w[i] = min(minW[i], capW)
		}
	}
	return w
}

// minSplitLines is the fewest lines of a split row allowed on either page.
const minSplitLines = 2

// layoutRow wraps each cell of row to its column.
func (r *renderer) layoutRow(row ast.Node) (cells [][]textLine, lines int) {
	pad := r.st.Table.CellPadding
	cells = make([][]textLine, len(r.tableColW))
	lines = 1
	col := 0
	for cell := row.FirstChild(); cell != nil && col < len(cells); cell = cell.NextSibling() {
		cells[col] = r.layoutWords(r.tableWords[cell], r.tableColW[col]-2*pad)
		lines = max(lines, len(cells[col]))
		col++
	}
	return cells, lines
}

// renderTableRow draws a header or body row. Cell text wraps within its
// column. A row that fits on a page is never split: if it does not fit in the
// space left, it moves to the next page (taking the header along when it is
// the first row). Only rows taller than a whole page are split, never leaving
// fewer than minSplitLines lines on a page. The header row is repeated at the
// top of each new page.
func (r *renderer) renderTableRow(row ast.Node, header bool) {
	pad := r.st.Table.CellPadding
	lh := r.st.Body.FontSize * r.st.Body.LineHeight
	top := r.st.Page.Margins.Top
	cells, total := r.layoutRow(row)

	// Lines of a body row that fit on a new page, below the repeated header.
	bodyLines := int((r.pageBottom() - top - r.tableHeadH - 2*pad + 1e-6) / lh)
	pageLines := bodyLines
	if header {
		pageLines = int((r.pageBottom() - top - 2*pad + 1e-6) / lh)
	}

	// Start the header on the page where the first body row will start: with
	// all of that row if it fits on a page, otherwise with its first lines.
	if header && r.curY > top {
		next := minSplitLines
		if body := row.NextSibling(); body != nil {
			if _, n := r.layoutRow(body); n <= bodyLines {
				next = n
			}
		}
		if need := float64(total+next)*lh + 4*pad; r.curY+need > r.pageBottom() {
			r.newPage()
		}
	}

	startY := r.curY
	for first := 0; first < total; {
		n := total - first
		// Leave room for the footnotes this row references.
		notes := r.footnoteSpace(rowFootnotes(cells, first, total))
		fit := int((r.pageBottom() - notes - r.curY - 2*pad + 1e-6) / lh)
		if fit < n {
			// Already at the top of a page (below the header)? Then moving
			// cannot help: split. Otherwise move unless the row is too tall
			// for any page and enough of it fits here.
			atTop := r.curY <= top+1e-6 || r.curY <= r.tableFreshTop+1e-6
			if !atTop && (n <= pageLines || fit < minSplitLines) {
				r.tableNewPage(header)
				continue
			}
			n = max(fit, 1)
			// Don't leave a lone line for the next page.
			if rest := total - first - n; rest < minSplitLines && n > minSplitLines {
				n -= minSplitLines - rest
			}
		}
		for _, idx := range rowFootnotes(cells, first, first+n) {
			r.placeFootnote(idx, r.curY+float64(n)*lh+2*pad)
		}
		r.drawRowSlice(cells, header, first, n, lh)
		first += n
		if first < total {
			r.tableNewPage(header)
		}
	}
	if header && startY <= top+1e-6 {
		r.tableFreshTop = r.curY // body rows here are at the top of a page
	}
	r.curX = r.blockLeft()
	r.setFont(string(FontRegular), r.st.Body.FontSize)
}

// rowFootnotes returns the footnotes referenced in lines [first, last) of a row.
func rowFootnotes(cells [][]textLine, first, last int) []int {
	var idxs []int
	for _, lines := range cells {
		for i := first; i < last && i < len(lines); i++ {
			for _, f := range lines[i].frags {
				if f.footnote > 0 {
					idxs = append(idxs, f.footnote)
				}
			}
		}
	}
	return idxs
}

// tableNewPage continues the table on a new page, repeating the header row
// before body rows.
func (r *renderer) tableNewPage(header bool) {
	r.newPage()
	r.tableFreshTop = r.curY
	if !header && r.tableHead != nil {
		r.renderTableRow(r.tableHead, true)
	}
}

// drawRowSlice draws lines [first, first+n) of every cell as one row box.
func (r *renderer) drawRowSlice(cells [][]textLine, header bool, first, n int, lh float64) {
	pad := r.st.Table.CellPadding
	rowY := r.curY
	rowH := float64(n)*lh + 2*pad
	tableW := r.st.Page.Width - r.tableLeft - r.st.Page.Margins.Right

	if header {
		r.setFillColor(r.st.Table.HeaderBackground)
		r.pdf.RectFromUpperLeftWithStyle(r.tableLeft, rowY, tableW, rowH, "F")
		r.pdf.SetFillColor(0, 0, 0)
	}

	x := r.tableLeft
	for col, lines := range cells {
		colW := r.tableColW[col]
		align := east.AlignLeft
		if col < len(r.tableAlign) {
			align = r.tableAlign[col]
		}
		for i := first; i < first+n && i < len(lines); i++ {
			ln := lines[i]
			lx := x + pad
			switch align {
			case east.AlignCenter:
				lx = x + (colW-ln.width)/2
			case east.AlignRight:
				lx = x + colW - pad - ln.width
			}
			for _, f := range ln.frags {
				lineY := rowY + pad + float64(i-first)*lh
				if f.footnote > 0 {
					r.setAnchor(fmt.Sprintf("fnref:%d", f.footnote), lineY)
				}
				r.setFont(f.style, f.size)
				r.link, r.raise = f.link, f.raise
				r.drawText(lx+f.x, lineY, f.text)
				r.link, r.raise = "", 0
			}
		}
		x += colW
	}

	r.pdf.SetLineWidth(r.st.Table.BorderWidth)
	r.setStrokeColor(r.st.Table.BorderColor)
	x = r.tableLeft
	for _, colW := range r.tableColW {
		r.pdf.RectFromUpperLeftWithStyle(x, rowY, colW, rowH, "D")
		x += colW
	}
	r.pdf.SetStrokeColor(0, 0, 0)

	r.markQuoteContent(rowY, rowY+rowH)
	r.curY += rowH
}

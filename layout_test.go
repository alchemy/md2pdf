package md2pdf

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

// baseline returns the y of the baseline a draw call was rendered on.
func baseline(r *renderer, c drawCall) float64 {
	return c.top + r.ascent[c.slot]*c.size
}

// Inline code used a fixed 10pt size and was top-aligned, so it shrank and
// floated above the baseline in headings. It now scales with the text around
// it and shares its baseline.
func TestInlineCodeScalesAndSharesBaseline(t *testing.T) {
	scale := ds.Code.InlineScale
	tests := []struct {
		name, md string
		size     float64 // size of the surrounding text
	}{
		{"paragraph", "before `code` after\n", ds.Body.FontSize},
		{"heading", "# before `code` after\n", ds.Headings.Sizes.H1},
		{"table cell", "| h |\n|---|\n| before `code` after |\n", ds.Body.FontSize},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, calls := renderForTest(t, tt.md)
			code, text := findCall(t, calls, "code"), findCall(t, calls, "before")
			if code.style != "mono" {
				t.Errorf("code style = %q, want mono", code.style)
			}
			if want := tt.size * scale; math.Abs(code.size-want) > 1e-9 {
				t.Errorf("code size = %v, want %v (%v × %v)", code.size, want, tt.size, scale)
			}
			if text.size != tt.size {
				t.Errorf("text size = %v, want %v", text.size, tt.size)
			}
			if d := baseline(r, code) - baseline(r, text); math.Abs(d) > 0.01 {
				t.Errorf("code baseline is %.2fpt off the text baseline", d)
			}
		})
	}
}

// Table cells used to be flattened to plain text, dropping emphasis and code.
func TestTableCellKeepsInlineFormatting(t *testing.T) {
	_, calls := renderForTest(t, "| h |\n|---|\n| plain **strong** *slanted* `mono` |\n")
	for word, style := range map[string]string{
		"plain": "regular", "strong": "bold", "slanted": "italic", "mono": "mono",
	} {
		if got := findCall(t, calls, word).style; got != style {
			t.Errorf("%q style = %q, want %q", word, got, style)
		}
	}
	if h := findCall(t, calls, "h"); h.style != string(ds.Table.HeaderFont) {
		t.Errorf("header style = %q, want %q", h.style, ds.Table.HeaderFont)
	}
}

// <br> forces a line break in table cells and paragraphs (it was dropped,
// gluing the text on both sides together).
func TestBrIsLineBreak(t *testing.T) {
	for name, md := range map[string]string{
		"table cell": "| h |\n|---|\n| one<br>two<br/>three<br />four |\n",
		"paragraph":  "one<br>two<br/>three<br />four\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, calls := renderForTest(t, md)
			ys := map[float64]bool{}
			for _, w := range []string{"one", "two", "three", "four"} {
				ys[findCall(t, calls, w).y] = true
			}
			if len(ys) != 4 {
				t.Errorf("expected 4 separate lines, got %d", len(ys))
			}
		})
	}
}

// Short columns used to be squeezed so narrow that words broke mid-word
// ("/inst allati on", "Cod e") whenever another column held long content.
func TestShortColumnsKeepWordsWhole(t *testing.T) {
	long := strings.Repeat("a long description of the parameter ", 12)
	md := "| Code | Used by | Effect |\n|---|---|---|\n" +
		"| 0 | Deploy, UpdateDeployment | " + long + "|\n" +
		"| -1 | RegisterWcf | `HKLM\\SOFTWARE\\Microarea\\Mago4\\E51B08A3` |\n"

	_, calls := renderForTest(t, md)

	assertInsidePage(t, calls, defaultFontSize*lineSpacing)
	for _, w := range []string{"Code", "UpdateDeployment", "RegisterWcf"} {
		findCall(t, calls, w) // fails if the word was broken
	}
}

// When even the longest words don't fit side by side, only the columns with
// the longest words are narrowed, and long paths break after separators.
func TestUnbreakableContentBreaksAtSeparators(t *testing.T) {
	path := `C:\Program Files\Microarea\Mago4\Apps\ClickOnceDeployer\ClickOnceDeployer.exe`
	path = strings.ReplaceAll(path, " ", "_")
	md := "| Name | Path | Other |\n|---|---|---|\n| short | `" + path + "` | `" + path + "` |\n"

	_, calls := renderForTest(t, md)

	assertInsidePage(t, calls, defaultFontSize*lineSpacing)
	findCall(t, calls, "short")
	var pieces []string
	for _, c := range calls {
		if c.style == "mono" && c.x < pageWidth/2 { // first path column
			pieces = append(pieces, c.text)
		}
	}
	if len(pieces) < 2 {
		t.Fatalf("expected the path to wrap, got %q", pieces)
	}
	if got := strings.Join(pieces, ""); got != path {
		t.Errorf("path altered: %q", got)
	}
	for _, p := range pieces[:len(pieces)-1] {
		if !strings.ContainsAny(p[len(p)-1:], `\/._`) {
			t.Errorf("path broken mid-name after %q", p)
		}
	}
}

func TestColumnWidths(t *testing.T) {
	sum := func(w []float64) float64 {
		s := 0.0
		for _, x := range w {
			s += x
		}
		return s
	}
	tests := []struct {
		name       string
		minW, maxW []float64
		avail      float64
		check      func(t *testing.T, w []float64)
	}{
		{"everything fits", []float64{10, 20}, []float64{50, 150}, 400, func(t *testing.T, w []float64) {
			if w[0] != 100 || w[1] != 300 {
				t.Errorf("got %v, want proportional [100 300]", w)
			}
		}},
		{"words fit", []float64{40, 60, 50}, []float64{40, 1000, 60}, 300, func(t *testing.T, w []float64) {
			if w[0] != 40 || w[2] < 50 || w[1] < 60 {
				t.Errorf("got %v: columns narrower than their longest word", w)
			}
		}},
		{"words do not fit", []float64{40, 400, 300}, []float64{40, 2000, 900}, 400, func(t *testing.T, w []float64) {
			if w[0] != 40 {
				t.Errorf("short column = %v, want its full word width 40", w[0])
			}
			if w[1] != w[2] {
				t.Errorf("long columns %v and %v should share the cap equally", w[1], w[2])
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := columnWidths(tt.minW, tt.maxW, tt.avail)
			if math.Abs(sum(w)-tt.avail) > 1e-9 {
				t.Errorf("widths %v sum to %v, want %v", w, sum(w), tt.avail)
			}
			tt.check(t, w)
		})
	}
}

// A row taller than a page used to run off the bottom. It now continues on
// the next pages, with the header repeated and no lone line left behind.
func TestTallRowSplitsAcrossPages(t *testing.T) {
	var cell strings.Builder
	for i := 0; i < 120; i++ {
		fmt.Fprintf(&cell, "row%03d<br>", i)
	}
	md := "| Head | Body |\n|---|---|\n| x | " + cell.String() + " |\n"

	r, calls := renderForTest(t, md)

	assertInsidePage(t, calls, defaultFontSize*lineSpacing)
	if r.page < 2 {
		t.Fatalf("expected the row to span pages, got %d", r.page)
	}
	seen := drawnWords(calls)
	for i := 0; i < 120; i++ {
		if w := fmt.Sprintf("row%03d", i); !seen[w] {
			t.Errorf("%s never drawn", w)
		}
	}
	headsPerPage := map[int]int{}
	linesPerPage := map[int]int{}
	for _, c := range calls {
		if c.text == "Head" {
			headsPerPage[c.page]++
		}
		if strings.HasPrefix(c.text, "row") {
			linesPerPage[c.page]++
		}
	}
	for p := 1; p <= r.page; p++ {
		if headsPerPage[p] != 1 {
			t.Errorf("page %d has %d header rows, want 1", p, headsPerPage[p])
		}
		if linesPerPage[p] < minSplitLines {
			t.Errorf("page %d has only %d line(s) of the split row", p, linesPerPage[p])
		}
	}
}

// A short first row must not be split from its header or left on the
// previous page without it: header and row move to the next page together.
func TestHeaderStaysWithShortFirstRow(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 40; i++ { // fill the first page so the table does not fit
		fmt.Fprintf(&b, "filler %d\\\n", i)
	}
	b.WriteString("\n| Head |\n|---|\n| one<br>two<br>three<br>four |\n")

	_, calls := renderForTest(t, b.String())

	head, one, four := findCall(t, calls, "Head"), findCall(t, calls, "one"), findCall(t, calls, "four")
	if head.page != one.page || one.page != four.page {
		t.Errorf("header on page %d, row lines on pages %d..%d; want all on one page",
			head.page, one.page, four.page)
	}
	if head.page != 2 {
		t.Errorf("expected the table to move to page 2 (it does not fit on page 1), got %d", head.page)
	}
	heads := 0
	for _, c := range calls {
		if c.text == "Head" {
			heads++
		}
	}
	if heads != 1 {
		t.Errorf("header drawn %d times, want once", heads)
	}
}

// A column sized exactly to its longest word must keep that word whole.
// Floating-point error (width + padding - padding) used to make such words
// measure a hair too wide, breaking them ("Cod e", "manifest ?").
func TestColumnSizedToWordKeepsItWhole(t *testing.T) {
	long := "`" + strings.Repeat("x", 120) + "`"
	// With the bundled test font these words hit the rounding error.
	for _, w := range []string{"Value", "Effect", "Used", "Width", "Host", "Path", "Role"} {
		md := "| " + w + " | B | C |\n|---|---|---|\n| a | " + long + " | " + long + " |\n"
		_, calls := renderForTest(t, md)
		findCall(t, calls, w)
	}
}

// A row that overflows the page by a single line must not leave that line
// alone on the next page.
func TestSplitRowLeavesNoLoneLine(t *testing.T) {
	rowOf := func(n int) string {
		var b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "row%03d<br>", i)
		}
		return "| Head |\n|---|\n| " + b.String() + " |\n"
	}
	linesOn := func(calls []drawCall, page int) int {
		n := 0
		for _, c := range calls {
			if c.page == page && strings.HasPrefix(c.text, "row") {
				n++
			}
		}
		return n
	}

	// How many lines of a long row fit on the first page?
	_, calls := renderForTest(t, rowOf(200))
	capacity := linesOn(calls, 1)

	_, calls = renderForTest(t, rowOf(capacity+1))
	if got := linesOn(calls, 2); got < minSplitLines {
		t.Errorf("row of %d lines left %d line(s) on page 2, want at least %d", capacity+1, got, minSplitLines)
	}
	if got := linesOn(calls, 1) + linesOn(calls, 2); got != capacity+1 {
		t.Errorf("drew %d lines, want %d", got, capacity+1)
	}
}

// fill returns n hard-broken lines of filler text.
func fill(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "filler %d\\\n", i)
	}
	return b.String() + "\n"
}

// pagesOf returns the set of pages on which words with the given prefix were drawn.
func pagesOf(calls []drawCall, prefix string) map[int]bool {
	pages := map[int]bool{}
	for _, c := range calls {
		if strings.HasPrefix(strings.TrimSpace(c.text), prefix) {
			pages[c.page] = true
		}
	}
	return pages
}

// A row that fits on a page must not be split: splitting left a slice on the
// next page with empty cells, which read as missing content.
func TestRowThatFitsAPageIsNotSplit(t *testing.T) {
	var cell strings.Builder
	for i := 0; i < 20; i++ {
		fmt.Fprintf(&cell, "line%02d<br>", i)
	}
	md := fill(30) + "| Action | What it does | New? |\n|---|---|---|\n| `Deploy` | " + cell.String() + " | **Yes** |\n"

	_, calls := renderForTest(t, md)

	rowPages := pagesOf(calls, "line")
	if len(rowPages) != 1 {
		t.Fatalf("20-line row drawn across pages %v", rowPages)
	}
	var page int
	for p := range rowPages {
		page = p
	}
	for _, w := range []string{"Deploy", "Yes", "Action"} {
		if c := findCall(t, calls, w); c.page != page {
			t.Errorf("%q on page %d, row on page %d", w, c.page, page)
		}
	}
	if n := len(pagesOf(calls, "Action")); n != 1 {
		t.Errorf("header drawn on %d pages, want 1", n)
	}
}

// A heading must not be left at the bottom of a page while its table moves on.
func TestHeadingKeptWithTable(t *testing.T) {
	var cell strings.Builder
	for i := 0; i < 20; i++ {
		fmt.Fprintf(&cell, "line%02d<br>", i)
	}
	md := fill(28) + "## Actions\n\n| Action | What |\n|---|---|\n| x | " + cell.String() + " |\n"

	_, calls := renderForTest(t, md)

	heading, head := findCall(t, calls, "Actions"), findCall(t, calls, "Action")
	if heading.page != head.page {
		t.Errorf("heading on page %d, its table on page %d", heading.page, head.page)
	}
}

// A heading that wraps onto several lines must not be split across pages,
// and must keep at least the start of the following paragraph.
func TestHeadingKeptTogetherWithNextText(t *testing.T) {
	long := "## " + strings.Repeat("wrapping heading words ", 6) + "end\n\nbody text follows\n"
	for lines := 36; lines <= 44; lines++ { // move the heading across the page end
		_, calls := renderForTest(t, fill(lines)+long)
		if pages := pagesOf(calls, "wrapping"); len(pages) != 1 {
			t.Errorf("filler %d: heading split across pages %v", lines, pages)
		}
		if h, b := findCall(t, calls, "end"), findCall(t, calls, "body"); h.page != b.page {
			t.Errorf("filler %d: heading on page %d, following text on page %d", lines, h.page, b.page)
		}
	}
}

package md2pdf

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// testFont is bundled so layout measurements are identical on every machine.
const testFont = "testdata/fonts/LiberationSans-Regular.ttf"

const eps = 0.5 // tolerance in points for float layout comparisons

// Layout values of the default style, used by tests that render with it.
var (
	ds               = DefaultStyle()
	pageWidth        = ds.Page.Width
	pageHeight       = ds.Page.Height
	marginTop        = ds.Page.Margins.Top
	marginRight      = ds.Page.Margins.Right
	marginBottom     = ds.Page.Margins.Bottom
	marginLeft       = ds.Page.Margins.Left
	defaultFontSize  = ds.Body.FontSize
	lineSpacing      = ds.Body.LineHeight
	codeFontSize     = ds.Code.FontSize
	listIndent       = ds.List.Indent
	blockquoteIndent = ds.Blockquote.Indent
)

func renderForTest(t *testing.T, md string) (*renderer, []drawCall) {
	t.Helper()
	var calls []drawCall
	r, err := New(WithRegularFont(testFont)).render([]byte(md), func(d drawCall) {
		calls = append(calls, d)
	})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	return r, calls
}

// assertInsidePage fails for any text drawn outside the printable area.
// lineH is the line height of the text being checked.
func assertInsidePage(t *testing.T, calls []drawCall, lineH float64) {
	t.Helper()
	for _, c := range calls {
		if c.y+lineH > pageHeight-marginBottom+eps {
			t.Errorf("%q on page %d at y=%.1f extends below bottom margin %.1f",
				c.text, c.page, c.y, pageHeight-marginBottom)
		}
		if c.x+c.width > pageWidth-marginRight+eps {
			t.Errorf("%q on page %d ends at x=%.1f, past right margin %.1f",
				c.text, c.page, c.x+c.width, pageWidth-marginRight)
		}
	}
}

// drawnWords returns the set of whitespace-separated words that were drawn.
func drawnWords(calls []drawCall) map[string]bool {
	seen := map[string]bool{}
	for _, c := range calls {
		for _, w := range strings.Fields(c.text) {
			seen[w] = true
		}
	}
	return seen
}

func concatText(calls []drawCall) string {
	var b strings.Builder
	for _, c := range calls {
		b.WriteString(c.text)
	}
	return b.String()
}

func TestConvertProducesPDF(t *testing.T) {
	var out bytes.Buffer
	err := New(WithRegularFont(testFont)).Convert(strings.NewReader("# Hi\n\nHello *world*.\n"), &out)
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	if !bytes.HasPrefix(out.Bytes(), []byte("%PDF-")) {
		t.Fatalf("output is not a PDF: %q", out.Bytes()[:min(16, out.Len())])
	}
}

// Issue #1: lines after a line break were never checked against the bottom
// margin, so long paragraphs ran off the page and were lost.
func TestLongParagraphPaginates(t *testing.T) {
	const n = 200
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "line%03d of a paragraph\\\n", i) // trailing "\" = hard break
	}

	r, calls := renderForTest(t, b.String())

	assertInsidePage(t, calls, defaultFontSize*lineSpacing)
	seen := drawnWords(calls)
	for i := 0; i < n; i++ {
		if w := fmt.Sprintf("line%03d", i); !seen[w] {
			t.Errorf("%s was never drawn", w)
		}
	}
	if r.page < 3 {
		t.Errorf("expected at least 3 pages for %d lines, got %d", n, r.page)
	}
	if got := r.pdf.GetNumberOfPages(); got != r.page {
		t.Errorf("renderer counted %d pages, PDF has %d", r.page, got)
	}
}

// Issue #1 (semantics): a soft line break is a space, not a new line, so a
// hard-wrapped paragraph reflows to the page width.
func TestSoftBreaksRenderAsSpaces(t *testing.T) {
	const n = 80
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "w%02d short\n", i)
	}

	_, calls := renderForTest(t, b.String())

	assertInsidePage(t, calls, defaultFontSize*lineSpacing)
	seen := drawnWords(calls)
	for i := 0; i < n; i++ {
		if w := fmt.Sprintf("w%02d", i); !seen[w] {
			t.Errorf("%s was never drawn", w)
		}
	}
	lines := map[[2]float64]bool{}
	for _, c := range calls {
		lines[[2]float64{float64(c.page), c.y}] = true
	}
	if len(lines) >= n/2 {
		t.Errorf("soft-wrapped paragraph of %d source lines took %d rendered lines; expected it to reflow", n, len(lines))
	}
	// Words from consecutive source lines must not be glued together.
	if strings.Contains(concatText(calls), "shortw") {
		t.Errorf("soft break was dropped instead of rendered as a space")
	}
}

// Issue #2: a word wider than the page is broken instead of overflowing.
func TestLongWordBreaks(t *testing.T) {
	word := strings.Repeat("abcdefghij", 30)

	_, calls := renderForTest(t, "before "+word+" after\n")

	assertInsidePage(t, calls, defaultFontSize*lineSpacing)
	if got := strings.Join(strings.Fields(concatText(calls)), ""); got != "before"+word+"after" {
		t.Errorf("text was altered by breaking:\n got %q", got)
	}
}

// Issue #2: long code lines wrap within the block instead of overflowing.
func TestLongCodeLineWraps(t *testing.T) {
	line := "x = some_function_call(argument_one, argument_two, argument_three, argument_four, argument_five, END)"
	long := strings.Repeat("y", 200)

	_, calls := renderForTest(t, "```\n"+line+"\n"+long+"\n```\n")

	assertInsidePage(t, calls, codeFontSize*lineSpacing)
	if len(calls) < 3 {
		t.Errorf("expected wrapped code lines, got %d draw calls", len(calls))
	}
	got := strings.ReplaceAll(concatText(calls), " ", "")
	want := strings.ReplaceAll(line+long, " ", "")
	if got != want {
		t.Errorf("code content altered by wrapping:\n got %q\nwant %q", got, want)
	}
}

// Issue #2: code blocks taller than a page continue on following pages.
func TestLongCodeBlockPaginates(t *testing.T) {
	const n = 200
	var b strings.Builder
	b.WriteString("```\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "code%03d\n", i)
	}
	b.WriteString("```\n")

	r, calls := renderForTest(t, b.String())

	assertInsidePage(t, calls, codeFontSize*lineSpacing)
	seen := drawnWords(calls)
	for i := 0; i < n; i++ {
		if w := fmt.Sprintf("code%03d", i); !seen[w] {
			t.Errorf("%s was never drawn", w)
		}
	}
	if r.page < 2 {
		t.Errorf("expected code block to span pages, got %d page(s)", r.page)
	}
}

// Issue #2: table cell text wraps inside its column instead of overflowing.
func TestTableCellWraps(t *testing.T) {
	long := "this is a very long table cell that keeps going and going well past the width of the page END"
	md := "| a | b |\n|---|---|\n| short | " + long + " |\n| next | row |\n"

	_, calls := renderForTest(t, md)

	assertInsidePage(t, calls, defaultFontSize*lineSpacing)
	seen := drawnWords(calls)
	for _, w := range append(strings.Fields(long), "short") {
		if !seen[w] {
			t.Errorf("cell word %q was never drawn whole", w)
		}
	}

	// The wrapped cell must push the next row down below all its lines.
	var lastLongY, nextY float64
	for _, c := range calls {
		if strings.Contains(c.text, "END") {
			lastLongY = c.y
		}
		if c.text == "next" {
			nextY = c.y
		}
	}
	if nextY <= lastLongY {
		t.Errorf("next row (y=%.1f) overlaps wrapped cell (last line y=%.1f)", nextY, lastLongY)
	}
}

var bulletRe = regexp.MustCompile(`^(\d+[.)]|\x{2022}) $`)

func bullets(calls []drawCall) []string {
	var out []string
	for _, c := range calls {
		if bulletRe.MatchString(c.text) {
			out = append(out, strings.TrimSpace(c.text))
		}
	}
	return out
}

// Issue #3: ordered list numbers were computed as '0'+index, so items past 9
// came out as ":", ";", "<"; the list's start number was ignored.
func TestOrderedListNumbering(t *testing.T) {
	tests := []struct {
		name string
		md   string
		want []string
	}{
		{
			name: "past nine",
			md:   "1. a\n2. b\n3. c\n4. d\n5. e\n6. f\n7. g\n8. h\n9. i\n10. j\n11. k\n12. l\n",
			want: []string{"1.", "2.", "3.", "4.", "5.", "6.", "7.", "8.", "9.", "10.", "11.", "12."},
		},
		{
			name: "custom start",
			md:   "7. a\n8. b\n9. c\n",
			want: []string{"7.", "8.", "9."},
		},
		{
			name: "paren marker",
			md:   "1) a\n2) b\n",
			want: []string{"1)", "2)"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, calls := renderForTest(t, tt.md)
			if got := bullets(calls); !equal(got, tt.want) {
				t.Errorf("bullets = %q, want %q", got, tt.want)
			}
		})
	}
}

// Issue #3: a nested list overwrote the outer list's type and counter.
func TestNestedListRestoresOuterState(t *testing.T) {
	md := "1. outerA\n   - innerX\n   - innerY\n2. outerB\n   1. deep1\n   2. deep2\n3. outerC\n"

	_, calls := renderForTest(t, md)

	want := []string{"1.", "•", "•", "2.", "1.", "2.", "3."}
	if got := bullets(calls); !equal(got, want) {
		t.Errorf("bullets = %q, want %q", got, want)
	}

	// Nested bullets are indented one level deeper than outer ones.
	var outerX, innerX float64
	for _, c := range calls {
		switch strings.TrimSpace(c.text) {
		case "1.":
			if outerX == 0 {
				outerX = c.x
			}
		case "•":
			innerX = c.x
		}
	}
	if innerX-outerX < listIndent-eps {
		t.Errorf("nested bullet x=%.1f not indented relative to outer x=%.1f", innerX, outerX)
	}
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// findCall returns the first draw call whose trimmed text equals s.
func findCall(t *testing.T, calls []drawCall, s string) drawCall {
	t.Helper()
	for _, c := range calls {
		if strings.TrimSpace(c.text) == s {
			return c
		}
	}
	t.Fatalf("%q was never drawn", s)
	return drawCall{}
}

// Ending an emphasis span used to reset the font to regular, dropping the
// enclosing style (a heading's bold, or the outer half of ***x***).
func TestEmphasisRestoresEnclosingStyle(t *testing.T) {
	tests := []struct {
		name string
		md   string
		want map[string]string // word -> logical style
	}{
		{
			name: "bold inside heading",
			md:   "# head **strong** tail\n",
			want: map[string]string{"head": "bold", "strong": "bold", "tail": "bold"},
		},
		{
			name: "italic inside heading",
			md:   "# head *slanted* tail\n",
			want: map[string]string{"slanted": "bold-italic", "tail": "bold"},
		},
		{
			name: "nested in paragraph",
			md:   "a **b *c* d** e\n",
			want: map[string]string{"a": "regular", "b": "bold", "c": "bold-italic", "d": "bold", "e": "regular"},
		},
		{
			name: "triple asterisk",
			md:   "x ***both*** y\n",
			want: map[string]string{"x": "regular", "both": "bold-italic", "y": "regular"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, calls := renderForTest(t, tt.md)
			for word, style := range tt.want {
				if got := findCall(t, calls, word).style; got != style {
					t.Errorf("%q style = %q, want %q", word, got, style)
				}
			}
		})
	}
}

// Blockquotes used to have no indent: the paragraph inside reset x to the margin.
func TestBlockquoteIndented(t *testing.T) {
	long := strings.Repeat("quoted words wrap ", 30)
	md := "before\n\n> " + long + "\n>\n> > deep\n>\n> - item\n\nafter\n"

	_, calls := renderForTest(t, md)

	assertInsidePage(t, calls, defaultFontSize*lineSpacing)
	base := findCall(t, calls, "before").x
	if x := findCall(t, calls, "after").x; x != base {
		t.Errorf("text after quote at x=%.1f, want margin %.1f", x, base)
	}
	if x := findCall(t, calls, "deep").x; x < base+2*blockquoteIndent-eps {
		t.Errorf("nested quote at x=%.1f, want ≥ %.1f", x, base+2*blockquoteIndent)
	}
	if x := findCall(t, calls, "•").x; x < base+blockquoteIndent-eps {
		t.Errorf("list bullet in quote at x=%.1f, want ≥ %.1f", x, base+blockquoteIndent)
	}

	// Every line of the wrapped quote paragraph, not just the first, is indented.
	lineStarts := map[float64]float64{} // y -> leftmost x
	for _, c := range calls {
		if strings.TrimSpace(c.text) == "quoted" || strings.TrimSpace(c.text) == "words" || strings.TrimSpace(c.text) == "wrap" {
			if x, ok := lineStarts[c.y]; !ok || c.x < x {
				lineStarts[c.y] = c.x
			}
		}
	}
	if len(lineStarts) < 2 {
		t.Fatalf("expected the quote to wrap, got %d line(s)", len(lineStarts))
	}
	for y, x := range lineStarts {
		if x < base+blockquoteIndent-eps {
			t.Errorf("quote line at y=%.1f starts at x=%.1f, want ≥ %.1f", y, x, base+blockquoteIndent)
		}
	}
}

// Blockquotes get a vertical bar spanning their content, one per nesting level.
func TestBlockquoteBar(t *testing.T) {
	r, calls := renderForTest(t, "before\n\n> first line\n>\n> > deep\n>\n> last line\n\nafter\n")

	if len(r.quoteBars) != 2 {
		t.Fatalf("got %d bars, want 2 (outer + nested): %+v", len(r.quoteBars), r.quoteBars)
	}
	inner, outer := r.quoteBars[0], r.quoteBars[1] // inner quote closes first
	first, last := findCall(t, calls, "first"), findCall(t, calls, "last")
	if outer.y1 > first.y+eps || outer.y2 < last.y+defaultFontSize-eps {
		t.Errorf("outer bar y=%.1f..%.1f does not span quote text y=%.1f..%.1f", outer.y1, outer.y2, first.y, last.y)
	}
	if after := findCall(t, calls, "after"); outer.y2 > after.y {
		t.Errorf("outer bar ends at y=%.1f, overlapping following text at y=%.1f", outer.y2, after.y)
	}
	if inner.x <= outer.x {
		t.Errorf("nested bar x=%.1f should be right of outer bar x=%.1f", inner.x, outer.x)
	}
	if deep := findCall(t, calls, "deep"); inner.x >= deep.x {
		t.Errorf("nested bar x=%.1f should be left of its text x=%.1f", inner.x, deep.x)
	}
}

// A quote crossing a page break gets a bar segment on each page it covers.
func TestBlockquoteBarSpansPages(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 120; i++ {
		fmt.Fprintf(&b, "> q%03d\\\n", i)
	}

	r, _ := renderForTest(t, b.String())

	if r.page < 2 {
		t.Fatalf("expected quote to span pages, got %d", r.page)
	}
	if len(r.quoteBars) != r.page {
		t.Fatalf("got %d bar segments for %d pages", len(r.quoteBars), r.page)
	}
	for i, bar := range r.quoteBars {
		if bar.page != i+1 {
			t.Errorf("segment %d on page %d, want %d", i, bar.page, i+1)
		}
		if bar.y1 < marginTop-eps || bar.y2 > pageHeight-marginBottom+eps {
			t.Errorf("segment %d y=%.1f..%.1f outside printable area", i, bar.y1, bar.y2)
		}
	}
	if got := r.pdf.GetNumberOfPages(); got != r.page {
		t.Errorf("drawing earlier bars changed page count: PDF has %d, renderer %d", got, r.page)
	}
}

// Tables inside a blockquote are indented with it and still fit the page.
func TestTableInBlockquote(t *testing.T) {
	long := strings.Repeat("wide cell text ", 20)
	_, calls := renderForTest(t, "> | a | b |\n> |---|---|\n> | x | "+long+"|\n")

	assertInsidePage(t, calls, defaultFontSize*lineSpacing)
	if x := findCall(t, calls, "a").x; x < marginLeft+blockquoteIndent-eps {
		t.Errorf("table cell in quote at x=%.1f, want ≥ %.1f", x, marginLeft+blockquoteIndent)
	}
}

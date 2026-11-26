package md2pdf

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// writePNG writes a w×h PNG into dir; deep selects 16 bits per channel.
func writePNG(t *testing.T, dir, name string, w, h int, deep bool) {
	t.Helper()
	var img image.Image
	if deep {
		m := image.NewRGBA64(image.Rect(0, 0, w, h))
		for x := 0; x < w; x++ {
			m.Set(x, 0, color.RGBA64{0xffff, 0x1234, 0, 0xffff})
		}
		img = m
	} else {
		m := image.NewNRGBA(image.Rect(0, 0, w, h))
		m.Set(0, 0, color.NRGBA{255, 0, 0, 128})
		img = m
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

type mediaResult struct {
	r        *renderer
	calls    []drawCall
	images   []drawCall
	warnings []string
	pdf      string
}

// renderMedia renders md with images resolved in dir and returns the draw
// calls, warnings and the written PDF.
func renderMedia(t *testing.T, dir, md string, opts ...Option) mediaResult {
	t.Helper()
	var res mediaResult
	opts = append([]Option{WithBaseDir(dir), WithWarnings(func(s string) { res.warnings = append(res.warnings, s) })}, opts...)
	r, err := New(opts...).render([]byte(md), func(d drawCall) {
		if d.slot == "image" {
			res.images = append(res.images, d)
		} else {
			res.calls = append(res.calls, d)
		}
	})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	var buf bytes.Buffer
	if err := r.pdf.Write(&buf); err != nil {
		t.Fatalf("write: %v", err)
	}
	res.r, res.pdf = r, buf.String()
	return res
}

var (
	uriRe  = regexp.MustCompile(`/Subtype /Link /Rect \[[^\]]*\][^>]*?/URI \((.*?)\)`)
	destRe = regexp.MustCompile(`/Subtype /Link /Rect \[[^\]]*\][^>]*?/Dest \[(\d+) 0 R`)
	pageRe = regexp.MustCompile(`(\d+) 0 obj\s*<<\s*/Type /Page\b`)
)

// links returns the external URIs and the page numbers internal links lead to.
func (m mediaResult) links() (uris []string, destPages []int) {
	for _, s := range uriRe.FindAllStringSubmatch(m.pdf, -1) {
		uris = append(uris, s[1])
	}
	pageNum := map[string]int{}
	for i, s := range pageRe.FindAllStringSubmatch(m.pdf, -1) {
		pageNum[s[1]] = i + 1
	}
	for _, s := range destRe.FindAllStringSubmatch(m.pdf, -1) {
		destPages = append(destPages, pageNum[s[1]])
	}
	return uris, destPages
}

func contentWidth() float64 { return pageWidth - marginLeft - marginRight }

// --- Images

func TestImageNaturalSizeAndCentered(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, dir, "a.png", 200, 100, false)
	m := renderMedia(t, dir, "![alt](a.png)\n")
	if len(m.images) != 1 {
		t.Fatalf("drew %d images", len(m.images))
	}
	img := m.images[0]
	if img.width != 150 || img.size != 75 {
		t.Errorf("size %vx%v pt, want 150x75 (200x100 px at 96 DPI)", img.width, img.size)
	}
	if want := marginLeft + (contentWidth()-150)/2; math.Abs(img.x-want) > 0.01 {
		t.Errorf("x = %v, want centered at %v", img.x, want)
	}
	if len(m.warnings) > 0 {
		t.Errorf("warnings: %v", m.warnings)
	}
}

func TestLargeImageScaledToFit(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, dir, "wide.png", 3000, 600, false)
	writePNG(t, dir, "tall.png", 400, 4000, false)
	m := renderMedia(t, dir, "![w](wide.png)\n\n![t](tall.png)\n")
	if len(m.images) != 2 {
		t.Fatalf("drew %d images", len(m.images))
	}
	wide, tall := m.images[0], m.images[1]
	if math.Abs(wide.width-contentWidth()) > 0.01 || math.Abs(wide.width/wide.size-5) > 1e-6 {
		t.Errorf("wide image %vx%v: want full text width and aspect 5:1", wide.width, wide.size)
	}
	contentH := pageHeight - marginTop - marginBottom
	if tall.size > contentH+0.01 || math.Abs(tall.size/tall.width-10) > 1e-6 {
		t.Errorf("tall image %vx%v: want at most the page height (%v) and aspect 1:10", tall.width, tall.size, contentH)
	}
	for _, img := range m.images {
		if img.y < marginTop-eps || img.y+img.size > pageHeight-marginBottom+eps {
			t.Errorf("image on page %d spans y=%.1f..%.1f, outside the page", img.page, img.y, img.y+img.size)
		}
	}
}

func TestImageAlignment(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, dir, "a.png", 200, 100, false)
	for align, want := range map[string]float64{
		"left":  marginLeft,
		"right": pageWidth - marginRight - 150,
	} {
		st := DefaultStyle()
		st.Image.Align = align
		m := renderMedia(t, dir, "![alt](a.png)\n", WithStyle(st))
		if got := m.images[0].x; math.Abs(got-want) > 0.01 {
			t.Errorf("%s: x = %v, want %v", align, got, want)
		}
	}
}

// An image sits on its own line: text before stays above it, text after
// continues below it.
func TestTextFlowsAroundImageLine(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, dir, "a.png", 200, 100, false)
	m := renderMedia(t, dir, "before ![alt](a.png) after\n\nnext paragraph\n")
	img := m.images[0]
	before, after, next := findCall(t, m.calls, "before"), findCall(t, m.calls, "after"), findCall(t, m.calls, "next")
	if before.y+defaultFontSize*lineSpacing > img.y+eps {
		t.Errorf("text before the image (y=%.1f) overlaps it (y=%.1f)", before.y, img.y)
	}
	if after.y < img.y+img.size+ds.Body.ParagraphSpacing/2-eps {
		t.Errorf("text after the image (y=%.1f) is not below its bottom (%.1f) with a gap", after.y, img.y+img.size)
	}
	if next.y <= after.y {
		t.Errorf("next paragraph not below the image paragraph")
	}
}

// gopdf rejects 16-bit PNGs; they are converted instead of failing.
func TestSixteenBitPNG(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, dir, "deep.png", 120, 80, true)
	m := renderMedia(t, dir, "![deep](deep.png)\n")
	if len(m.images) != 1 || len(m.warnings) > 0 {
		t.Fatalf("images=%d warnings=%v; want the image drawn without warnings", len(m.images), m.warnings)
	}
}

func TestImagePathsRelativeAndEscaped(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "sub dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	writePNG(t, filepath.Join(dir, "sub dir"), "a b.png", 10, 10, false)
	m := renderMedia(t, dir, "![x](sub%20dir/a%20b.png) ![y](<sub dir/a b.png>)\n")
	if len(m.images) != 2 || len(m.warnings) > 0 {
		t.Fatalf("images=%d warnings=%v", len(m.images), m.warnings)
	}
}

// Images that cannot be shown become an italic placeholder and a warning;
// the rest of the document still renders.
func TestUnavailableImagesBecomePlaceholders(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "fake.png"), []byte("not an image"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := renderMedia(t, dir, "![missing chart](nope.png) ![badge](https://example.com/b.svg) ![](fake.png) end\n")
	if len(m.images) != 0 {
		t.Errorf("drew %d images", len(m.images))
	}
	for _, want := range []string{"[missing", "[badge]", "[fake.png]", "end"} {
		c := findCallPrefix(t, m.calls, want)
		if want != "end" && c.style != "italic" {
			t.Errorf("placeholder %q style %q, want italic", want, c.style)
		}
	}
	joined := strings.Join(m.warnings, "\n")
	for _, want := range []string{"nope.png", "only local image files", "unsupported image format"} {
		if !strings.Contains(joined, want) {
			t.Errorf("warnings %q do not mention %q", joined, want)
		}
	}
}

func findCallPrefix(t *testing.T, calls []drawCall, prefix string) drawCall {
	t.Helper()
	for _, c := range calls {
		if strings.HasPrefix(strings.TrimSpace(c.text), prefix) {
			return c
		}
	}
	t.Fatalf("nothing drawn starting with %q", prefix)
	return drawCall{}
}

// --- Links

func TestLinksAreColoredAndClickable(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, dir, "a.png", 50, 50, false)
	md := "[site](https://example.com/a) <https://example.com/auto> <me@example.com>\n\n" +
		"[![pic](a.png)](https://example.com/pic)\n\n" +
		"| h |\n|---|\n| [cell](https://example.com/cell) |\n"
	m := renderMedia(t, dir, md)

	for word, target := range map[string]string{
		"site": "https://example.com/a", "https://example.com/auto": "https://example.com/auto",
		"me@example.com": "mailto:me@example.com", "cell": "https://example.com/cell",
	} {
		if got := findCall(t, m.calls, word).link; got != target {
			t.Errorf("%q link = %q, want %q", word, got, target)
		}
	}
	uris, _ := m.links()
	want := []string{"https://example.com/a", "https://example.com/auto", "mailto:me@example.com", "https://example.com/pic", "https://example.com/cell"}
	if strings.Join(uris, " ") != strings.Join(want, " ") {
		t.Errorf("link annotations %q, want %q", uris, want)
	}
	if got := findCall(t, m.calls, "h").link; got != "" {
		t.Errorf("non-link text has link %q", got)
	}
}

// A link that wraps gets one clickable area per line, not one per word.
func TestWrappedLinkHasOneAreaPerLine(t *testing.T) {
	md := "[" + strings.Repeat("long link words ", 20) + "end](https://example.com/x)\n"
	m := renderMedia(t, t.TempDir(), md)
	lines := map[float64]bool{}
	for _, c := range m.calls {
		lines[c.y] = true
	}
	uris, _ := m.links()
	if len(uris) != len(lines) {
		t.Errorf("%d link areas for %d lines", len(uris), len(lines))
	}
}

func TestInternalLinkToLaterHeading(t *testing.T) {
	md := "[jump](#target-heading)\n\n" + fill(60) + "## Target heading\n\ntext\n"
	m := renderMedia(t, t.TempDir(), md)
	heading := findCall(t, m.calls, "Target")
	_, dests := m.links()
	if len(dests) != 1 || dests[0] != heading.page {
		t.Errorf("internal links lead to pages %v, want [%d]", dests, heading.page)
	}
}

// A link to an anchor that does not exist is reported and not added: gopdf
// would otherwise write an empty, invalid annotation object.
func TestLinkToUnknownAnchor(t *testing.T) {
	m := renderMedia(t, t.TempDir(), "[nowhere](#missing)\n")
	if _, dests := m.links(); len(dests) != 0 {
		t.Errorf("added %d internal links", len(dests))
	}
	if len(m.warnings) != 1 || !strings.Contains(m.warnings[0], `"#missing"`) {
		t.Errorf("warnings = %q", m.warnings)
	}
	if regexp.MustCompile(`\d+ 0 obj\s*endobj`).MatchString(m.pdf) {
		t.Error("PDF contains empty objects")
	}
}

// --- Footnotes

func TestFootnoteAtBottomOfPage(t *testing.T) {
	m := renderMedia(t, t.TempDir(), "Body text with a note[^n] here.\n\nMore text.\n\n[^n]: The note text.\n")
	ref := findCall(t, m.calls, "1")
	note := findCallPrefix(t, m.calls, "The note")
	more := findCall(t, m.calls, "More")
	if !note.note || ref.note {
		t.Fatalf("note.note=%v ref.note=%v", note.note, ref.note)
	}
	if note.page != ref.page {
		t.Errorf("note on page %d, reference on page %d", note.page, ref.page)
	}
	if note.y < more.y {
		t.Errorf("note (y=%.1f) is not below the body text (y=%.1f)", note.y, more.y)
	}
	if note.y+ds.Footnotes.FontSize*lineSpacing > pageHeight-marginBottom+eps {
		t.Errorf("note runs into the bottom margin")
	}
	if note.size != ds.Footnotes.FontSize {
		t.Errorf("note size %v, want %v", note.size, ds.Footnotes.FontSize)
	}
	// The reference is a raised, smaller number.
	body := findCall(t, m.calls, "Body")
	if math.Abs(ref.size-defaultFontSize*supScale) > 1e-9 || baseline(m.r, ref) >= baseline(m.r, body)-1 {
		t.Errorf("reference size %v baseline %.1f vs text %.1f: want superscript", ref.size, baseline(m.r, ref), baseline(m.r, body))
	}
	// Reference and note link to each other.
	if ref.link != "#fn:1" {
		t.Errorf("reference links to %q", ref.link)
	}
	if _, dests := m.links(); len(dests) != 2 {
		t.Errorf("want 2 internal links (to the note and back), got %d", len(dests))
	}
}

// Text must never run into the footnote area, and every note must be on the
// page of its reference or, when there was no room, the next one.
func TestFootnotesNeverOverlapText(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 60; i++ {
		fmt.Fprintf(&b, "Paragraph %d has a reference[^n%d] in it.\n\n", i, i)
	}
	for i := 1; i <= 60; i++ {
		fmt.Fprintf(&b, "[^n%d]: Note for paragraph %d, long enough to take some room in the footnote area.\n", i, i)
	}
	m := renderMedia(t, t.TempDir(), b.String())

	noteTop := map[int]float64{}
	bodyBottom := map[int]float64{}
	refPage := map[string]int{}
	notePage := map[string]int{}
	for _, c := range m.calls {
		if c.note {
			if top, ok := noteTop[c.page]; !ok || c.y < top {
				noteTop[c.page] = c.y
			}
			if c.text == strings.TrimSpace(c.text) && c.x == marginLeft {
				notePage[c.text] = c.page
			}
			continue
		}
		bodyBottom[c.page] = max(bodyBottom[c.page], c.y+defaultFontSize*lineSpacing)
		if c.link != "" && strings.HasPrefix(c.link, "#fn:") {
			refPage[strings.TrimPrefix(c.link, "#fn:")] = c.page
		}
	}
	for page, top := range noteTop {
		if bodyBottom[page] > top+eps {
			t.Errorf("page %d: body text reaches y=%.1f, footnotes start at %.1f", page, bodyBottom[page], top)
		}
	}
	if len(refPage) != 60 {
		t.Fatalf("found %d references", len(refPage))
	}
	for n, rp := range refPage {
		np, ok := notePage[n]
		if !ok {
			t.Errorf("note %s never drawn", n)
		} else if np != rp && np != rp+1 {
			t.Errorf("note %s on page %d, reference on page %d", n, np, rp)
		}
	}
}

func TestRepeatedReferencePlacesNoteOnce(t *testing.T) {
	m := renderMedia(t, t.TempDir(), "a[^x] b[^x]\n\n[^x]: Only once.\n")
	count := 0
	for _, c := range m.calls {
		if c.note && strings.HasPrefix(c.text, "Only") {
			count++
		}
	}
	if count != 1 {
		t.Errorf("note drawn %d times", count)
	}
}

func TestFootnoteInTableAndLinkInNote(t *testing.T) {
	md := "| h |\n|---|\n| cell[^t] |\n\n[^t]: Note with a [link](https://example.com/n).\n"
	m := renderMedia(t, t.TempDir(), md)
	ref := findCall(t, m.calls, "1")
	link := findCall(t, m.calls, "link")
	if ref.link != "#fn:1" || ref.note {
		t.Errorf("table reference: link=%q note=%v", ref.link, ref.note)
	}
	if !link.note || link.link != "https://example.com/n" || link.page != ref.page {
		t.Errorf("link in note: note=%v link=%q page=%d (ref page %d)", link.note, link.link, link.page, ref.page)
	}
}

// Footnotes inside a blockquote must not stretch the quote bar to the page
// bottom.
func TestFootnoteInQuoteKeepsBarShort(t *testing.T) {
	m := renderMedia(t, t.TempDir(), "> quoted[^q]\n\nafter\n\n[^q]: Note.\n")
	if len(m.r.quoteBars) != 1 {
		t.Fatalf("got %d bars", len(m.r.quoteBars))
	}
	if after := findCall(t, m.calls, "after"); m.r.quoteBars[0].y2 > after.y {
		t.Errorf("quote bar reaches y=%.1f, past the following text at %.1f", m.r.quoteBars[0].y2, after.y)
	}
}

// refCall returns the reference to footnote n in the body text.
func refCall(t *testing.T, m mediaResult, n int) drawCall {
	t.Helper()
	for _, c := range m.calls {
		if !c.note && c.link == fmt.Sprintf("#fn:%d", n) {
			return c
		}
	}
	t.Fatalf("reference to footnote %d not drawn", n)
	return drawCall{}
}

// noteOverlap reports pages where body text reaches into the footnote area.
func noteOverlap(m mediaResult) []string {
	noteTop, bodyBottom := map[int]float64{}, map[int]float64{}
	for _, c := range m.calls {
		if c.note {
			if top, ok := noteTop[c.page]; !ok || c.y < top {
				noteTop[c.page] = c.y
			}
		} else {
			bodyBottom[c.page] = max(bodyBottom[c.page], c.y+defaultFontSize*lineSpacing)
		}
	}
	var bad []string
	for p, top := range noteTop {
		if bodyBottom[p] > top+eps {
			bad = append(bad, fmt.Sprintf("page %d: text to %.1f, notes from %.1f", p, bodyBottom[p], top))
		}
	}
	return bad
}

const longNote = "[^n]: A long note that wraps over several lines in the footnote area, " +
	"so that it cannot fit in the last few points left below a reference near the bottom of the page. " +
	"It keeps going for a while to be sure it needs four or five lines at the footnote size, " +
	"which is more than the space left when the reference sits on the last line of the page.\n"

// A note that does not fit below its reference moves to the next page
// instead of overlapping the reference's line.
func TestFootnoteMovesWhenNoRoom(t *testing.T) {
	moved := 0
	for lines := 38; lines <= 46; lines++ { // put the reference on each of the last lines
		m := renderMedia(t, t.TempDir(), fill(lines)+"reference here[^n] end\n\n"+longNote)
		if bad := noteOverlap(m); len(bad) > 0 {
			t.Errorf("filler %d: %v", lines, bad)
		}
		ref, note := refCall(t, m, 1), findCallPrefix(t, m.calls, "A long note")
		switch note.page {
		case ref.page:
		case ref.page + 1:
			moved++
		default:
			t.Errorf("filler %d: note on page %d, reference on page %d", lines, note.page, ref.page)
		}
	}
	if moved == 0 {
		t.Error("no case moved the note to the next page; the test does not exercise that path")
	}
}

// A table row that has room for itself but not for its footnote moves to the
// next page, so the note stays on the same page as the row.
func TestTableRowKeepsItsFootnote(t *testing.T) {
	for lines := 36; lines <= 44; lines++ {
		md := fill(lines) + "| h |\n|---|\n| row with a note[^n] |\n\n" + longNote
		m := renderMedia(t, t.TempDir(), md)
		if bad := noteOverlap(m); len(bad) > 0 {
			t.Errorf("filler %d: %v", lines, bad)
		}
		ref, note := refCall(t, m, 1), findCallPrefix(t, m.calls, "A long note")
		if note.page != ref.page {
			t.Errorf("filler %d: row on page %d, its note on page %d", lines, ref.page, note.page)
		}
	}
}

// When a quote continues onto the next page, its bar on the first page must
// stop above that page's footnotes.
func TestQuoteBarStopsAboveFootnotes(t *testing.T) {
	var b strings.Builder
	b.WriteString("> start[^q]\\\n")
	for i := 0; i < 80; i++ {
		fmt.Fprintf(&b, "> quoted line %d\\\n", i)
	}
	b.WriteString("> end\n\n[^q]: The note.\n")
	m := renderMedia(t, t.TempDir(), b.String())

	note := findCallPrefix(t, m.calls, "The note")
	for _, bar := range m.r.quoteBars {
		if bar.page == note.page && bar.y2 > note.y {
			t.Errorf("quote bar on page %d reaches y=%.1f, into the footnotes at %.1f", bar.page, bar.y2, note.y)
		}
	}
}

// A quote that starts right after a page break must not get a bar on the
// previous page because that page's footnotes were drawn while it was open.
func TestQuoteAfterPageBreakHasNoStrayBar(t *testing.T) {
	for lines := 38; lines <= 46; lines++ {
		md := "Intro with a note[^n].\n\n" + fill(lines) + "> quoted text\n\n[^n]: The note.\n"
		m := renderMedia(t, t.TempDir(), md)
		quoted := findCall(t, m.calls, "quoted")
		for _, bar := range m.r.quoteBars {
			if bar.page != quoted.page {
				t.Errorf("filler %d: quote text on page %d but a bar on page %d (y=%.1f..%.1f)",
					lines, quoted.page, bar.page, bar.y1, bar.y2)
			}
		}
	}
}

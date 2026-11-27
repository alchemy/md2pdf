package md2pdf

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

var fixedNow = func() time.Time { return time.Date(2026, 3, 14, 9, 0, 0, 0, time.UTC) }

// renderFrame renders md with the given header/footer style overrides and
// returns the body and header/footer draw calls separately.
func renderFrame(t *testing.T, md, styleSrc string, opts ...Option) (r *renderer, body, frame []drawCall) {
	t.Helper()
	st := mustLoad(t, styleSrc)
	c := New(append([]Option{WithStyle(st)}, opts...)...)
	c.now = fixedNow
	r, err := c.render([]byte(md), func(d drawCall) {
		if d.frame {
			frame = append(frame, d)
		} else {
			body = append(body, d)
		}
	})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	return r, body, frame
}

func TestFooterPageNumbers(t *testing.T) {
	r, _, frame := renderFrame(t, fill(100), `{ footer: { center: "{page} / {pages}" } }`)
	if r.page < 3 {
		t.Fatalf("want at least 3 pages, got %d", r.page)
	}
	if len(frame) != r.page {
		t.Fatalf("drew %d footers for %d pages", len(frame), r.page)
	}
	for i, c := range frame {
		want := fmt.Sprintf("%d / %d", i+1, r.page)
		if c.page != i+1 || c.text != want {
			t.Errorf("footer %d: page %d text %q, want page %d text %q", i, c.page, c.text, i+1, want)
		}
		if c.y < pageHeight-marginBottom || c.y+ds.Footer.FontSize*lineSpacing > pageHeight {
			t.Errorf("footer on page %d at y=%.1f is not inside the bottom margin", c.page, c.y)
		}
		if mid := c.x + c.width/2; math.Abs(mid-pageWidth/2) > 0.5 {
			t.Errorf("footer centered at %.1f, want %.1f", mid, pageWidth/2)
		}
		if c.size != ds.Footer.FontSize {
			t.Errorf("footer size %v", c.size)
		}
	}
}

func TestHeaderTitleDateAndFirstPage(t *testing.T) {
	md := "# My **Bold** `Title`\n\n" + fill(80)
	r, _, frame := renderFrame(t, md, `{ header: { left: "{title}", right: "{date}", firstPage: false } }`)

	pages := map[int][]drawCall{}
	for _, c := range frame {
		pages[c.page] = append(pages[c.page], c)
	}
	if len(pages[1]) != 0 {
		t.Errorf("header drawn on the first page: %v", pages[1])
	}
	for p := 2; p <= r.page; p++ {
		got := pages[p]
		if len(got) != 2 {
			t.Fatalf("page %d: %d header parts, want 2", p, len(got))
		}
		title, date := got[0], got[1]
		if title.text != "My Bold Title" || title.x != marginLeft {
			t.Errorf("page %d title %q at x=%.1f", p, title.text, title.x)
		}
		if date.text != "2026-03-14" || math.Abs(date.x+date.width-(pageWidth-marginRight)) > 0.5 {
			t.Errorf("page %d date %q ending at %.1f", p, date.text, date.x+date.width)
		}
		if title.y+ds.Header.FontSize*lineSpacing > marginTop {
			t.Errorf("header at y=%.1f is not inside the top margin", title.y)
		}
	}
}

func TestTitleOptionAndUntitledDocuments(t *testing.T) {
	_, _, frame := renderFrame(t, "# Heading\n\ntext\n", `{ header: { center: "{title}" } }`, WithTitle("Given title"))
	if len(frame) != 1 || frame[0].text != "Given title" {
		t.Errorf("WithTitle: got %v", frame)
	}
	// No level-1 heading and no title: nothing to draw, not an error.
	_, _, frame = renderFrame(t, "## Only a subheading\n", `{ header: { center: "{title}" } }`)
	if len(frame) != 0 {
		t.Errorf("untitled document drew %v", frame)
	}
}

// Headers and footers live in the margins: the body must not move at all.
func TestHeadersFootersDoNotMoveBody(t *testing.T) {
	md := "# Doc\n\n" + fill(60) + "| a | b |\n|---|---|\n| x | y |\n\nnote[^n]\n\n[^n]: A footnote.\n"
	_, plain, _ := renderFrame(t, md, `{}`)
	_, withFrame, frame := renderFrame(t, md, `{ header: { left: "{title}", rule: true }, footer: { center: "{page}" } }`)
	if len(frame) == 0 {
		t.Fatal("no header/footer drawn")
	}
	if len(plain) != len(withFrame) {
		t.Fatalf("body draw calls differ: %d vs %d", len(plain), len(withFrame))
	}
	for i := range plain {
		if plain[i] != withFrame[i] {
			t.Fatalf("body call %d moved: %+v vs %+v", i, plain[i], withFrame[i])
		}
	}
	// Footnotes stay above the bottom margin, the footer inside it.
	for _, c := range withFrame {
		if c.note && c.y+ds.Footnotes.FontSize*lineSpacing > pageHeight-marginBottom+eps {
			t.Errorf("footnote runs into the footer margin")
		}
	}
}

func TestHeaderFooterValidation(t *testing.T) {
	for name, tt := range map[string]struct{ src, want string }{
		"unknown placeholder": {`{ footer: { center: "{page} of {total}" } }`, "footer.center: unknown placeholder {total}"},
		"margin too small":    {`{ page: { margins: { top: 10 } }, header: { left: "x" } }`, "header: needs"},
		"empty header ok":     {`{ page: { margins: { top: 10 } } }`, ""},
		"zero size":           {`{ footer: { fontSize: 0 } }`, "footer.fontSize"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := LoadStyle(strings.NewReader(tt.src))
			switch {
			case tt.want == "" && err != nil:
				t.Errorf("unexpected error: %v", err)
			case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)):
				t.Errorf("error %v, want it to mention %q", err, tt.want)
			}
		})
	}
}

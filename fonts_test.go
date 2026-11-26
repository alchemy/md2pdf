package md2pdf

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiscoverWindowsTextFontsBeforeSymbolFonts(t *testing.T) {
	for _, regular := range []string{"arial.ttf", "segoeui.ttf"} {
		t.Run(regular, func(t *testing.T) {
			dir := t.TempDir()
			for _, name := range []string{"AcadEref.ttf", regular, "arialbd.ttf", "ariali.ttf", "arialbi.ttf", "consola.ttf"} {
				if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			got := discoverFontsInDirs([]string{dir})
			if got.regular != filepath.Join(dir, regular) {
				t.Fatalf("selected %q instead of %s", got.regular, regular)
			}
			if got.mono != filepath.Join(dir, "consola.ttf") {
				t.Fatalf("missing monospace font: %+v", got)
			}
			if regular == "arial.ttf" && (got.bold == "" || got.italic == "" || got.boldItalic == "") {
				t.Fatalf("missing Arial styles: %+v", got)
			}
		})
	}
}

func TestTryFontRejectsDirectories(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "font.ttf"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", "font.ttf", "missing.ttf"} {
		if got := tryFont(dir, name); got != "" {
			t.Errorf("tryFont(%q) = %q", name, got)
		}
	}
}

func renderWith(t *testing.T, md string, opts ...Option) (*renderer, []drawCall) {
	t.Helper()
	var calls []drawCall
	r, err := New(opts...).render([]byte(md), func(d drawCall) { calls = append(calls, d) })
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	return r, calls
}

func widthOf(t *testing.T, calls []drawCall, text string) float64 {
	t.Helper()
	return findCall(t, calls, text).width
}

// With no font options the bundled fonts are used for every slot, so output
// does not depend on what is installed.
func TestBundledFontsAreDefault(t *testing.T) {
	md := "Measured **Measured** *Measured* `Measured`\n"
	r, def := renderWith(t, md)
	for _, slot := range fontSlots {
		if _, ok := r.ascent[slot]; !ok {
			t.Errorf("slot %q not loaded", slot)
		}
	}
	if !r.hasBold || !r.hasItalic || !r.hasBoldItalic || !r.hasMono || !r.hasFallback {
		t.Error("bundled set should fill every style")
	}

	_, plex := renderWith(t, md,
		WithRegularFont(bundledRegular), WithBoldFont(bundledBold),
		WithItalicFont(bundledItalic), WithBoldItalicFont(bundledBoldItalic),
		WithMonoFont(bundledMono))
	_, lib := renderWith(t, md, WithRegularFont(testFont))

	var defW, plexW []float64
	for _, c := range def {
		defW = append(defW, c.width)
	}
	for _, c := range plex {
		plexW = append(plexW, c.width)
	}
	if len(defW) != len(plexW) {
		t.Fatalf("draw calls differ: %d vs %d", len(defW), len(plexW))
	}
	for i := range defW {
		if defW[i] != plexW[i] {
			t.Errorf("call %d: default width %v, explicit bundled fonts %v", i, defW[i], plexW[i])
		}
	}
	// "Measured" happens to be equally wide in Plex and Liberation; this isn't.
	_, def = renderWith(t, "Wiggly\n")
	_, lib = renderWith(t, "Wiggly\n", WithRegularFont(testFont))
	if widthOf(t, def, "Wiggly") == widthOf(t, lib, "Wiggly") {
		t.Error("default font measures like Liberation; bundled font not used?")
	}
}

// A custom text font keeps the bundled mono font for code unless overridden.
func TestCustomTextFontKeepsBundledMono(t *testing.T) {
	_, custom := renderWith(t, "`Measured`\n", WithRegularFont(testFont))
	_, def := renderWith(t, "`Measured`\n")
	if widthOf(t, custom, "Measured") != widthOf(t, def, "Measured") {
		t.Error("inline code should use the bundled mono font in both cases")
	}
}

func TestBoldWithoutRegularIsAnError(t *testing.T) {
	_, err := New(WithBoldFont(testFont)).render([]byte("x"), nil)
	if err == nil || !strings.Contains(err.Error(), "regular font is required") {
		t.Fatalf("err = %v", err)
	}
}

// Characters missing from the text font (IBM Plex Sans has no ⇒ or ✗) are
// drawn with the fallback font instead of disappearing.
func TestMissingGlyphsUseFallbackFont(t *testing.T) {
	r, calls := renderWith(t, "go ⇒ next ✗ done → end\n")

	slots := map[string]string{}
	for _, c := range calls {
		slots[strings.TrimSpace(c.text)] = c.slot
	}
	for _, ch := range []string{"⇒", "✗"} {
		if slots[ch] != "fallback" {
			t.Errorf("%s drawn with %q, want fallback", ch, slots[ch])
		}
	}
	// Plex has →, so it must not be substituted.
	for _, c := range calls {
		if strings.Contains(c.text, "→") && c.slot != "regular" {
			t.Errorf("→ drawn with %q, want the text font", c.slot)
		}
	}

	// Substituted characters share the text baseline and follow each other
	// without gaps or overlaps.
	text := findCall(t, calls, "go")
	for i, c := range calls {
		if d := baseline(r, c) - baseline(r, text); math.Abs(d) > 0.01 {
			t.Errorf("%q baseline off by %.2f", c.text, d)
		}
		if i > 0 && c.y == calls[i-1].y {
			prev := calls[i-1]
			end := prev.x + r.measureIn(prev.slot, prev.size, prev.text)
			if math.Abs(c.x-end) > 0.01 {
				t.Errorf("%q starts at %.2f, previous text ends at %.2f", c.text, c.x, end)
			}
		}
	}
}

// measureIn measures text in a given font slot (test helper).
func (r *renderer) measureIn(slot string, size float64, text string) float64 {
	_ = r.pdf.SetFont(slot, "", size)
	w, _ := r.pdf.MeasureTextWidth(text)
	_ = r.pdf.SetFont(r.fontSlot, "", r.fontSize)
	return w
}

// Wrapping must account for the fallback glyph widths.
func TestFallbackTextWrapsWithinMargins(t *testing.T) {
	_, calls := renderWith(t, strings.Repeat("⇒✗ step ", 150)+"\n")
	assertInsidePage(t, calls, defaultFontSize*lineSpacing)
	fallback := 0
	for _, c := range calls {
		if c.slot == "fallback" {
			fallback++
		}
	}
	if fallback < 150 {
		t.Errorf("only %d fallback segments drawn", fallback)
	}
}

// A custom fallback font replaces the bundled one.
func TestCustomFallbackFont(t *testing.T) {
	// Plex lacks ─; Liberation (the custom fallback here) has it.
	r, calls := renderWith(t, "x ─ y\n", WithFallbackFont(testFont))
	if !r.hasFallback {
		t.Fatal("custom fallback not loaded")
	}
	_, lib := renderWith(t, "─\n", WithRegularFont(testFont))
	got := findCall(t, calls, "─")
	if got.slot != "fallback" {
		t.Fatalf("─ drawn with %q, want the fallback", got.slot)
	}
	if want := findCall(t, lib, "─").width; got.width != want {
		t.Errorf("─ width %v, want Liberation's %v", got.width, want)
	}
}

func TestBundledFontLicenses(t *testing.T) {
	lic := BundledFontLicenses()
	for _, want := range []string{"==== IBMPlex ====", "==== JetBrainsMono ====", "==== DejaVu ====", "SIL Open Font License", "Bitstream"} {
		if !bytes.Contains(lic, []byte(want)) {
			t.Errorf("licenses do not mention %q", want)
		}
	}
}

func TestSystemFonts(t *testing.T) {
	if discoverFonts().regular == "" {
		t.Skip("no supported system font installed")
	}
	_, sys := renderWith(t, "Wiggly\n", WithSystemFonts())
	_, def := renderWith(t, "Wiggly\n")
	if widthOf(t, sys, "Wiggly") == widthOf(t, def, "Wiggly") {
		t.Error("system fonts option still measured with the bundled font")
	}
}

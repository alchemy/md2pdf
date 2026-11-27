package md2pdf

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/alchemy/json5"
)

//go:embed styles/*.json5
var builtinStyleFS embed.FS

// DefaultStyleName is the builtin style used when no style is given. Its
// file must set every field; other builtin styles are applied on top of it.
const DefaultStyleName = "default"

// Style controls how Markdown elements are laid out and decorated.
// All sizes and distances are in points (1/72 inch).
type Style struct {
	Page       PageStyle       `json5:"page"`
	Body       BodyStyle       `json5:"body"`
	Headings   HeadingsStyle   `json5:"headings"`
	Code       CodeStyle       `json5:"code"`
	List       ListStyle       `json5:"list"`
	Blockquote BlockquoteStyle `json5:"blockquote"`
	Table      TableStyle      `json5:"table"`
	Rule       RuleStyle       `json5:"rule"`
	Link       LinkStyle       `json5:"link"`
	Image      ImageStyle      `json5:"image"`
	Footnotes  FootnotesStyle  `json5:"footnotes"`
	Header     PageTextStyle   `json5:"header"`
	Footer     PageTextStyle   `json5:"footer"`
}

// PageStyle sets the paper size and margins.
type PageStyle struct {
	Width   float64 `json5:"width"`
	Height  float64 `json5:"height"`
	Margins Margins `json5:"margins"`
}

// Margins are the distances from each page edge to the content area.
type Margins struct {
	Top    float64 `json5:"top"`
	Right  float64 `json5:"right"`
	Bottom float64 `json5:"bottom"`
	Left   float64 `json5:"left"`
}

// BodyStyle sets the base text size and vertical rhythm.
type BodyStyle struct {
	FontSize         float64 `json5:"fontSize"`
	LineHeight       float64 `json5:"lineHeight"` // multiple of the font size
	ParagraphSpacing float64 `json5:"paragraphSpacing"`
}

// HeadingsStyle sets the font, size and spacing of headings.
type HeadingsStyle struct {
	Font        FontStyle    `json5:"font"`
	SpaceBefore float64      `json5:"spaceBefore"`
	SpaceAfter  float64      `json5:"spaceAfter"`
	Sizes       HeadingSizes `json5:"sizes"`
}

// HeadingSizes holds the font size of each heading level.
type HeadingSizes struct {
	H1 float64 `json5:"h1"`
	H2 float64 `json5:"h2"`
	H3 float64 `json5:"h3"`
	H4 float64 `json5:"h4"`
	H5 float64 `json5:"h5"`
	H6 float64 `json5:"h6"`
}

// CodeStyle applies to inline code and code blocks.
type CodeStyle struct {
	FontSize    float64        `json5:"fontSize"`    // code blocks
	InlineScale float64        `json5:"inlineScale"` // inline code size relative to the surrounding text
	TabWidth    int            `json5:"tabWidth"`
	Block       CodeBlockStyle `json5:"block"`
}

// CodeBlockStyle decorates fenced code blocks.
type CodeBlockStyle struct {
	Background Color   `json5:"background"`
	Padding    float64 `json5:"padding"`
}

// ListStyle applies to ordered and unordered lists.
type ListStyle struct {
	Indent float64 `json5:"indent"`
	Bullet string  `json5:"bullet"`
}

// BlockquoteStyle sets blockquote indentation and the bar beside it.
type BlockquoteStyle struct {
	Indent    float64 `json5:"indent"`
	BarColor  Color   `json5:"barColor"`
	BarWidth  float64 `json5:"barWidth"`
	BarOffset float64 `json5:"barOffset"`
}

// TableStyle decorates tables.
type TableStyle struct {
	CellPadding      float64   `json5:"cellPadding"`
	HeaderFont       FontStyle `json5:"headerFont"`
	HeaderBackground Color     `json5:"headerBackground"`
	BorderColor      Color     `json5:"borderColor"`
	BorderWidth      float64   `json5:"borderWidth"`
}

// RuleStyle decorates horizontal rules.
type RuleStyle struct {
	Color     Color   `json5:"color"`
	Thickness float64 `json5:"thickness"`
}

// LinkStyle decorates link text; links are clickable in the PDF.
type LinkStyle struct {
	Color     Color `json5:"color"`
	Underline bool  `json5:"underline"`
}

// ImageStyle places images, which sit on their own line.
type ImageStyle struct {
	Align string `json5:"align"` // "left", "center" or "right"
}

// FootnotesStyle sets the text of footnotes at the bottom of the page.
type FootnotesStyle struct {
	FontSize float64 `json5:"fontSize"`
}

// PageTextStyle is a running header or footer, drawn in the top or bottom
// page margin. Left, Center and Right may use the placeholders {page},
// {pages}, {title} and {date}; empty texts are not drawn.
type PageTextStyle struct {
	Left      string  `json5:"left"`
	Center    string  `json5:"center"`
	Right     string  `json5:"right"`
	FontSize  float64 `json5:"fontSize"`
	Color     Color   `json5:"color"`
	Spacing   float64 `json5:"spacing"`   // distance between it and the body text
	Rule      bool    `json5:"rule"`      // line between it and the body text
	FirstPage bool    `json5:"firstPage"` // also draw it on the first page
}

func (s PageTextStyle) empty() bool { return s.Left == "" && s.Center == "" && s.Right == "" }

// height is the space the text and its spacing take in the margin.
func (s PageTextStyle) height(lineHeight float64) float64 { return s.FontSize*lineHeight + s.Spacing }

// placeholderRe matches {name} in header and footer texts.
var placeholderRe = regexp.MustCompile(`\{([A-Za-z]+)\}`)

var placeholders = map[string]bool{"page": true, "pages": true, "title": true, "date": true}

// FontStyle selects one of the converter's font files.
type FontStyle string

// Font styles; each maps to the font file set with the matching option.
const (
	FontRegular    FontStyle = "regular"
	FontBold       FontStyle = "bold"
	FontItalic     FontStyle = "italic"
	FontBoldItalic FontStyle = "bold-italic"
	FontMono       FontStyle = "mono"
)

func (f FontStyle) valid() bool {
	switch f {
	case FontRegular, FontBold, FontItalic, FontBoldItalic, FontMono:
		return true
	}
	return false
}

// Color is an RGB color, written in style files as "#rrggbb" or "#rgb".
type Color struct {
	R, G, B uint8
}

// MarshalText encodes the color as "#rrggbb".
func (c Color) MarshalText() ([]byte, error) {
	return fmt.Appendf(nil, "#%02x%02x%02x", c.R, c.G, c.B), nil
}

// UnmarshalText parses "#rrggbb" or "#rgb".
func (c *Color) UnmarshalText(b []byte) error {
	s := string(b)
	if len(s) == 4 && s[0] == '#' {
		s = string([]byte{'#', s[1], s[1], s[2], s[2], s[3], s[3]})
	}
	if len(s) != 7 || s[0] != '#' {
		return fmt.Errorf("invalid color %q: want \"#rrggbb\" or \"#rgb\"", b)
	}
	v, err := strconv.ParseUint(s[1:], 16, 32)
	if err != nil {
		return fmt.Errorf("invalid color %q: want \"#rrggbb\" or \"#rgb\"", b)
	}
	c.R, c.G, c.B = uint8(v>>16), uint8(v>>8), uint8(v)
	return nil
}

var (
	defaultStyleOnce sync.Once
	defaultStyle     Style
)

// DefaultStyle returns a copy of the builtin default style.
func DefaultStyle() *Style {
	defaultStyleOnce.Do(func() {
		src, err := BuiltinStyleSource(DefaultStyleName)
		if err == nil {
			err = decodeStyle(bytes.NewReader(src), &defaultStyle)
		}
		if err != nil {
			// The file is embedded at build time and covered by tests.
			panic("md2pdf: invalid builtin default style: " + err.Error())
		}
	})
	s := defaultStyle
	return &s
}

// LoadStyle reads a JSON5 style. Settings it leaves out keep their default
// values; unknown keys and invalid values are errors.
func LoadStyle(r io.Reader) (*Style, error) {
	s := DefaultStyle()
	if err := decodeStyle(r, s); err != nil {
		return nil, err
	}
	return s, nil
}

// BuiltinStyle returns the named builtin style.
func BuiltinStyle(name string) (*Style, error) {
	src, err := BuiltinStyleSource(name)
	if err != nil {
		return nil, err
	}
	s, err := LoadStyle(bytes.NewReader(src))
	if err != nil {
		return nil, fmt.Errorf("builtin style %q: %w", name, err)
	}
	return s, nil
}

// BuiltinStyles returns the names of the builtin styles, sorted.
func BuiltinStyles() []string {
	entries, _ := fs.ReadDir(builtinStyleFS, "styles")
	var names []string
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), ".json5"); ok {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// BuiltinStyleSource returns the JSON5 source of the named builtin style,
// comments included, as a starting point for a custom style.
func BuiltinStyleSource(name string) ([]byte, error) {
	if !slices.Contains(BuiltinStyles(), name) {
		return nil, fmt.Errorf("unknown builtin style %q (available: %s)",
			name, strings.Join(BuiltinStyles(), ", "))
	}
	return builtinStyleFS.ReadFile("styles/" + name + ".json5")
}

func decodeStyle(r io.Reader, s *Style) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	dec := json5.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(s); err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("style is empty")
		}
		return withPosition(data, err)
	}
	return s.Validate()
}

// withPosition prefixes decode errors that carry a byte offset with the
// line and column it points at.
func withPosition(data []byte, err error) error {
	var off int64 = -1
	var syn *json5.SyntaxError
	var typ *json5.UnmarshalTypeError
	switch {
	case errors.As(err, &syn):
		off = syn.Offset
	case errors.As(err, &typ):
		off = typ.Offset
	}
	if off < 0 || off > int64(len(data)) {
		return err
	}
	before := data[:off]
	line := bytes.Count(before, []byte("\n")) + 1
	col := utf8.RuneCount(before[bytes.LastIndexByte(before, '\n')+1:]) + 1
	return fmt.Errorf("line %d, column %d: %w", line, col, err)
}

// Validate reports every setting that is out of range.
func (s *Style) Validate() error {
	var v validator
	p := s.Page
	v.positive("page.width", p.Width)
	v.positive("page.height", p.Height)
	v.nonNegative("page.margins.top", p.Margins.Top)
	v.nonNegative("page.margins.right", p.Margins.Right)
	v.nonNegative("page.margins.bottom", p.Margins.Bottom)
	v.nonNegative("page.margins.left", p.Margins.Left)
	const minContent = 72.0 // one inch
	if w := p.Width - p.Margins.Left - p.Margins.Right; w < minContent {
		v.add("page", "margins leave %.4gpt of width; need at least %gpt", w, minContent)
	}
	contentH := p.Height - p.Margins.Top - p.Margins.Bottom
	if contentH < minContent {
		v.add("page", "margins leave %.4gpt of height; need at least %gpt", contentH, minContent)
	}

	v.positive("body.fontSize", s.Body.FontSize)
	v.positive("body.lineHeight", s.Body.LineHeight)
	v.nonNegative("body.paragraphSpacing", s.Body.ParagraphSpacing)

	h := s.Headings
	v.font("headings.font", h.Font)
	v.nonNegative("headings.spaceBefore", h.SpaceBefore)
	v.nonNegative("headings.spaceAfter", h.SpaceAfter)
	for i, size := range []float64{h.Sizes.H1, h.Sizes.H2, h.Sizes.H3, h.Sizes.H4, h.Sizes.H5, h.Sizes.H6} {
		path := fmt.Sprintf("headings.sizes.h%d", i+1)
		v.positive(path, size)
		if size*s.Body.LineHeight > contentH && contentH >= minContent {
			v.add(path, "a line of this size does not fit the page height")
		}
	}

	v.positive("code.fontSize", s.Code.FontSize)
	if !(s.Code.InlineScale > 0 && s.Code.InlineScale <= 2) {
		v.add("code.inlineScale", "must be > 0 and ≤ 2, got %g", s.Code.InlineScale)
	}
	if s.Code.TabWidth < 1 || s.Code.TabWidth > 16 {
		v.add("code.tabWidth", "must be between 1 and 16, got %d", s.Code.TabWidth)
	}
	v.nonNegative("code.block.padding", s.Code.Block.Padding)

	v.nonNegative("list.indent", s.List.Indent)
	if s.List.Bullet == "" {
		v.add("list.bullet", "must not be empty")
	}

	v.nonNegative("blockquote.indent", s.Blockquote.Indent)
	v.nonNegative("blockquote.barWidth", s.Blockquote.BarWidth)
	v.nonNegative("blockquote.barOffset", s.Blockquote.BarOffset)

	v.nonNegative("table.cellPadding", s.Table.CellPadding)
	v.font("table.headerFont", s.Table.HeaderFont)
	v.nonNegative("table.borderWidth", s.Table.BorderWidth)

	v.nonNegative("rule.thickness", s.Rule.Thickness)

	switch s.Image.Align {
	case "left", "center", "right":
	default:
		v.add("image.align", "must be left, center or right; got %q", s.Image.Align)
	}
	v.positive("footnotes.fontSize", s.Footnotes.FontSize)

	for _, pt := range []struct {
		name   string
		s      PageTextStyle
		margin float64
	}{{"header", s.Header, p.Margins.Top}, {"footer", s.Footer, p.Margins.Bottom}} {
		v.positive(pt.name+".fontSize", pt.s.FontSize)
		v.nonNegative(pt.name+".spacing", pt.s.Spacing)
		for field, text := range map[string]string{"left": pt.s.Left, "center": pt.s.Center, "right": pt.s.Right} {
			for _, m := range placeholderRe.FindAllStringSubmatch(text, -1) {
				if !placeholders[m[1]] {
					v.add(pt.name+"."+field, "unknown placeholder %s (use {page}, {pages}, {title} or {date})", m[0])
				}
			}
		}
		if h := pt.s.height(s.Body.LineHeight); !pt.s.empty() && h > pt.margin {
			v.add(pt.name, "needs %.4gpt but the %s margin is %.4gpt; enlarge page.margins or reduce fontSize/spacing",
				h, map[string]string{"header": "top", "footer": "bottom"}[pt.name], pt.margin)
		}
	}

	if len(v.errs) > 0 {
		return errors.New("invalid style:\n  " + strings.Join(v.errs, "\n  "))
	}
	return nil
}

type validator struct{ errs []string }

func (v *validator) add(path, format string, args ...any) {
	v.errs = append(v.errs, path+": "+fmt.Sprintf(format, args...))
}

func (v *validator) positive(path string, x float64) {
	if !(x > 0) || math.IsInf(x, 0) {
		v.add(path, "must be a number > 0, got %g", x)
	}
}

func (v *validator) nonNegative(path string, x float64) {
	if !(x >= 0) || math.IsInf(x, 0) {
		v.add(path, "must be a number ≥ 0, got %g", x)
	}
}

func (v *validator) font(path string, f FontStyle) {
	if !f.valid() {
		v.add(path, "must be one of regular, bold, italic, bold-italic, mono; got %q", f)
	}
}

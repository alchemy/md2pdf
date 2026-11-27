package md2pdf

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func renderWithStyle(t *testing.T, md string, st *Style) (*renderer, []drawCall) {
	t.Helper()
	var calls []drawCall
	r, err := New(WithRegularFont(testFont), WithStyle(st)).render([]byte(md), func(d drawCall) {
		calls = append(calls, d)
	})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	return r, calls
}

func mustLoad(t *testing.T, src string) *Style {
	t.Helper()
	st, err := LoadStyle(strings.NewReader(src))
	if err != nil {
		t.Fatalf("LoadStyle: %v", err)
	}
	return st
}

// The default style file must set every field: other styles and user files
// are applied on top of it, so a missing key would silently become zero.
func TestDefaultStyleSetsEveryField(t *testing.T) {
	var walk func(path string, v reflect.Value)
	walk = func(path string, v reflect.Value) {
		switch v.Kind() {
		case reflect.Struct:
			if v.Type() == reflect.TypeFor[Color]() {
				return // black (#000000) is a legitimate color
			}
			for i := 0; i < v.NumField(); i++ {
				if v.Type() == reflect.TypeFor[PageTextStyle]() && v.Field(i).Kind() == reflect.String {
					continue // empty header/footer texts mean "off"
				}
				walk(path+"."+v.Type().Field(i).Tag.Get("json5"), v.Field(i))
			}
		case reflect.Bool:
			// false is a legitimate setting
		default:
			if v.IsZero() {
				t.Errorf("%s is not set in styles/default.json5", strings.TrimPrefix(path, "."))
			}
		}
	}
	walk("", reflect.ValueOf(*DefaultStyle()))
}

func TestDefaultStyleIsCopy(t *testing.T) {
	a := DefaultStyle()
	a.Body.FontSize = 99
	if DefaultStyle().Body.FontSize == 99 {
		t.Fatal("DefaultStyle returned shared state")
	}
}

func TestLoadStyleOverridesOnlyGivenFields(t *testing.T) {
	st := mustLoad(t, `{
		// comments, unquoted keys, single quotes and trailing commas are JSON5
		body: { fontSize: 14, },
		table: { borderColor: '#f00' },
		list: { bullet: '-' },
	}`)
	def := DefaultStyle()

	if st.Body.FontSize != 14 {
		t.Errorf("body.fontSize = %v, want 14", st.Body.FontSize)
	}
	if st.Body.LineHeight != def.Body.LineHeight {
		t.Errorf("body.lineHeight = %v, want default %v", st.Body.LineHeight, def.Body.LineHeight)
	}
	if want := (Color{255, 0, 0}); st.Table.BorderColor != want {
		t.Errorf("table.borderColor = %v, want %v", st.Table.BorderColor, want)
	}
	if st.Table.HeaderBackground != def.Table.HeaderBackground {
		t.Errorf("table.headerBackground changed: %v", st.Table.HeaderBackground)
	}
	if st.List.Bullet != "-" {
		t.Errorf("list.bullet = %q", st.List.Bullet)
	}
	if !reflect.DeepEqual(st.Page, def.Page) {
		t.Errorf("page changed: %+v", st.Page)
	}
}

func TestLoadStyleEmptyObjectIsDefault(t *testing.T) {
	if st := mustLoad(t, "{}"); !reflect.DeepEqual(st, DefaultStyle()) {
		t.Errorf("{} did not yield the default style")
	}
}

func TestLoadStyleErrors(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string // substrings that must all appear in the error
	}{
		{"empty", "", []string{"style is empty"}},
		{"syntax", "{ body: ", nil},
		{"syntax position", "{\n  body: {\n    fontSize: 11\n    lineHeight: 1.5,\n  },\n}", []string{"line 4, column 5:", "expected comma"}},
		{"type position", "{\n  body: { fontSize: 'big' } }", []string{"line 2, column 21", "cannot unmarshal"}},
		{"unknown key", "{ body: { fontSise: 14 } }", []string{`unknown field "fontSise"`}},
		{"unknown section", "{ heading: {} }", []string{`unknown field "heading"`}},
		{"bad color", "{ rule: { color: 'grey' } }", []string{`invalid color "grey"`}},
		{"wrong type", "{ body: { fontSize: 'big' } }", []string{"cannot unmarshal"}},
		{"bad font", "{ headings: { font: 'heavy' } }", []string{"headings.font", `"heavy"`}},
		{"zero size", "{ headings: { sizes: { h2: 0 } } }", []string{"headings.sizes.h2", "> 0"}},
		{"negative", "{ table: { cellPadding: -1 } }", []string{"table.cellPadding", "≥ 0"}},
		{"NaN", "{ body: { lineHeight: NaN } }", []string{"body.lineHeight"}},
		{"Infinity", "{ page: { width: Infinity } }", []string{"page.width"}},
		{"margins too wide", "{ page: { margins: { left: 300, right: 300 } } }", []string{"page: margins leave"}},
		{"tab width", "{ code: { tabWidth: 0 } }", []string{"code.tabWidth"}},
		{"empty bullet", "{ list: { bullet: '' } }", []string{"list.bullet"}},
		{"heading taller than page", "{ page: { height: 200, margins: { top: 10, bottom: 10 } }, headings: { sizes: { h1: 200 } } }", []string{"headings.sizes.h1", "does not fit"}},
		{"reports all problems", "{ body: { fontSize: 0 }, rule: { thickness: -2 } }", []string{"body.fontSize", "rule.thickness"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := LoadStyle(strings.NewReader(tt.src))
			if err == nil {
				t.Fatal("expected an error")
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q does not mention %q", err, w)
				}
			}
		})
	}
}

func TestColorText(t *testing.T) {
	for in, want := range map[string]Color{
		"#000000": {0, 0, 0},
		"#FfA500": {255, 165, 0},
		"#abc":    {0xaa, 0xbb, 0xcc},
	} {
		var c Color
		if err := c.UnmarshalText([]byte(in)); err != nil || c != want {
			t.Errorf("%s -> %v, %v; want %v", in, c, err, want)
		}
	}
	for _, bad := range []string{"", "#", "red", "#12345", "#1234567", "123456", "#ggg"} {
		var c Color
		if err := c.UnmarshalText([]byte(bad)); err == nil {
			t.Errorf("%q: expected error", bad)
		}
	}
	if b, _ := (Color{1, 2, 255}).MarshalText(); string(b) != "#0102ff" {
		t.Errorf("MarshalText = %s", b)
	}
}

func TestBuiltinStyles(t *testing.T) {
	names := BuiltinStyles()
	if len(names) == 0 || !contains(names, DefaultStyleName) {
		t.Fatalf("BuiltinStyles() = %v, want it to include %q", names, DefaultStyleName)
	}
	for _, name := range names {
		if _, err := BuiltinStyle(name); err != nil {
			t.Errorf("builtin style %q: %v", name, err)
		}
	}
	src, err := BuiltinStyleSource(DefaultStyleName)
	if err != nil || !bytes.Contains(src, []byte("//")) {
		t.Errorf("default source should be returned verbatim with comments (err=%v)", err)
	}
	if _, err := BuiltinStyleSource("nope"); err == nil || !strings.Contains(err.Error(), "available: default") {
		t.Errorf("unknown builtin error = %v", err)
	}
	if _, err := BuiltinStyleSource("../style.go"); err == nil {
		t.Error("path traversal should be rejected")
	}
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func TestWithStyleCopies(t *testing.T) {
	st := DefaultStyle()
	c := New(WithStyle(st))
	st.Body.FontSize = 99
	if c.style.Body.FontSize == 99 {
		t.Fatal("converter shares the caller's style")
	}
}

func TestConvertRejectsInvalidStyle(t *testing.T) {
	st := DefaultStyle()
	st.Body.FontSize = -1
	err := New(WithRegularFont(testFont), WithStyle(st)).Convert(strings.NewReader("hi"), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "body.fontSize") {
		t.Fatalf("Convert error = %v, want invalid body.fontSize", err)
	}
}

// The style actually drives layout.
func TestStyleDrivesLayout(t *testing.T) {
	st := mustLoad(t, `{
		page: { width: 612, height: 792, margins: { top: 72, left: 100 } },
		body: { fontSize: 16, lineHeight: 2 },
		headings: { font: 'italic' },
		list: { bullet: '-', indent: 40 },
	}`)
	md := "# Title\n\nfirst\\\nsecond\n\n- item\n"

	r, calls := renderWithStyle(t, md, st)

	title := findCall(t, calls, "Title")
	if title.style != "italic" {
		t.Errorf("heading style = %q, want italic", title.style)
	}
	first, second := findCall(t, calls, "first"), findCall(t, calls, "second")
	if first.x != 100 {
		t.Errorf("body text x = %v, want left margin 100", first.x)
	}
	if got := second.y - first.y; got != 32 {
		t.Errorf("line advance = %v, want fontSize*lineHeight = 32", got)
	}
	if b := findCall(t, calls, "-"); b.x != 100 {
		t.Errorf("bullet x = %v, want 100", b.x)
	}
	if item := findCall(t, calls, "item"); item.x <= 100 {
		t.Errorf("item text x = %v, want right of bullet", item.x)
	}
	if r.st.Page.Width != 612 {
		t.Errorf("page width = %v", r.st.Page.Width)
	}

	// Long text must wrap within the custom page width and margins.
	long := strings.Repeat("word ", 200)
	_, calls = renderWithStyle(t, long, st)
	for _, c := range calls {
		if c.x+c.width > 612-st.Page.Margins.Right+eps {
			t.Fatalf("%q ends at %.1f, past right margin of a 612pt page", c.text, c.x+c.width)
		}
	}
}

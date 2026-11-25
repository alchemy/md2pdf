# md2pdf

A Go library and CLI tool for converting Markdown to PDF.

Uses [goldmark](https://github.com/yuin/goldmark) for Markdown parsing and [gopdf](https://github.com/signintech/gopdf) for PDF generation.

## Features

- Headings (h1-h6)
- Bold, italic, and bold-italic text (including nested emphasis)
- Inline code and fenced code blocks with background shading; long lines wrap
- Ordered and unordered lists (nested), honoring start numbers
- Blockquotes (nested) with a side bar
- Tables (GitHub-flavored) with column alignment and cell wrapping
- Horizontal rules
- Automatic page breaks, including inside long paragraphs, code blocks, and quotes
- Automatic system font discovery (Noto Sans, DejaVu, Liberation)
- Custom TTF font support
- Customizable styles (page size, margins, sizes, spacing, colors) via JSON5 files

## Installation

```
go install github.com/alchemy/md2pdf/cmd/md2pdf@latest
```

## CLI Usage

```
md2pdf input.md output.pdf
```

Custom fonts (flags may appear before or after the file names):

```
md2pdf input.md output.pdf --regular ./fonts/Regular.ttf --bold ./fonts/Bold.ttf --italic ./fonts/Italic.ttf --bold-italic ./fonts/BoldItalic.ttf --mono ./fonts/Mono.ttf
```

Run `md2pdf -h` for the full flag list. The output file is written only after a
successful conversion, so a failed run never leaves a broken PDF behind. Exit
status is 0 on success, 1 on conversion or I/O errors, and 2 on usage errors.

## Styles

Layout and decoration come from a style. The builtin `default` style
(A4, 50pt margins, 12pt body text) lives in [`styles/default.json5`](styles/default.json5)
and is embedded in the binary.

To customize, export it, edit it, and pass it back:

```
md2pdf --export-style default > mystyle.json5
md2pdf input.md output.pdf --style mystyle.json5
```

A style file only needs the settings it changes; everything else keeps the
default value. For example, US Letter with blue table headers:

```json5
{
  page: { width: 612, height: 792 },
  table: { headerBackground: "#dbeafe" },
}
```

Sizes are in points (1/72 inch), colors are `"#rrggbb"` or `"#rgb"`, and fonts
are one of `regular`, `bold`, `italic`, `bold-italic`, `mono`. The exported file
documents every setting. Unknown keys and out-of-range values are reported with
their path (e.g. `headings.sizes.h1`), and syntax errors with their line.

`--style` also accepts a builtin style name; `md2pdf --list-styles` lists them.

## Library Usage

```go
package main

import (
    "os"

    "github.com/alchemy/md2pdf"
)

func main() {
    conv := md2pdf.New(
        md2pdf.WithRegularFont("/path/to/regular.ttf"),
        md2pdf.WithBoldFont("/path/to/bold.ttf"),
    )

    in, _ := os.Open("input.md")
    defer in.Close()

    out, _ := os.Create("output.pdf")
    defer out.Close()

    conv.Convert(in, out)
}
```

If no fonts are specified, the converter automatically discovers system-installed TTF fonts.

Styles can be loaded from JSON5 or adjusted in code:

```go
f, _ := os.Open("mystyle.json5")
style, err := md2pdf.LoadStyle(f) // unset fields keep their defaults
if err != nil {
    log.Fatal(err)
}
style.Body.FontSize = 11

conv := md2pdf.New(md2pdf.WithStyle(style))
```

`md2pdf.DefaultStyle()`, `md2pdf.BuiltinStyle(name)`, `md2pdf.BuiltinStyles()` and
`md2pdf.BuiltinStyleSource(name)` give access to the builtin styles.

## License

[MIT](LICENSE)

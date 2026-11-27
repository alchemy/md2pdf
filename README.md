# md2pdf

A Go library and CLI tool for converting Markdown to PDF.

Uses [goldmark](https://github.com/yuin/goldmark) for Markdown parsing and [gopdf](https://github.com/signintech/gopdf) for PDF generation.

## Features

- Headings (h1-h6)
- Bold, italic, and bold-italic text (including nested emphasis)
- Inline code (sized to the surrounding text) and fenced code blocks with background shading; long lines wrap
- Ordered and unordered lists (nested), honoring start numbers
- Blockquotes (nested) with a side bar
- Tables (GitHub-flavored) with column alignment, cell wrapping, inline formatting and `<br>` in cells;
  rows split across pages with the header repeated
- Horizontal rules
- Images (PNG, JPEG, GIF), scaled to fit the page
- Clickable links: external URLs, e-mail addresses, and `#heading` links within the document
- Footnotes (`text[^1]` … `[^1]: note`) at the bottom of the page that references them
- Running headers and footers with page numbers, title and date
- Automatic page breaks, including inside long paragraphs, code blocks, and quotes
- Bundled fonts (IBM Plex Sans, JetBrains Mono, DejaVu Sans fallback): identical output on every system
- Characters missing from a font are drawn with a fallback font instead of disappearing
- Custom TTF fonts, or optionally the installed system fonts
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

## Images, links and footnotes

* **Images** are local PNG, JPEG or GIF files, resolved relative to the Markdown
  file. Each image sits on its own line (aligned by the style's `image.align`),
  shown at its natural size (96 DPI) or scaled down to fit the page. Remote
  (`http…`) and unsupported (SVG, WebP) images are replaced by their alt text in
  brackets, with a warning. In table cells, images show as their alt text.
* **Links** are colored (`link.color`, optionally `link.underline`) and
  clickable. `[text](#some-heading)` jumps to a heading; anchors are generated
  from heading text the way GitHub does (`## Later section` → `#later-section`).
  Links to unknown anchors are reported as warnings.
* **Footnotes** use the common extension syntax (`text[^name]` and
  `[^name]: note`). They are numbered in order of first reference, shown at the
  bottom of the page that references them (size `footnotes.fontSize`), and the
  reference and the note link to each other. A note that does not fit on its
  page moves to the next one.

Warnings (missing images, unknown anchors) are printed to stderr; the
conversion still succeeds.

## Headers, footers and page numbers

Headers and footers are part of the style and are off by default. Each has
`left`, `center` and `right` texts that may use `{page}`, `{pages}`, `{title}`
and `{date}` (YYYY-MM-DD). `{title}` is the document's first `#` heading, or
the `--title` flag. For example:

```json5
{
  header: { left: "{title}", right: "{date}", rule: true, firstPage: false },
  footer: { center: "Page {page} of {pages}" },
}
```

They are drawn in the top and bottom page margins (`fontSize`, `color`,
`spacing` from the body text, optional `rule`), so they never move the body;
md2pdf reports an error if a margin is too small for them.

## Fonts

By default md2pdf uses fonts compiled into the binary, so output is the same
on Linux, macOS and Windows and does not depend on what is installed:

| Use | Font |
|---|---|
| Text (regular, bold, italic, bold-italic) | IBM Plex Sans |
| Code | JetBrains Mono |
| Characters the above lack (e.g. `⇒ ✗ ─ │`) | DejaVu Sans |

Override any of them with `--regular`, `--bold`, `--italic`, `--bold-italic`,
`--mono` and `--fallback` (TrueType `.ttf` files; `.otf`, `.ttc` and variable
fonts are not supported). If you give text fonts, `--regular` is required and
missing styles fall back to it. `--system-fonts` uses installed Noto Sans,
DejaVu, Liberation, Arial or Segoe UI for text instead of the bundled fonts.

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

`md2pdf.WithTitle(title)` sets `{title}` for headers and footers.
Use `md2pdf.WithBaseDir(dir)` to resolve relative image paths (the CLI uses the
Markdown file's directory) and `md2pdf.WithWarnings(func(string))` to receive
warnings.

If no fonts are specified, the bundled fonts are used (`md2pdf.WithSystemFonts()` uses
installed ones instead, and `md2pdf.WithFallbackFont(path)` replaces the fallback font).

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

The bundled fonts keep their own licenses, which allow redistribution and are
included in [`fonts/`](fonts/) and printed by `md2pdf --licenses`: IBM Plex Sans and
JetBrains Mono (SIL Open Font License 1.1) and DejaVu Sans (Bitstream Vera license).
If you redistribute md2pdf, include those license texts.

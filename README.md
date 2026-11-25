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
- A4 page layout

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

## License

[MIT](LICENSE)

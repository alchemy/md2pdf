package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/alchemy/md2pdf"
)

const usage = `usage: md2pdf <input.md> <output.pdf> [flags]
       md2pdf --export-style <name> > mystyle.json5
       md2pdf --list-styles
       md2pdf --licenses

Text uses the bundled IBM Plex Sans and code the bundled JetBrains Mono;
characters they lack come from the bundled DejaVu Sans. Use the font flags
or --system-fonts to change this.

Flags may appear before or after the file names.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run executes the CLI and returns the process exit code: 0 on success,
// 1 on conversion or I/O errors, 2 on usage errors.
func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("md2pdf", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprint(stderr, usage)
		fs.PrintDefaults()
	}
	regular := fs.String("regular", "", "regular TTF `font` (default: bundled IBM Plex Sans)")
	bold := fs.String("bold", "", "bold TTF `font`")
	italic := fs.String("italic", "", "italic TTF `font`")
	boldItalic := fs.String("bold-italic", "", "bold-italic TTF `font`")
	mono := fs.String("mono", "", "monospace TTF `font` for code (default: bundled JetBrains Mono)")
	fallback := fs.String("fallback", "", "TTF `font` for characters the other fonts lack (default: bundled DejaVu Sans)")
	systemFonts := fs.Bool("system-fonts", false, "use installed Noto Sans, DejaVu, Liberation, Arial or Segoe UI instead of the bundled text fonts")
	licenses := fs.Bool("licenses", false, "print the licenses of the bundled fonts")
	title := fs.String("title", "", "`text` for {title} in headers and footers (default: the first # heading)")
	styleArg := fs.String("style", "", "JSON5 style `file` or builtin style name (default: "+md2pdf.DefaultStyleName+")")
	exportStyle := fs.String("export-style", "", "print the builtin style `name` as JSON5, to customize")
	listStyles := fs.Bool("list-styles", false, "list builtin style names")

	// The flag package stops at the first positional argument, so parse in a
	// loop to accept flags on either side of the file names.
	var files []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2 // flag package already printed the error and usage
		}
		if fs.NArg() == 0 {
			break
		}
		files = append(files, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if *listStyles || *exportStyle != "" || *licenses {
		if len(files) > 0 {
			fmt.Fprintln(stderr, "md2pdf: --list-styles, --export-style and --licenses take no file arguments")
			return 2
		}
		if *licenses {
			if _, err := stdout.Write(md2pdf.BundledFontLicenses()); err != nil {
				return fail(stderr, err, 1)
			}
			return 0
		}
		if *listStyles {
			for _, name := range md2pdf.BuiltinStyles() {
				fmt.Fprintln(stdout, name)
			}
			return 0
		}
		src, err := md2pdf.BuiltinStyleSource(*exportStyle)
		if err != nil {
			return fail(stderr, err, 2)
		}
		if _, err := stdout.Write(src); err != nil {
			return fail(stderr, err, 1)
		}
		return 0
	}

	if len(files) != 2 {
		fmt.Fprintf(stderr, "md2pdf: expected 2 file arguments, got %d\n", len(files))
		fs.Usage()
		return 2
	}
	inputPath, outputPath := files[0], files[1]

	var opts []md2pdf.Option
	for _, f := range []struct {
		path string
		opt  func(string) md2pdf.Option
	}{
		{*regular, md2pdf.WithRegularFont},
		{*bold, md2pdf.WithBoldFont},
		{*italic, md2pdf.WithItalicFont},
		{*boldItalic, md2pdf.WithBoldItalicFont},
		{*mono, md2pdf.WithMonoFont},
		{*fallback, md2pdf.WithFallbackFont},
	} {
		if f.path != "" {
			opts = append(opts, f.opt(f.path))
		}
	}

	if *systemFonts {
		opts = append(opts, md2pdf.WithSystemFonts())
	}
	if *title != "" {
		opts = append(opts, md2pdf.WithTitle(*title))
	}

	if *styleArg != "" {
		style, err := loadStyle(*styleArg)
		if err != nil {
			return fail(stderr, err, 1)
		}
		opts = append(opts, md2pdf.WithStyle(style))
	}

	// Images are resolved next to the Markdown file; problems such as
	// missing images are reported without stopping the conversion.
	opts = append(opts,
		md2pdf.WithBaseDir(filepath.Dir(inputPath)),
		md2pdf.WithWarnings(func(msg string) { fmt.Fprintln(stderr, "md2pdf: warning:", msg) }),
	)

	in, err := os.Open(inputPath)
	if err != nil {
		return fail(stderr, err, 1)
	}
	defer in.Close()

	// Render fully in memory first so a failed conversion never leaves an
	// empty or truncated output file behind.
	var buf bytes.Buffer
	if err := md2pdf.New(opts...).Convert(in, &buf); err != nil {
		return fail(stderr, err, 1)
	}
	if err := os.WriteFile(outputPath, buf.Bytes(), 0o644); err != nil {
		return fail(stderr, err, 1)
	}
	return 0
}

// loadStyle loads a style from a file, or else a builtin style by name.
func loadStyle(arg string) (*md2pdf.Style, error) {
	f, err := os.Open(arg)
	if err == nil {
		defer f.Close()
		style, err := md2pdf.LoadStyle(f)
		if err != nil {
			return nil, fmt.Errorf("style %s: %w", arg, err)
		}
		return style, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if slices.Contains(md2pdf.BuiltinStyles(), arg) {
		return md2pdf.BuiltinStyle(arg)
	}
	return nil, fmt.Errorf("style %q: no such file or builtin style (builtin: %s)",
		arg, strings.Join(md2pdf.BuiltinStyles(), ", "))
}

// fail reports err once prefixed with the program name and returns code.
func fail(stderr io.Writer, err error, code int) int {
	fmt.Fprintln(stderr, "md2pdf:", strings.TrimPrefix(err.Error(), "md2pdf: "))
	return code
}

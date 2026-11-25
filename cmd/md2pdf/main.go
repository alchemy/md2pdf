package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/alchemy/md2pdf"
)

const usage = `usage: md2pdf <input.md> <output.pdf> [flags]

Flags may appear before or after the file names.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stderr))
}

// run executes the CLI and returns the process exit code: 0 on success,
// 1 on conversion or I/O errors, 2 on usage errors.
func run(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("md2pdf", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprint(stderr, usage)
		fs.PrintDefaults()
	}
	regular := fs.String("regular", "", "regular TTF `font` (default: discovered system font)")
	bold := fs.String("bold", "", "bold TTF `font`")
	italic := fs.String("italic", "", "italic TTF `font`")
	boldItalic := fs.String("bold-italic", "", "bold-italic TTF `font`")
	mono := fs.String("mono", "", "monospace TTF `font` for code")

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
	} {
		if f.path != "" {
			opts = append(opts, f.opt(f.path))
		}
	}

	in, err := os.Open(inputPath)
	if err != nil {
		fmt.Fprintf(stderr, "md2pdf: %v\n", err)
		return 1
	}
	defer in.Close()

	// Render fully in memory first so a failed conversion never leaves an
	// empty or truncated output file behind.
	var buf bytes.Buffer
	if err := md2pdf.New(opts...).Convert(in, &buf); err != nil {
		fmt.Fprintf(stderr, "md2pdf: %v\n", err)
		return 1
	}
	if err := os.WriteFile(outputPath, buf.Bytes(), 0o644); err != nil {
		fmt.Fprintf(stderr, "md2pdf: %v\n", err)
		return 1
	}
	return 0
}

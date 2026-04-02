package main

import (
	"fmt"
	"os"

	"github.com/alchemy/md2pdf"
)

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintf(os.Stderr, "usage: md2pdf <input.md> <output.pdf> [--regular <font.ttf>] [--bold <font.ttf>] [--italic <font.ttf>] [--mono <font.ttf>]\n")
		os.Exit(1)
	}

	inputPath := os.Args[1]
	outputPath := os.Args[2]

	var opts []md2pdf.Option
	for i := 3; i < len(os.Args)-1; i += 2 {
		switch os.Args[i] {
		case "--regular":
			opts = append(opts, md2pdf.WithRegularFont(os.Args[i+1]))
		case "--bold":
			opts = append(opts, md2pdf.WithBoldFont(os.Args[i+1]))
		case "--italic":
			opts = append(opts, md2pdf.WithItalicFont(os.Args[i+1]))
		case "--bold-italic":
			opts = append(opts, md2pdf.WithBoldItalicFont(os.Args[i+1]))
		case "--mono":
			opts = append(opts, md2pdf.WithMonoFont(os.Args[i+1]))
		default:
			fmt.Fprintf(os.Stderr, "unknown flag: %s\n", os.Args[i])
			os.Exit(1)
		}
	}

	conv := md2pdf.New(opts...)

	in, err := os.Open(inputPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error opening input: %v\n", err)
		os.Exit(1)
	}
	defer in.Close()

	out, err := os.Create(outputPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error creating output: %v\n", err)
		os.Exit(1)
	}
	defer out.Close()

	if err := conv.Convert(in, out); err != nil {
		fmt.Fprintf(os.Stderr, "error converting: %v\n", err)
		os.Exit(1)
	}
}

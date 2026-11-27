package main

import (
	"bytes"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alchemy/md2pdf"
)

const testFont = "../../testdata/fonts/LiberationSans-Regular.ttf"

func writeInput(t *testing.T) (dir, input string) {
	t.Helper()
	dir = t.TempDir()
	input = filepath.Join(dir, "in.md")
	if err := os.WriteFile(input, []byte("# Hello\n\nWorld.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, input
}

func TestRunConverts(t *testing.T) {
	dir, input := writeInput(t)
	output := filepath.Join(dir, "out.pdf")

	// Flags both before and after the positional arguments.
	var stderr bytes.Buffer
	code := run([]string{"--regular", testFont, input, output, "--mono", testFont}, io.Discard, &stderr)
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr.String())
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		t.Errorf("output is not a PDF")
	}
}

func TestRunUsageErrors(t *testing.T) {
	dir, input := writeInput(t)
	output := filepath.Join(dir, "out.pdf")

	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{"no args", nil, "expected 2 file arguments, got 0"},
		{"one file", []string{input}, "expected 2 file arguments, got 1"},
		{"three files", []string{input, output, "extra"}, "expected 2 file arguments, got 3"},
		{"flag missing value", []string{input, output, "--mono"}, "flag needs an argument"},
		{"unknown flag", []string{input, output, "--serif", "x.ttf"}, "flag provided but not defined"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			if code := run(tt.args, io.Discard, &stderr); code != 2 {
				t.Errorf("exit %d, want 2", code)
			}
			if !strings.Contains(stderr.String(), tt.wantErr) {
				t.Errorf("stderr %q does not contain %q", stderr.String(), tt.wantErr)
			}
			if _, err := os.Stat(output); err == nil {
				t.Errorf("output file created despite usage error")
			}
		})
	}
}

// A failed conversion must not leave an empty output file behind.
func TestRunConversionFailureLeavesNoOutput(t *testing.T) {
	dir, input := writeInput(t)
	output := filepath.Join(dir, "out.pdf")

	var stderr bytes.Buffer
	code := run([]string{input, output, "--regular", filepath.Join(dir, "missing.ttf")}, io.Discard, &stderr)
	if code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "loading regular font") {
		t.Errorf("unexpected stderr: %s", stderr.String())
	}
	if _, err := os.Stat(output); err == nil {
		t.Errorf("output file exists after failed conversion")
	}
}

func TestRunMissingInput(t *testing.T) {
	dir := t.TempDir()
	var stderr bytes.Buffer
	code := run([]string{filepath.Join(dir, "nope.md"), filepath.Join(dir, "out.pdf")}, io.Discard, &stderr)
	if code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
}

func TestRunListStyles(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--list-styles"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "default\n") {
		t.Errorf("stdout = %q, want it to list default", stdout.String())
	}
}

// Exporting a builtin style, editing it, and passing it back must work.
func TestRunExportAndUseStyle(t *testing.T) {
	var exported, stderr bytes.Buffer
	if code := run([]string{"--export-style", "default"}, &exported, &stderr); code != 0 {
		t.Fatalf("export exit %d: %s", code, stderr.String())
	}
	want, _ := md2pdf.BuiltinStyleSource("default")
	if !bytes.Equal(exported.Bytes(), want) {
		t.Fatal("exported style differs from the builtin source")
	}

	dir, input := writeInput(t)
	stylePath := filepath.Join(dir, "mine.json5")
	edited := bytes.Replace(exported.Bytes(), []byte("fontSize: 12"), []byte("fontSize: 14"), 1)
	if err := os.WriteFile(stylePath, edited, 0o644); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "out.pdf")
	if code := run([]string{input, output, "--regular", testFont, "--style", stylePath}, io.Discard, &stderr); code != 0 {
		t.Fatalf("convert exit %d: %s", code, stderr.String())
	}
	if _, err := os.Stat(output); err != nil {
		t.Fatal(err)
	}
}

func TestRunStyleByBuiltinName(t *testing.T) {
	dir, input := writeInput(t)
	var stderr bytes.Buffer
	code := run([]string{input, filepath.Join(dir, "out.pdf"), "--regular", testFont, "--style", "default"}, io.Discard, &stderr)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
}

func TestRunStyleErrors(t *testing.T) {
	dir, input := writeInput(t)
	output := filepath.Join(dir, "out.pdf")
	bad := filepath.Join(dir, "bad.json5")
	if err := os.WriteFile(bad, []byte("{ body: { fontSize: -3 } }"), 0o644); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name     string
		args     []string
		wantCode int
		wantErr  string
	}{
		{"missing style", []string{input, output, "--style", "nosuch"}, 1, `no such file or builtin style (builtin: default)`},
		{"invalid style file", []string{input, output, "--style", bad}, 1, "body.fontSize"},
		{"unknown export", []string{"--export-style", "nosuch"}, 2, `unknown builtin style "nosuch"`},
		{"export with files", []string{"--export-style", "default", input}, 2, "take no file arguments"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			if code := run(tt.args, io.Discard, &stderr); code != tt.wantCode {
				t.Errorf("exit %d, want %d", code, tt.wantCode)
			}
			if !strings.Contains(stderr.String(), tt.wantErr) {
				t.Errorf("stderr %q does not contain %q", stderr.String(), tt.wantErr)
			}
			if _, err := os.Stat(output); err == nil {
				t.Errorf("output written despite style error")
			}
		})
	}
}

func TestRunLicenses(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--licenses"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if !bytes.Equal(stdout.Bytes(), md2pdf.BundledFontLicenses()) {
		t.Error("--licenses output differs from the bundled licenses")
	}
}

// Without font flags the CLI works on any machine, using the bundled fonts.
func TestRunBundledFontsAndFallbackFlag(t *testing.T) {
	dir, input := writeInput(t)
	for name, args := range map[string][]string{
		"bundled":  {input, filepath.Join(dir, "a.pdf")},
		"fallback": {input, filepath.Join(dir, "b.pdf"), "--fallback", testFont},
	} {
		var stderr bytes.Buffer
		if code := run(args, io.Discard, &stderr); code != 0 {
			t.Errorf("%s: exit %d: %s", name, code, stderr.String())
		}
	}
}

// Library errors already carry the "md2pdf:" prefix; it must appear once.
func TestRunErrorPrefixOnce(t *testing.T) {
	dir, input := writeInput(t)
	var stderr bytes.Buffer
	run([]string{input, filepath.Join(dir, "out.pdf"), "--regular", filepath.Join(dir, "missing.ttf")}, io.Discard, &stderr)
	if got := stderr.String(); strings.Count(got, "md2pdf:") != 1 {
		t.Errorf("stderr = %q, want a single md2pdf: prefix", got)
	}
}

// Images are found next to the Markdown file whatever the working directory,
// and problems are printed as warnings without failing the conversion.
func TestRunImagesRelativeToInputAndWarnings(t *testing.T) {
	dir := t.TempDir()
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pic.png"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(dir, "doc.md")
	if err := os.WriteFile(input, []byte("![ok](pic.png)\n\n![gone](missing.png)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	if code := run([]string{input, filepath.Join(dir, "out.pdf")}, io.Discard, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	got := stderr.String()
	if strings.Contains(got, "pic.png") {
		t.Errorf("pic.png should load relative to the input file: %s", got)
	}
	if !strings.Contains(got, "md2pdf: warning: image \"missing.png\"") {
		t.Errorf("missing image not reported: %q", got)
	}
}

func TestRunTitleFlag(t *testing.T) {
	dir, input := writeInput(t)
	style := filepath.Join(dir, "s.json5")
	if err := os.WriteFile(style, []byte(`{ header: { center: "{title}" }, footer: { center: "{page}/{pages}" } }`), 0o644); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	args := []string{input, filepath.Join(dir, "out.pdf"), "--style", style, "--title", "Custom title"}
	if code := run(args, io.Discard, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
}

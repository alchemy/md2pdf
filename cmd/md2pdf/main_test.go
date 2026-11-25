package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	code := run([]string{"--regular", testFont, input, output, "--mono", testFont}, &stderr)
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
			if code := run(tt.args, &stderr); code != 2 {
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
	code := run([]string{input, output, "--regular", filepath.Join(dir, "missing.ttf")}, &stderr)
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
	code := run([]string{filepath.Join(dir, "nope.md"), filepath.Join(dir, "out.pdf")}, &stderr)
	if code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
}

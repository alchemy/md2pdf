package md2pdf

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoverWindowsTextFontsBeforeSymbolFonts(t *testing.T) {
	for _, regular := range []string{"arial.ttf", "segoeui.ttf"} {
		t.Run(regular, func(t *testing.T) {
			dir := t.TempDir()
			for _, name := range []string{"AcadEref.ttf", regular, "arialbd.ttf", "ariali.ttf", "arialbi.ttf", "consola.ttf"} {
				if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			got := discoverFontsInDirs([]string{dir})
			if got.regular != filepath.Join(dir, regular) {
				t.Fatalf("selected %q instead of %s", got.regular, regular)
			}
			if got.mono != filepath.Join(dir, "consola.ttf") {
				t.Fatalf("missing monospace font: %+v", got)
			}
			if regular == "arial.ttf" && (got.bold == "" || got.italic == "" || got.boldItalic == "") {
				t.Fatalf("missing Arial styles: %+v", got)
			}
		})
	}
}

func TestTryFontRejectsDirectories(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "font.ttf"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", "font.ttf", "missing.ttf"} {
		if got := tryFont(dir, name); got != "" {
			t.Errorf("tryFont(%q) = %q", name, got)
		}
	}
}

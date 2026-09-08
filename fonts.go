package md2pdf

import (
	"os"
	"path/filepath"
	"runtime"
)

// fontCandidate describes a set of font files for a specific font family.
type fontCandidate struct {
	regular, bold, italic, boldItalic, mono string
}

// discoverFonts finds system TTF fonts, returning the first complete candidate found.
func discoverFonts() fontCandidate {
	return discoverFontsInDirs(fontDirs())
}

func discoverFontsInDirs(dirs []string) fontCandidate {

	// Preferred font families in order, with their file names.
	families := []fontCandidate{
		{
			regular:    "NotoSans-Regular.ttf",
			bold:       "NotoSans-Bold.ttf",
			italic:     "NotoSans-Italic.ttf",
			boldItalic: "NotoSans-BoldItalic.ttf",
			mono:       "NotoSansMono-Regular.ttf",
		},
		{
			regular:    "DejaVuSans.ttf",
			bold:       "DejaVuSans-Bold.ttf",
			italic:     "DejaVuSans-Oblique.ttf",
			boldItalic: "DejaVuSans-BoldOblique.ttf",
			mono:       "DejaVuSansMono.ttf",
		},
		{
			regular:    "LiberationSans-Regular.ttf",
			bold:       "LiberationSans-Bold.ttf",
			italic:     "LiberationSans-Italic.ttf",
			boldItalic: "LiberationSans-BoldItalic.ttf",
			mono:       "LiberationMono-Regular.ttf",
		},
		{
			regular:    "arial.ttf",
			bold:       "arialbd.ttf",
			italic:     "ariali.ttf",
			boldItalic: "arialbi.ttf",
			mono:       "consola.ttf",
		},
		{
			regular:    "segoeui.ttf",
			bold:       "segoeuib.ttf",
			italic:     "segoeuii.ttf",
			boldItalic: "segoeuiz.ttf",
			mono:       "consola.ttf",
		},
	}

	for _, fam := range families {
		if found := findFamily(dirs, fam); found.regular != "" {
			return found
		}
	}

	// Last resort: find any .ttf file
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() && filepath.Ext(e.Name()) == ".ttf" {
				return fontCandidate{regular: filepath.Join(dir, e.Name())}
			}
		}
	}

	return fontCandidate{}
}

func findFamily(dirs []string, fam fontCandidate) fontCandidate {
	var result fontCandidate
	for _, dir := range dirs {
		if result.regular == "" {
			if p := tryFont(dir, fam.regular); p != "" {
				result.regular = p
			}
		}
		if result.bold == "" {
			if p := tryFont(dir, fam.bold); p != "" {
				result.bold = p
			}
		}
		if result.italic == "" {
			if p := tryFont(dir, fam.italic); p != "" {
				result.italic = p
			}
		}
		if result.boldItalic == "" {
			if p := tryFont(dir, fam.boldItalic); p != "" {
				result.boldItalic = p
			}
		}
		if result.mono == "" {
			if p := tryFont(dir, fam.mono); p != "" {
				result.mono = p
			}
		}
	}
	return result
}

func tryFont(dir, name string) string {
	if name == "" {
		return ""
	}
	p := filepath.Join(dir, name)
	if info, err := os.Stat(p); err == nil && !info.IsDir() {
		return p
	}
	return ""
}

func fontDirs() []string {
	switch runtime.GOOS {
	case "linux":
		home, _ := os.UserHomeDir()
		dirs := []string{
			"/usr/share/fonts/noto",
			"/usr/share/fonts/TTF",
			"/usr/share/fonts/truetype",
			"/usr/share/fonts/truetype/noto",
			"/usr/share/fonts/truetype/dejavu",
			"/usr/share/fonts/truetype/liberation",
			"/usr/local/share/fonts",
		}
		if home != "" {
			dirs = append(dirs, filepath.Join(home, ".local/share/fonts"))
		}
		return dirs
	case "darwin":
		return []string{
			"/System/Library/Fonts",
			"/Library/Fonts",
			filepath.Join(os.Getenv("HOME"), "Library/Fonts"),
		}
	case "windows":
		return []string{
			filepath.Join(os.Getenv("WINDIR"), "Fonts"),
			filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft", "Windows", "Fonts"),
		}
	default:
		return nil
	}
}

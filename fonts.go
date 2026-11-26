package md2pdf

import (
	"bytes"
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Bundled fonts, used unless other fonts are given:
//   - IBM Plex Sans (regular, bold, italic, bold-italic) for text,
//   - JetBrains Mono for code,
//   - DejaVu Sans as fallback for characters the other fonts lack.
//
// They are compiled into the binary, so output is identical on every system.
//
//go:embed fonts/*.ttf fonts/LICENSE-*.txt
var bundledFonts embed.FS

const (
	bundledRegular    = "fonts/IBMPlexSans-Regular.ttf"
	bundledBold       = "fonts/IBMPlexSans-Bold.ttf"
	bundledItalic     = "fonts/IBMPlexSans-Italic.ttf"
	bundledBoldItalic = "fonts/IBMPlexSans-BoldItalic.ttf"
	bundledMono       = "fonts/JetBrainsMono-Regular.ttf"
	bundledFallback   = "fonts/DejaVuSans.ttf"
)

// BundledFontLicenses returns the license texts of the bundled fonts, which
// must accompany any redistribution of the program.
func BundledFontLicenses() []byte {
	var buf bytes.Buffer
	files, _ := fs.Glob(bundledFonts, "fonts/LICENSE-*.txt")
	for _, f := range files {
		data, _ := bundledFonts.ReadFile(f)
		name := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), "LICENSE-"), ".txt")
		fmt.Fprintf(&buf, "==== %s ====\n\n%s\n", name, bytes.TrimSpace(data))
	}
	return buf.Bytes()
}

// fontSlots lists the font slots in load order.
var fontSlots = []string{"regular", "bold", "italic", "bold-italic", "mono", "fallback"}

// resolveFonts returns the font data for each slot. Explicit font files win;
// otherwise text fonts come from the system (when enabled) or the bundled
// set, code uses the bundled mono font, and the bundled fallback covers
// characters the chosen fonts lack. Slots without data fall back to regular.
func (c *Converter) resolveFonts() (map[string][]byte, error) {
	paths := map[string]string{
		"regular": c.regularFontPath, "bold": c.boldFontPath, "italic": c.italicFontPath,
		"bold-italic": c.boldItalicFontPath, "mono": c.monoFontPath, "fallback": c.fallbackFontPath,
	}
	bundled := map[string]string{}
	userText := paths["regular"] != "" || paths["bold"] != "" || paths["italic"] != "" || paths["bold-italic"] != ""
	switch {
	case userText:
		if paths["regular"] == "" {
			return nil, fmt.Errorf("md2pdf: a regular font is required when bold or italic fonts are given")
		}
	case c.systemFonts:
		found := discoverFonts()
		if found.regular == "" {
			return nil, fmt.Errorf("md2pdf: no system TTF font found; install Noto Sans, DejaVu or Liberation (Arial or Segoe UI on Windows), or drop the system fonts option")
		}
		paths["regular"], paths["bold"], paths["italic"], paths["bold-italic"] =
			found.regular, found.bold, found.italic, found.boldItalic
		if paths["mono"] == "" {
			paths["mono"] = found.mono
		}
	default:
		bundled["regular"], bundled["bold"], bundled["italic"], bundled["bold-italic"] =
			bundledRegular, bundledBold, bundledItalic, bundledBoldItalic
	}
	if paths["mono"] == "" {
		bundled["mono"] = bundledMono
	}
	if paths["fallback"] == "" {
		bundled["fallback"] = bundledFallback
	}

	data := map[string][]byte{}
	for _, slot := range fontSlots {
		var err error
		switch {
		case paths[slot] != "":
			data[slot], err = os.ReadFile(paths[slot])
		case bundled[slot] != "":
			data[slot], err = bundledFonts.ReadFile(bundled[slot])
		}
		if err != nil {
			return nil, fmt.Errorf("md2pdf: loading %s font: %w", slot, err)
		}
	}
	return data, nil
}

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
			if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".ttf") {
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

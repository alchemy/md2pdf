package md2pdf

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif" // register decoders for image.DecodeConfig
	_ "image/jpeg"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/signintech/gopdf"
	"github.com/yuin/goldmark/ast"
)

// pointsPerPixel converts image pixels to points, assuming 96 DPI.
const pointsPerPixel = 72.0 / 96.0

// loadedImage is an image ready to place, with its natural size in points.
type loadedImage struct {
	holder     gopdf.ImageHolder
	data       []byte
	w, h       float64
	normalized bool // data was re-encoded as an 8-bit PNG
}

// loadImage reads a local JPEG, PNG or GIF image. Relative paths are
// resolved against the base directory.
func (r *renderer) loadImage(dest string) (*loadedImage, error) {
	if img, ok := r.images[dest]; ok {
		return img, nil
	}
	if strings.Contains(dest, "://") || strings.HasPrefix(dest, "data:") {
		return nil, errors.New("only local image files are supported")
	}
	path, err := url.PathUnescape(dest) // e.g. "my%20image.png"
	if err != nil {
		path = dest
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(r.baseDir, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("unsupported image format (use PNG, JPEG or GIF)")
	}
	if cfg.Width == 0 || cfg.Height == 0 {
		return nil, fmt.Errorf("empty %s image", format)
	}
	holder, err := gopdf.ImageHolderByBytes(data)
	if err != nil {
		return nil, err
	}
	img := &loadedImage{holder: holder, data: data, w: float64(cfg.Width) * pointsPerPixel, h: float64(cfg.Height) * pointsPerPixel}
	r.images[dest] = img
	return img, nil
}

// drawImage places an image on its own line, scaled down to fit the text
// width and the page height. Images that cannot be loaded are replaced by
// their alt text in brackets, and a warning is reported.
func (r *renderer) drawImage(n *ast.Image) {
	dest := string(n.Destination)
	img, err := r.loadImage(dest)
	if err == nil {
		err = r.placeImage(img)
	}
	if err != nil {
		r.warnf("image %q: %v", dest, err)
		alt := strings.TrimSpace(plainText(r, n))
		if alt == "" {
			alt = dest
		}
		saved := r.saveFont()
		r.setFont(emphasize(saved.style, 1), saved.size)
		r.writeWrappedText("[" + alt + "]")
		r.restoreFont(saved)
	}
}

func (r *renderer) placeImage(img *loadedImage) error {
	left := r.lineStartX()
	right := r.st.Page.Width - r.st.Page.Margins.Right
	maxW := right - left
	maxH := r.st.Page.Height - r.st.Page.Margins.Top - r.st.Page.Margins.Bottom
	scale := min(1, maxW/img.w, maxH/img.h)
	w, h := img.w*scale, img.h*scale

	if r.curX > left+1 {
		r.newLine() // start on a line of its own
	}
	r.ensureSpace(h)
	x := left
	switch r.st.Image.Align {
	case "center":
		x = left + (maxW-w)/2
	case "right":
		x = right - w
	}
	err := r.pdf.ImageByHolder(img.holder, x, r.curY, &gopdf.Rect{W: w, H: h})
	if err != nil && !img.normalized {
		// gopdf rejects some valid images (e.g. 16-bit PNGs): convert to an
		// 8-bit PNG, keeping transparency, and try again.
		if err = img.normalize(); err == nil {
			err = r.pdf.ImageByHolder(img.holder, x, r.curY, &gopdf.Rect{W: w, H: h})
		}
	}
	if err != nil {
		return err
	}
	r.addLink(x, r.curY, w, h)
	r.markQuoteContent(r.curY, r.curY+h)
	if r.onDraw != nil {
		r.onDraw(drawCall{page: r.page, x: x, y: r.curY, top: r.curY, width: w, size: h, slot: "image"})
	}
	// The image fills the current line: text after it starts below it,
	// after a small gap.
	r.curY += max(h, r.lineHeight()) - r.lineHeight() + r.st.Body.ParagraphSpacing/2
	r.curX = right
	return nil
}

// plainText returns the text content of n's inline children.
func plainText(r *renderer, n ast.Node) string {
	var b strings.Builder
	for _, rn := range r.inlineRuns(n, string(FontRegular), r.fontSize, nil) {
		b.WriteString(rn.text)
	}
	return b.String()
}

// normalize re-encodes the image as an 8-bit NRGBA PNG.
func (img *loadedImage) normalize() error {
	img.normalized = true
	src, _, err := image.Decode(bytes.NewReader(img.data))
	if err != nil {
		return err
	}
	dst := image.NewNRGBA(src.Bounds())
	draw.Draw(dst, dst.Bounds(), src, src.Bounds().Min, draw.Src)
	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return err
	}
	holder, err := gopdf.ImageHolderByBytes(buf.Bytes())
	if err != nil {
		return err
	}
	img.holder, img.data = holder, buf.Bytes()
	return nil
}

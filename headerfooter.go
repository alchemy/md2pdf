package md2pdf

import "strconv"

// drawHeadersFooters draws the running header and footer on every page. It
// runs after the whole document is laid out, so {pages} is known; it goes
// back to each page the same way quote bars that cross pages do.
func (r *renderer) drawHeadersFooters() {
	if r.st.Header.empty() && r.st.Footer.empty() {
		return
	}
	saved, current := r.saveFont(), r.page
	r.inFurniture = true
	for p := 1; p <= current; p++ {
		r.page = p
		_ = r.pdf.SetPage(p)
		r.drawPageText(r.st.Header, p, current, true)
		r.drawPageText(r.st.Footer, p, current, false)
	}
	r.page = current
	_ = r.pdf.SetPage(current)
	r.inFurniture = false
	r.restoreFont(saved)
}

// drawPageText draws one header or footer on page p of total.
func (r *renderer) drawPageText(s PageTextStyle, p, total int, header bool) {
	if s.empty() || (p == 1 && !s.FirstPage) {
		return
	}
	pg := r.st.Page
	left, right := pg.Margins.Left, pg.Width-pg.Margins.Right
	box := s.FontSize * r.st.Body.LineHeight
	y, ruleY := pg.Height-pg.Margins.Bottom+s.Spacing, pg.Height-pg.Margins.Bottom+s.Spacing/2
	if header {
		y, ruleY = pg.Margins.Top-s.Spacing-box, pg.Margins.Top-s.Spacing/2
	}

	vars := map[string]string{
		"page": strconv.Itoa(p), "pages": strconv.Itoa(total),
		"title": r.title, "date": r.date,
	}
	r.link, r.raise = "", 0
	r.setBase(string(FontRegular), s.FontSize)
	r.pdf.SetTextColor(s.Color.R, s.Color.G, s.Color.B)
	for _, part := range []struct {
		text  string
		align float64 // 0 left, 0.5 center, 1 right
	}{{s.Left, 0}, {s.Center, 0.5}, {s.Right, 1}} {
		text := expandPlaceholders(part.text, vars)
		if text == "" {
			continue
		}
		w := r.textWidth(text)
		r.drawText(left+(right-left-w)*part.align, y, text)
	}
	r.pdf.SetTextColor(0, 0, 0)

	if s.Rule {
		r.pdf.SetLineWidth(0.5)
		r.setStrokeColor(r.st.Rule.Color)
		r.pdf.Line(left, ruleY, right, ruleY)
		r.pdf.SetStrokeColor(0, 0, 0)
	}
}

// expandPlaceholders replaces {name} with vars[name]; unknown names are kept
// (the style validation rejects them).
func expandPlaceholders(text string, vars map[string]string) string {
	return placeholderRe.ReplaceAllStringFunc(text, func(m string) string {
		if v, ok := vars[m[1:len(m)-1]]; ok {
			return v
		}
		return m
	})
}

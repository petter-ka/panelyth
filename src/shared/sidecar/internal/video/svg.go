package video

import (
	"encoding/xml"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
)

// maxSVGEdge keeps drawings in odd units at a size that can be rendered.
const maxSVGEdge = 8192

// svgSize reads the size an SVG gives itself (width and height, else its
// viewBox), in CSS pixels. ffmpeg reports 100x100 for one with a viewBox only.
func svgSize(path string) (w, h int, err error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	d := xml.NewDecoder(io.LimitReader(f, 1<<20))
	d.Strict = false
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	for {
		t, err := d.Token()
		if err != nil {
			return 0, 0, err
		}
		if root, ok := t.(xml.StartElement); ok {
			w, h = svgRootSize(root)
			return w, h, nil
		}
	}
}

func svgRootSize(root xml.StartElement) (int, int) {
	var w, h, vw, vh float64
	for _, a := range root.Attr {
		switch a.Name.Local {
		case "width":
			w = svgLength(a.Value)
		case "height":
			h = svgLength(a.Value)
		case "viewBox":
			if v := strings.FieldsFunc(a.Value, func(r rune) bool { return r == ',' || r <= ' ' }); len(v) == 4 {
				vw, vh = svgLength(v[2]), svgLength(v[3])
			}
		}
	}
	switch {
	case w > 0 && h > 0:
	case vw <= 0 || vh <= 0:
		w, h = 300, 150 // what CSS gives a picture without a size
	case w > 0:
		h = w * vh / vw
	case h > 0:
		w = h * vw / vh
	default:
		w, h = vw, vh
	}
	if s := maxSVGEdge / math.Max(w, h); s < 1 {
		w, h = w*s, h*s
	}
	return max(int(math.Round(w)), 1), max(int(math.Round(h)), 1)
}

// svgLength is a length in CSS pixels; 0 for a relative one ("100%", "2em").
func svgLength(s string) float64 {
	s = strings.TrimSpace(s)
	unit := 1.0
	for suffix, px := range map[string]float64{"px": 1, "pt": 96.0 / 72, "pc": 16, "mm": 96 / 25.4, "cm": 96 / 2.54, "in": 96} {
		if v, ok := strings.CutSuffix(s, suffix); ok {
			s, unit = v, px
			break
		}
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	return v * unit
}

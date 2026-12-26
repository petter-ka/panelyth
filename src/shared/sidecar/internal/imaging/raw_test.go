package imaging

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
)

func jpegOf(t *testing.T, w, h int, c color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		r, g, b, _ := c.RGBA()
		img.Pix[i] = [4]byte{byte(r >> 8), byte(g >> 8), byte(b >> 8), 255}[i%4]
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// rawFile is a TIFF-like container: an orientation, then parts at offsets.
func rawFile(t *testing.T, name string, orientation int, size int, parts map[int][]byte) string {
	t.Helper()
	b := bytes.Repeat([]byte{0xFF, 0xD8, 0xFF, 0x00}, size/4) // looks like markers everywhere
	head := []byte{'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0, 0x12, 0x01, 3, 0, 1, 0, 0, 0}
	head = binary.LittleEndian.AppendUint16(head, uint16(orientation))
	copy(b, append(head, 0, 0, 0, 0, 0, 0))
	for off, p := range parts {
		copy(b[off:], p)
	}
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRawShowsItsLargestPreview(t *testing.T) {
	small, large := jpegOf(t, 400, 300, color.RGBA{R: 255, A: 255}), jpegOf(t, 1200, 800, color.RGBA{B: 255, A: 255})
	// The large one crosses the boundary between two reads.
	p := rawFile(t, "a.nef", 6, 4<<20, map[int][]byte{100_000: small, rawChunk - 1: large})
	probe, err := DefaultRegistry().ProbeFile(p, "nef")
	if err != nil {
		t.Fatal(err)
	}
	if w, h := probe.DisplaySize(); w != 800 || h != 1200 {
		t.Fatalf("shown at %dx%d, want it turned upright", w, h)
	}
	r, err := Render(probe, 300)
	if err != nil || r.Width != 200 || r.Height != 300 {
		t.Fatalf("rendered %dx%d: %v", r.Width, r.Height, err)
	}
	img, err := DecodeFile(probe)
	if err != nil {
		t.Fatal(err)
	}
	if red, _, blue, _ := img.At(5, 5).RGBA(); red>>8 > 40 || blue>>8 < 200 {
		t.Fatal("not the large preview")
	}
}

func TestRawPreviewAlreadyUpright(t *testing.T) {
	p := rawFile(t, "a.dng", 6, 2<<20, map[int][]byte{4096: jpegOf(t, 600, 900, color.White)})
	probe, err := DefaultRegistry().ProbeFile(p, "dng")
	if err != nil || probe.Orientation != 1 {
		t.Fatalf("orientation %d: %v", probe.Orientation, err)
	}
}

func TestRawWithoutUsablePreview(t *testing.T) {
	p := rawFile(t, "a.orf", 1, 2<<20, map[int][]byte{4096: jpegOf(t, 160, 120, color.White)})
	if _, err := DefaultRegistry().ProbeFile(p, "orf"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("%v", err)
	}
}

func BenchmarkRawPreviewSearch(b *testing.B) {
	// The worst case: 32 MB of sensor data without a preview.
	p := filepath.Join(b.TempDir(), "a.nef")
	data := make([]byte, 32<<20)
	for i := range data {
		data[i] = byte(i * 31 >> 3)
	}
	if err := os.WriteFile(p, data, 0o600); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		_, _ = newRawDecoder().ProbeFile(p, "nef")
	}
}

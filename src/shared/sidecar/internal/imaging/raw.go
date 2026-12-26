package imaging

import (
	"bufio"
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"os"
	"slices"
	"strconv"
	"sync"
)

// Camera RAW files are shown through the JPEG preview the camera stored in
// them, as file managers do: developing the sensor data needs a color
// profile per camera. The preview is found by its markers, which works the
// same in every maker's container.

// CRW, MRW, ERF, DCR, IIQ and GPR are left out: they hold no JPEG preview in this form.
var rawExts = []string{"arw", "sr2", "cr2", "cr3", "nef", "nrw", "dng", "orf", "ori", "pef", "raf", "rw2", "rwl", "srw", "x3f", "kdc"}

const (
	rawChunk = 1 << 20
	// A preview this large ends the search once rawEarly bytes were read:
	// most cameras store it near the start, some at the very end.
	rawGoodEdge = 1600
	rawEarly    = 8 << 20
	// Smaller ones are index thumbnails: worse than saying "unsupported".
	rawMinEdge   = 320
	rawMaxEdge   = 20_000
	rawCacheSize = 256
)

type rawPreview struct {
	off           int64
	width, height int
	orientation   int
}

type rawDecoder struct {
	NoStream
	mu    sync.Mutex
	cache map[string]rawPreview
	order []string
}

func newRawDecoder() *rawDecoder { return &rawDecoder{cache: map[string]rawPreview{}} }

// One per process, so that a picture's tile and its large preview search the file once.
var sharedRaw = newRawDecoder()

func (d *rawDecoder) CanDecode(ext string) bool { return slices.Contains(rawExts, ext) }

func (d *rawDecoder) ProbeFile(path, _ string) (Probe, error) {
	p, err := d.find(path)
	return Probe{Width: p.width, Height: p.height, Orientation: p.orientation}, err
}

func (d *rawDecoder) DecodeFile(p Probe, _ int) (img image.Image, err error) {
	at, err := d.find(p.Path)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p.Path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return safeDecode(stdDecoder{decode: jpeg.Decode}, bufio.NewReaderSize(io.NewSectionReader(f, at.off, 1<<40), 64<<10))
}

func (d *rawDecoder) find(path string) (rawPreview, error) {
	f, err := os.Open(path)
	if err != nil {
		return rawPreview{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return rawPreview{}, err
	}
	key := path + "\x00" + strconv.FormatInt(fi.Size(), 10) + "\x00" + strconv.FormatInt(fi.ModTime().UnixNano(), 10)
	d.mu.Lock()
	p, ok := d.cache[key]
	d.mu.Unlock()
	if ok {
		return p, nil
	}
	if p, err = findRawPreview(f, fi.Size()); err != nil {
		return rawPreview{}, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.cache[key]; !ok {
		d.cache[key] = p
		d.order = append(d.order, key)
		if len(d.order) > rawCacheSize {
			delete(d.cache, d.order[0])
			d.order = d.order[1:]
		}
	}
	return p, nil
}

// findRawPreview returns the largest JPEG stored in r.
func findRawPreview(r io.ReaderAt, size int64) (rawPreview, error) {
	var best rawPreview
	marker := []byte{0xFF, 0xD8, 0xFF}
	// Chunks overlap by the marker's length less one.
	buf := make([]byte, rawChunk+len(marker)-1)
	for base := int64(0); base < size; base += rawChunk {
		n, err := r.ReadAt(buf, base)
		if err != nil && err != io.EOF {
			return rawPreview{}, err
		}
		for i := 0; ; {
			k := bytes.Index(buf[i:n], marker)
			if k < 0 {
				break
			}
			off := base + int64(i+k)
			i += k + len(marker)
			// Sensor data can look like a marker, and RAW data itself can be a
			// lossless JPEG: DecodeConfig turns both down.
			cfg, err := safeConfig(stdDecoder{config: jpeg.DecodeConfig}, io.NewSectionReader(r, off, size-off))
			if err != nil || max(cfg.Width, cfg.Height) < rawMinEdge || max(cfg.Width, cfg.Height) > rawMaxEdge {
				continue
			}
			if cfg.Width*cfg.Height > best.width*best.height {
				best = rawPreview{off: off, width: cfg.Width, height: cfg.Height}
			}
		}
		if base+rawChunk >= rawEarly && max(best.width, best.height) >= rawGoodEdge {
			break
		}
	}
	if best.width == 0 {
		return rawPreview{}, fmt.Errorf("%w: no preview in the RAW file", ErrUnsupported)
	}
	best.orientation = rawOrientation(r, size, best)
	return best, nil
}

// rawOrientation prefers the preview's own EXIF; most cameras note the
// orientation in the RAW file's first directory only.
func rawOrientation(r io.ReaderAt, size int64, p rawPreview) int {
	if o := readJPEGOrientation(io.NewSectionReader(r, p.off, size-p.off)); o != 1 {
		return o
	}
	head := make([]byte, min(size, 256<<10))
	n, _ := r.ReadAt(head, 0)
	head = head[:n]
	if len(head) > 12 && string(head[4:8]) == "ftyp" {
		// CR3: the first directory is in the CMT1 box.
		i := bytes.Index(head, []byte("CMT1"))
		if i < 0 {
			return 1
		}
		head = head[i+4:]
	}
	o := tiffOrientation(head)
	// A preview that is already upright needs no turn.
	if o == 0 || (o >= 5 && p.height > p.width) {
		return 1
	}
	return o
}

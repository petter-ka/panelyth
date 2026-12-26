package video

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
)

var errHEIF = errors.New("video: not a HEIF still picture")

// maxHEIFMeta bounds the meta box: item tables, not pixels.
const maxHEIFMeta = 8 << 20

// heifSize returns the display size of a HEIC or AVIF still picture:
// cropped and turned as its primary item says. ffprobe lists the tiles of a
// picture, not the picture.
func heifSize(path string) (w, h int, err error) {
	meta, err := heifMeta(path)
	if err != nil {
		return 0, 0, err
	}
	return heifMetaSize(meta)
}

// heifAlpha reports a picture whose transparency is a second, gray picture.
func heifAlpha(path string) bool {
	meta, err := heifMeta(path)
	return err == nil && bytes.Contains(meta, []byte("urn:mpeg:mpegB:cicp:systems:auxiliary:alpha"))
}

// heifMeta reads the box with the item tables.
func heifMeta(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var off int64
	for range 64 {
		var head [16]byte
		if _, err := io.ReadFull(io.NewSectionReader(f, off, 16), head[:]); err != nil {
			return nil, errHEIF
		}
		size, skip := int64(binary.BigEndian.Uint32(head[:])), int64(8)
		if size == 1 {
			size, skip = int64(binary.BigEndian.Uint64(head[8:])), 16
		}
		if size < skip || size > 1<<40 {
			return nil, errHEIF
		}
		if string(head[4:8]) == "meta" {
			if size > maxHEIFMeta {
				return nil, errHEIF
			}
			body := make([]byte, size-skip)
			if _, err := io.ReadFull(io.NewSectionReader(f, off+skip, size-skip), body); err != nil {
				return nil, errHEIF
			}
			return body, nil
		}
		off += size
	}
	return nil, errHEIF
}

type heifBox struct {
	kind string
	body []byte
}

func heifBoxes(b []byte) []heifBox {
	var out []heifBox
	for len(b) >= 8 {
		n := int64(binary.BigEndian.Uint32(b))
		if n < 8 || n > int64(len(b)) {
			break
		}
		out = append(out, heifBox{string(b[4:8]), b[8:n]})
		b = b[n:]
	}
	return out
}

func heifFind(boxes []heifBox, kind string) []byte {
	for _, b := range boxes {
		if b.kind == kind {
			return b.body
		}
	}
	return nil
}

func heifMetaSize(meta []byte) (w, h int, err error) {
	if len(meta) < 4 {
		return 0, 0, errHEIF
	}
	boxes := heifBoxes(meta[4:]) // after version and flags
	pitm := heifFind(boxes, "pitm")
	iprp := heifBoxes(heifFind(boxes, "iprp"))
	props := heifBoxes(heifFind(iprp, "ipco"))
	if len(pitm) < 6 {
		return 0, 0, errHEIF
	}
	primary := uint32(binary.BigEndian.Uint16(pitm[4:]))
	if pitm[0] > 0 {
		if len(pitm) < 8 {
			return 0, 0, errHEIF
		}
		primary = binary.BigEndian.Uint32(pitm[4:])
	}
	for _, box := range iprp {
		if box.kind != "ipma" {
			continue
		}
		for _, i := range heifProperties(box.body, primary) {
			if i < 1 || i > len(props) {
				continue
			}
			switch p := props[i-1]; {
			case p.kind == "ispe" && len(p.body) >= 12:
				w, h = int(binary.BigEndian.Uint32(p.body[4:])), int(binary.BigEndian.Uint32(p.body[8:]))
			case p.kind == "clap" && len(p.body) >= 16:
				n := func(at int) int { return int(binary.BigEndian.Uint32(p.body[at:])) }
				if n(4) > 0 && n(12) > 0 {
					w, h = n(0)/n(4), n(8)/n(12)
				}
			case p.kind == "irot" && len(p.body) >= 1:
				if p.body[0]&1 == 1 {
					w, h = h, w
				}
			}
		}
	}
	if w <= 0 || h <= 0 {
		return 0, 0, errHEIF
	}
	return w, h, nil
}

// heifProperties lists an item's property numbers (from 1) in an ipma box.
func heifProperties(b []byte, item uint32) []int {
	if len(b) < 8 {
		return nil
	}
	wideID, wideIndex := b[0] > 0, b[3]&1 == 1
	count := binary.BigEndian.Uint32(b[4:])
	b = b[8:]
	idSize, indexSize := 2, 1
	if wideID {
		idSize = 4
	}
	if wideIndex {
		indexSize = 2
	}
	for ; count > 0 && len(b) > idSize; count-- {
		id := uint32(binary.BigEndian.Uint16(b))
		if wideID {
			id = binary.BigEndian.Uint32(b)
		}
		n := int(b[idSize])
		b = b[idSize+1:]
		if len(b) < n*indexSize {
			return nil
		}
		if id == item {
			out := make([]int, n)
			for i := range out {
				if wideIndex {
					out[i] = int(binary.BigEndian.Uint16(b[i*2:]) & 0x7FFF)
				} else {
					out[i] = int(b[i] & 0x7F)
				}
			}
			return out
		}
		b = b[n*indexSize:]
	}
	return nil
}

package video

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"io/fs"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"panelyth/sidecar/internal/imaging"
	"panelyth/sidecar/internal/media"
)

// Pictures Go has no decoder for are read by the same ffmpeg that makes the
// posters (ADR-0006): the build that ships has a decoder for each of these.
var stillExts = []string{
	"avif", "heic", "heif", "hif", "jxl", "svg", "ico",
	"jp2", "j2k", "j2c", "jpf", "jpx", "jls",
	"psd", "tga", "dds", "pcx", "qoi", "sgi", "dpx",
	"exr", "hdr", "pfm", "ppm", "pgm", "pbm", "pnm", "pam", "xbm", "xpm",
}

// These hold linear light; shown as it is, it is far too dark.
var linearExts = []string{"exr", "hdr", "pfm"}

const (
	heifExts     = "avif heic heif hif"
	linearFilter = "format=gbrp16le,lutrgb=r='pow(val/maxval,1/2.2)*maxval':g='pow(val/maxval,1/2.2)*maxval':b='pow(val/maxval,1/2.2)*maxval'"
	stillTimeout = 60 * time.Second
)

type stillDecoder struct {
	imaging.NoStream
	tools *Tools
}

// Stills is the picture decoder for imaging.SetExternal; nil without ffmpeg.
func (t *Tools) Stills() imaging.FileDecoder {
	if !t.Available() {
		return nil
	}
	return stillDecoder{tools: t}
}

func (d stillDecoder) CanDecode(ext string) bool { return slices.Contains(stillExts, ext) }

func (d stillDecoder) ProbeFile(path, ext string) (imaging.Probe, error) {
	// A file that can't be opened is not a damaged one.
	f, err := os.Open(path)
	if err != nil {
		return imaging.Probe{}, err
	}
	_ = f.Close()
	var w, h int
	err = errHEIF
	switch {
	case ext == "svg":
		if w, h, err = svgSize(path); err != nil {
			return imaging.Probe{}, fmt.Errorf("%w: %v", imaging.ErrCorrupt, err)
		}
	case slices.Contains(strings.Fields(heifExts), ext):
		w, h, err = heifSize(path)
	}
	if errors.Is(err, errHEIF) {
		w, h, err = d.tools.stillSize(path)
	}
	return imaging.Probe{Width: w, Height: h, Orientation: 1}, err
}

// stillSize asks ffprobe; of several pictures (an icon's sizes) ffmpeg takes the largest.
func (t *Tools) stillSize(path string) (w, h int, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	args := append([]string{"-v", "error", "-protocol_whitelist", protocols}, plainName(path)...)
	out, err := run(ctx, t.FFprobe, maxProbeBytes, append(args, "-print_format", "json",
		"-show_entries", "stream=codec_type,width,height", "-i", path)...)
	if ctx.Err() != nil {
		return 0, 0, ErrTimeout
	}
	var pj probeJSON
	if err == nil {
		err = json.Unmarshal(out, &pj)
	}
	if err != nil {
		return 0, 0, fmt.Errorf("%w: %v", imaging.ErrCorrupt, err)
	}
	for _, s := range pj.Streams {
		if s.CodecType == "video" && s.Width*s.Height > w*h {
			w, h = s.Width, s.Height
		}
	}
	return w, h, nil
}

// plainName stops ffmpeg from taking a picture named "a%03d.tga" for a
// numbered sequence. HEIF and icons have readers of their own, which don't.
func plainName(path string) []string {
	if ext := media.Ext(path); !strings.Contains(path, "%") || ext == "ico" || slices.Contains(strings.Fields(heifExts), ext) {
		return nil
	}
	return []string{"-f", "image2", "-pattern_type", "none"}
}

func (d stillDecoder) DecodeFile(p imaging.Probe, fit int) (image.Image, error) {
	ctx, cancel := context.WithTimeout(context.Background(), stillTimeout)
	defer cancel()
	ext := media.Ext(p.Path)
	args := []string{"-nostdin", "-v", "error", "-threads", "2", "-protocol_whitelist", protocols}
	if ext == "svg" {
		// Drawn at the size it is needed, so a small icon is sharp on a large tile.
		w, h := p.Width, p.Height
		if fit > 0 {
			s := float64(fit) / float64(max(w, h))
			w, h = max(int(math.Round(float64(w)*s)), 1), max(int(math.Round(float64(h)*s)), 1)
		}
		args = append(args, "-width", strconv.Itoa(w), "-height", strconv.Itoa(h))
	}
	args = append(args, plainName(p.Path)...)
	args = append(args, "-i", p.Path, "-frames:v", "1", "-an", "-sn", "-dn")
	// No filter for a HEIC: ffmpeg puts its tiles together itself, unless one is named.
	switch {
	case slices.Contains(linearExts, ext):
		args = append(args, "-vf", linearFilter)
	case ext == "avif" && heifAlpha(p.Path):
		args = append(args, "-filter_complex", "[0:v:0][0:v:1]alphamerge")
	}
	args = append(args, "-pix_fmt", "rgba", "-c:v", "pam", "-f", "image2pipe", "pipe:1")
	var img image.Image
	err := runTo(ctx, d.tools.FFmpeg, func(r io.Reader) (err error) {
		img, err = readPAM(r)
		return err
	}, args...)
	switch {
	case ctx.Err() != nil:
		return nil, ErrTimeout
	case img != nil:
		return img, nil // a damaged end still leaves a picture
	case errors.Is(err, fs.ErrNotExist):
		return nil, err
	}
	return nil, fmt.Errorf("%w: %v", imaging.ErrUnsupported, err)
}

// readPAM reads the one format ffmpeg writes here: RGBA with 8 bits.
func readPAM(r io.Reader) (image.Image, error) {
	br := bufio.NewReader(r)
	w, h := 0, 0
	for range 16 {
		line, err := br.ReadString('\n')
		if err != nil {
			return nil, err
		}
		key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch key {
		case "WIDTH":
			w, _ = strconv.Atoi(value)
		case "HEIGHT":
			h, _ = strconv.Atoi(value)
		case "ENDHDR":
			if w <= 0 || h <= 0 || int64(w)*int64(h) > imaging.MaxPixels {
				return nil, fmt.Errorf("%w: %dx%d", imaging.ErrTooLarge, w, h)
			}
			img := image.NewNRGBA(image.Rect(0, 0, w, h))
			if _, err := io.ReadFull(br, img.Pix); err != nil {
				return nil, err
			}
			if img.Opaque() {
				// The same bytes; the pipeline is fastest with this type.
				return &image.RGBA{Pix: img.Pix, Stride: img.Stride, Rect: img.Rect}, nil
			}
			return img, nil
		}
	}
	return nil, errors.New("no picture header")
}

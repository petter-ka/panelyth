package video

import (
	"context"
	"encoding/binary"
	"errors"
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"panelyth/sidecar/internal/imaging"
)

// stillRegistry is a registry with ffmpeg's pictures, as at startup.
func stillRegistry(t *testing.T) (*imaging.Registry, *Tools) {
	t.Helper()
	tl := tools(t)
	imaging.SetExternal(tl.Stills())
	t.Cleanup(func() { imaging.SetExternal(nil) })
	return imaging.DefaultRegistry(), tl
}

func TestStillFormats(t *testing.T) {
	reg, tl := stillRegistry(t)
	dir := t.TempDir()
	// Red at the left, blue at the right: also shows swapped channels.
	const source = "color=red:size=80x90,pad=160:90:0:0:blue"
	want := filepath.Join(dir, "want.png")
	if err := runFF(tl, "-f", "lavfi", "-i", source, "-frames:v", "1", "-pix_fmt", "rgb24", want); err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string][]string{
		"a.avif": {"-c:v", "libaom-av1", "-still-picture", "1", "-cpu-used", "8", "-pix_fmt", "yuv444p"},
		"a.jxl":  {"-c:v", "libjxl"},
		"a.jp2":  {"-c:v", "jpeg2000"},
		"a.tga":  {},
		"a.qoi":  {},
		"a.pcx":  {},
		"a.sgi":  {},
		"a.ppm":  {},
		"a.pam":  {},
		"a.dpx":  {},
		"a.ico":  {"-c:v", "png"},
		// Names ffmpeg could take for a numbered sequence.
		"%03d.tga": {}, "%d.jxl": {"-c:v", "libjxl"}, "%d.ico": {"-c:v", "png"},
	} {
		t.Run(name, func(t *testing.T) {
			made := filepath.Join(dir, "made"+filepath.Ext(name))
			if err := runFF(tl, append(append([]string{"-f", "lavfi", "-i", source, "-frames:v", "1"}, args...), made)...); err != nil {
				t.Skipf("this ffmpeg can't write it: %v", err)
			}
			p := filepath.Join(dir, name)
			if err := os.Rename(made, p); err != nil {
				t.Fatal(err)
			}
			probe, err := reg.ProbeFile(p, filepath.Ext(name)[1:])
			if err != nil || probe.Width != 160 || probe.Height != 90 {
				t.Fatalf("probe %dx%d: %v", probe.Width, probe.Height, err)
			}
			got, err := imaging.DecodeFile(probe)
			if err != nil {
				t.Fatal(err)
			}
			ref, err := reg.ProbeFile(want, "png")
			if err != nil {
				t.Fatal(err)
			}
			img, err := imaging.DecodeFile(ref)
			if err != nil {
				t.Fatal(err)
			}
			if d := distance(t, got, img); d > 6 {
				t.Errorf("%.1f away from the picture", d)
			}
		})
	}
}

// EXR and Radiance hold linear light: middle gray is 0.216 there, not 0.5.
func TestLinearPicturesAreNotDark(t *testing.T) {
	reg, tl := stillRegistry(t)
	p := filepath.Join(t.TempDir(), "gray.pfm")
	if err := runFF(tl, "-f", "lavfi", "-i", "color=black:size=16x16,format=gbrpf32le,geq=r=0.216:g=0.216:b=0.216", "-frames:v", "1", p); err != nil {
		t.Skipf("this ffmpeg can't write it: %v", err)
	}
	probe, err := reg.ProbeFile(p, "pfm")
	if err != nil {
		t.Fatal(err)
	}
	img, err := imaging.DecodeFile(probe)
	if err != nil {
		t.Fatal(err)
	}
	if r, _, _, _ := img.At(8, 8).RGBA(); r>>8 < 120 || r>>8 > 135 {
		t.Fatalf("gray is %d, want about 127", r>>8)
	}
}

func TestAVIFTransparency(t *testing.T) {
	reg, tl := stillRegistry(t)
	p := filepath.Join(t.TempDir(), "alpha.avif")
	if err := runFF(tl, "-f", "lavfi", "-i", "color=red:size=80x40", "-f", "lavfi", "-i", "color=white:size=40x40,format=gray,pad=80:40:0:0:black",
		"-map", "0:v", "-map", "1:v", "-c:v", "libaom-av1", "-still-picture", "1", "-cpu-used", "8", "-frames:v", "1", p); err != nil {
		t.Skipf("this ffmpeg can't write it: %v", err)
	}
	probe, err := reg.ProbeFile(p, "avif")
	if err != nil {
		t.Fatal(err)
	}
	img, err := imaging.DecodeFile(probe)
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, left := img.At(10, 20).RGBA()
	_, _, _, right := img.At(70, 20).RGBA()
	if left>>8 < 250 || right>>8 > 5 {
		t.Fatalf("alpha %d and %d, want 255 and 0", left>>8, right>>8)
	}
}

func TestSVGIsDrawnAtTheSizeNeeded(t *testing.T) {
	reg, _ := stillRegistry(t)
	p := filepath.Join(t.TempDir(), "icon.svg")
	if err := os.WriteFile(p, []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 12"><rect width="12" height="12" fill="#00f"/></svg>`), 0o600); err != nil {
		t.Fatal(err)
	}
	probe, err := reg.ProbeFile(p, "svg")
	if err != nil || probe.Width != 24 || probe.Height != 12 {
		t.Fatalf("probe %dx%d: %v", probe.Width, probe.Height, err)
	}
	r, err := imaging.Render(probe, 256)
	if err != nil {
		t.Skipf("this ffmpeg can't draw SVG: %v", err)
	}
	if r.Width != 256 || r.Height != 128 || r.Format != imaging.FormatPNG {
		t.Fatalf("rendered %dx%d %s", r.Width, r.Height, r.Format)
	}
}

func TestSVGSize(t *testing.T) {
	for doc, want := range map[string][2]int{
		`<svg width="40" height="30">`:                         {40, 30},
		`<svg width="1in" height="72pt">`:                      {96, 96},
		`<svg width="50" viewBox="0 0 200 100">`:               {50, 25},
		`<svg height="50px" viewBox="0,0,200,100">`:            {100, 50},
		`<svg width="100%" height="100%" viewBox="0 0 20 10">`: {20, 10},
		`<svg>`:                               {300, 150},
		`<svg width="100000" height="50000">`: {8192, 4096},
		`<svg width="NaN" height="-4">`:       {300, 150},
		`<?xml version="1.0" encoding="latin1"?><!DOCTYPE svg><!-- x --><svg width="4" height="5">`: {4, 5},
	} {
		p := filepath.Join(t.TempDir(), "a.svg")
		_ = os.WriteFile(p, []byte(doc), 0o600)
		if w, h, err := svgSize(p); err != nil || w != want[0] || h != want[1] {
			t.Errorf("%s: %dx%d %v, want %v", doc, w, h, err, want)
		}
	}
}

// box writes one ISO media box.
func box(kind string, body ...[]byte) []byte {
	out := append(make([]byte, 4), kind...)
	for _, b := range body {
		out = append(out, b...)
	}
	binary.BigEndian.PutUint32(out, uint32(len(out)))
	return out
}

func u32(v ...uint32) (out []byte) {
	for _, n := range v {
		out = binary.BigEndian.AppendUint32(out, n)
	}
	return out
}

func TestHEIFSizeIsThePictureNotATile(t *testing.T) {
	file := func(primary []byte) []byte {
		return append(box("ftyp", []byte("heic")), box("meta", u32(0),
			box("pitm", u32(0), []byte{0, 7}),
			box("iprp",
				box("ipco",
					box("ispe", u32(0, 512, 512)),
					box("ispe", u32(0, 4032, 3024)),
					box("irot", []byte{3}),
					box("clap", u32(300, 1, 200, 1, 0, 1, 0, 1)),
				),
				box("ipma", u32(0, 2), []byte{0, 1, 1, 1}, primary),
			))...)
	}
	for name, c := range map[string]struct {
		props []byte
		w, h  int
	}{
		"plain": {[]byte{0, 7, 1, 2}, 4032, 3024}, "turned": {[]byte{0, 7, 2, 2, 0x83}, 3024, 4032},
		"cropped and turned": {[]byte{0, 7, 3, 2, 0x84, 0x83}, 200, 300},
	} {
		p := filepath.Join(t.TempDir(), "a.heic")
		full := file(c.props)
		_ = os.WriteFile(p, full, 0o600)
		if w, h, err := heifSize(p); err != nil || w != c.w || h != c.h {
			t.Errorf("%s: %dx%d %v", name, w, h, err)
		}
		// Damaged files are turned down, never a crash.
		for n := range full {
			_ = os.WriteFile(p, full[:n], 0o600)
			_, _, _ = heifSize(p)
			broken := append([]byte{}, full...)
			broken[n] ^= 0xFF
			if len(broken) > 24 {
				_, _, _ = heifMetaSize(broken[20:])
			}
		}
	}
}

func TestStillProblems(t *testing.T) {
	if New("", "").Stills() != nil {
		t.Fatal("no decoder without ffmpeg")
	}
	reg, _ := stillRegistry(t)
	p := filepath.Join(t.TempDir(), "bad.avif")
	_ = os.WriteFile(p, []byte("not a picture"), 0o600)
	if _, err := reg.ProbeFile(p, "avif"); !errors.Is(err, imaging.ErrCorrupt) {
		t.Errorf("damaged: %v", err)
	}
	if _, err := reg.ProbeFile(filepath.Join(t.TempDir(), "gone.heic"), "heic"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing: %v", err)
	}
}

// Formats Chromium can't open, as their devices write them.
func TestMoreVideoFormatsPlay(t *testing.T) {
	tl := tools(t)
	for name, args := range map[string][]string{
		"tape.mpg":   {"-c:v", "mpeg2video", "-c:a", "mp2"},
		"dvd.vob":    {"-c:v", "mpeg2video", "-c:a", "ac3", "-f", "vob"},
		"cam.m2ts":   {"-c:v", "mpeg2video", "-c:a", "ac3"},
		"tv.ts":      {"-c:v", "mpeg2video", "-c:a", "mp2"},
		"web.flv":    {"-c:v", "flv1", "-c:a", "libmp3lame", "-ar", "44100"},
		"phone.3gp":  {"-c:v", "mpeg4", "-c:a", "aac"},
		"stream.asf": {"-c:v", "msmpeg4", "-c:a", "wmav2"},
		"film.ogm":   {"-c:v", "libtheora", "-c:a", "libvorbis", "-f", "ogg"},
		"real.rm":    {"-c:v", "rv10", "-c:a", "ac3"},
		"master.mxf": {"-c:v", "mpeg2video", "-c:a", "pcm_s16le", "-ar", "48000"},
	} {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), name)
			if err := runFF(tl, append(append([]string{"-f", "lavfi", "-i", "testsrc2=size=352x288:rate=25:duration=3",
				"-f", "lavfi", "-i", "sine=duration=3", "-pix_fmt", "yuv420p", "-b:v", "2M"}, args...), p)...); err != nil {
				t.Skipf("this ffmpeg can't write it: %v", err)
			}
			info, err := tl.Probe(context.Background(), p, 1, 1)
			if err != nil || info.Height != 288 || !NeedsConversion(filepath.Ext(name)[1:], info.VideoCodec) {
				t.Fatalf("probe: %+v %v", info, err)
			}
			if _, err := tl.Frame(context.Background(), p, time.Second, 160); err != nil {
				t.Errorf("poster: %v", err)
			}
			for _, start := range []string{"", "2"} {
				if out, _ := convert(t, tl, p, start); out.VideoCodec != "vp9" || out.AudioCodec != "opus" || out.DurationMs < 700 {
					t.Errorf("converted from %q: %+v", start, out)
				}
			}
		})
	}
}

// DVD and television pictures are stored narrower than they are shown.
func TestNonSquarePixels(t *testing.T) {
	tl := tools(t)
	p := filepath.Join(t.TempDir(), "wide.mpg")
	if err := runFF(tl, "-f", "lavfi", "-i", "testsrc2=size=720x576:rate=25:duration=2,setsar=64/45", "-c:v", "mpeg2video", "-b:v", "4M", p); err != nil {
		t.Fatal(err)
	}
	info, err := tl.Probe(context.Background(), p, 1, 1)
	if err != nil || info.Width != 1024 || info.Height != 576 {
		t.Fatalf("shown at %dx%d: %v", info.Width, info.Height, err)
	}
	img, err := tl.Frame(context.Background(), p, 0, 512)
	if err != nil || img.Bounds().Size() != (image.Point{X: 512, Y: 288}) {
		t.Fatalf("poster %v: %v", img, err)
	}
}

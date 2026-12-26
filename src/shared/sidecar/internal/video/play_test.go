package video

import (
	"context"
	"image"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"panelyth/sidecar/internal/fixture"
)

// convert runs a PlayCommand as Electron main does and probes what it wrote.
func convert(t *testing.T, tl *Tools, path, start string) (Info, string) {
	t.Helper()
	cmd := tl.PlayCommand(path)
	args := cmd.Args
	if start != "" {
		args = append([]string{cmd.SeekOption, start}, args...)
	}
	out, err := run(context.Background(), cmd.Program, 64<<20, args...)
	if err != nil {
		t.Fatal(err)
	}
	// Through Matroska once more: a WebM written to a pipe has no duration.
	dir := t.TempDir()
	raw, mkv := filepath.Join(dir, "out.webm"), filepath.Join(dir, "out.mkv")
	if err := os.WriteFile(raw, out, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runFF(tl, "-i", raw, "-c", "copy", mkv); err != nil {
		t.Fatal(err)
	}
	info, err := tl.Probe(context.Background(), mkv, int64(len(out)), 1)
	if err != nil {
		t.Fatal(err)
	}
	return info, mkv
}

// distance is the mean difference per channel (0-255) of two frames of one size.
func distance(t *testing.T, a, b image.Image) float64 {
	t.Helper()
	if a.Bounds() != b.Bounds() {
		t.Fatalf("sizes %v and %v", a.Bounds(), b.Bounds())
	}
	sum, n := 0.0, 0
	for y := a.Bounds().Min.Y; y < a.Bounds().Max.Y; y++ {
		for x := a.Bounds().Min.X; x < a.Bounds().Max.X; x++ {
			r1, g1, b1, _ := a.At(x, y).RGBA()
			r2, g2, b2, _ := b.At(x, y).RGBA()
			for _, d := range []float64{float64(r1) - float64(r2), float64(g1) - float64(g2), float64(b1) - float64(b2)} {
				sum += math.Abs(d) / 257
				n++
			}
		}
	}
	return sum / float64(n)
}

// An AVI as Xvid and DivX wrote them: B-frames, so the first packets carry
// no timestamp, and a single keyframe. A seek to the start loses it, and the
// whole video turns gray and blocky.
func TestSingleKeyframeAVIKeepsItsPicture(t *testing.T) {
	tl := tools(t)
	dir := t.TempDir()
	png, avi := filepath.Join(dir, "a.png"), filepath.Join(dir, "xvid.avi")
	// A still picture: later frames bring back nothing a lost keyframe took away.
	if err := runFF(tl, "-f", "lavfi", "-i", "testsrc2=size=320x180", "-frames:v", "1", png); err != nil {
		t.Fatal(err)
	}
	if err := runFF(tl, "-loop", "1", "-i", png, "-t", "4", "-r", "25", "-pix_fmt", "yuv420p",
		"-c:v", "mpeg4", "-q:v", "2", "-bf", "2", "-g", "600", "-sc_threshold", "1000000000", avi); err != nil {
		t.Fatal(err)
	}
	want, err := tl.Frame(context.Background(), png, 0, 320)
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []time.Duration{0, 40 * time.Millisecond, 400 * time.Millisecond, 2 * time.Second} {
		got, err := tl.Frame(context.Background(), avi, at, 320)
		if err != nil {
			t.Fatal(err)
		}
		if d := distance(t, got, want); d > 12 {
			t.Errorf("poster at %v is %.1f away from the picture", at, d)
		}
	}
	for _, start := range []string{"", "2"} {
		_, converted := convert(t, tl, avi, start)
		got, err := tl.Frame(context.Background(), converted, 500*time.Millisecond, 320)
		if err != nil {
			t.Fatal(err)
		}
		if d := distance(t, got, want); d > 12 {
			t.Errorf("converted from %q: %.1f away from the picture", start, d)
		}
	}
}

func TestPlayCommandConvertsForChromium(t *testing.T) {
	tl := tools(t)
	cases := []struct {
		name          string
		spec          fixture.VideoSpec
		width, height int
	}{
		{"xvid.avi", fixture.VideoSpec{Width: 320, Height: 180, Seconds: 3, Codec: "mpeg4", Audio: true}, 320, 180},
		{"old.wmv", fixture.VideoSpec{Width: 320, Height: 180, Seconds: 3, Codec: "wmv2", Audio: true}, 320, 180},
		{"silent.avi", fixture.VideoSpec{Width: 320, Height: 180, Seconds: 3, Codec: "mpeg4"}, 320, 180},
		{"xvid.mkv", fixture.VideoSpec{Width: 320, Height: 180, Seconds: 3, Codec: "mpeg4", Audio: true}, 320, 180},
		{"camera.mov", fixture.VideoSpec{Width: 320, Height: 180, Seconds: 3, Codec: "mjpeg", Audio: true}, 320, 180},
		// Larger than 1080p is reduced, so the conversion keeps up with playback.
		{"large.avi", fixture.VideoSpec{Width: 3840, Height: 2160, Seconds: 3, Codec: "mpeg4"}, 1920, 1080},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := makeVideo(t, tl, c.name, c.spec)
			info, _ := convert(t, tl, p, "")
			audio := ""
			if c.spec.Audio {
				audio = "opus"
			}
			if info.VideoCodec != "vp9" || info.AudioCodec != audio || info.Width != c.width || info.Height != c.height {
				t.Fatalf("converted: %+v", info)
			}
			if info.DurationMs < 2800 || info.DurationMs > 3300 {
				t.Fatalf("duration %d ms, want about 3000", info.DurationMs)
			}
			// Seeking starts the conversion further on.
			if later, _ := convert(t, tl, p, "2"); later.DurationMs < 700 || later.DurationMs > 1400 {
				t.Fatalf("from 2 s: %d ms, want about 1000", later.DurationMs)
			}
		})
	}
}

// Chromium refuses VP9 in full range, which cameras record Motion-JPEG in.
func TestFullRangeVideoIsConvertedToLimited(t *testing.T) {
	tl := tools(t)
	p := filepath.Join(t.TempDir(), "camera.mov")
	if err := runFF(tl, "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25:duration=2", "-c:v", "mjpeg", "-q:v", "2", "-pix_fmt", "yuvj422p", p); err != nil {
		t.Fatal(err)
	}
	_, converted := convert(t, tl, p, "")
	out, err := run(context.Background(), tl.FFprobe, 1<<10, "-v", "error", "-select_streams", "v", "-show_entries", "stream=color_range,pix_fmt", "-of", "csv=p=0", converted)
	if err != nil || strings.TrimSpace(string(out)) != "yuv420p,tv" {
		t.Fatalf("%q: %v", out, err)
	}
	// The picture keeps its brightness.
	want, err := tl.Frame(context.Background(), p, 0, 320)
	if err != nil {
		t.Fatal(err)
	}
	got, err := tl.Frame(context.Background(), converted, 0, 320)
	if err != nil {
		t.Fatal(err)
	}
	if d := distance(t, got, want); d > 12 {
		t.Errorf("%.1f away from the picture", d)
	}
}

func TestPlayCommandNeeds(t *testing.T) {
	for _, c := range []struct {
		ext, codec string
		want       bool
	}{
		{"avi", "h264", true}, {"avi", "", true}, {"wmv", "wmv3", true}, // no demuxer
		{"mkv", "mpeg4", true}, {"mov", "mjpeg", true}, {"mov", "svq3", true}, {"mov", "prores", true}, // no decoder
		{"mp4", "h264", false}, {"mkv", "hevc", false}, {"webm", "vp9", false}, {"mkv", "av1", false},
		{"mkv", "", false}, // not probed, or sound only: Chromium tries
	} {
		if got := NeedsConversion(c.ext, c.codec); got != c.want {
			t.Errorf("%s with %q: %v", c.ext, c.codec, got)
		}
	}
	if New("", "").PlayCommand("a.avi") != nil {
		t.Fatal("no command without ffmpeg")
	}
}

// The conversion must stay well ahead of playback: 10 s of 1080p per operation.
func BenchmarkPlayConversion1080p(b *testing.B) {
	tl := Locate(os.Getenv)
	if !tl.Available() {
		b.Skip("ffmpeg/ffprobe not installed")
	}
	p := filepath.Join(b.TempDir(), "bench.avi")
	if err := fixture.GenerateVideo(tl.FFmpeg, p, fixture.VideoSpec{Width: 1920, Height: 1080, Seconds: 10, Codec: "mpeg4", Audio: true}); err != nil {
		b.Fatal(err)
	}
	cmd := tl.PlayCommand(p)
	for b.Loop() {
		if _, err := run(context.Background(), cmd.Program, 256<<20, cmd.Args...); err != nil {
			b.Fatal(err)
		}
	}
}

package video

// Containers Chromium has no demuxer for, whatever codec they hold.
// Phone clips (3GP) could be read, but their sound (AMR) could not.
var unreadableExts = map[string]bool{
	"avi": true, "divx": true, "wmv": true, "asf": true, "flv": true, "mpg": true, "mpeg": true, "mpe": true,
	"m1v": true, "m2v": true, "vob": true, "ts": true, "mts": true, "m2ts": true, "m2t": true, "3gp": true, "3g2": true,
	"ogm": true, "rm": true, "rmvb": true, "mxf": true, "dv": true, "wtv": true,
}

// Codecs Chromium decodes, as ffprobe names them. HEVC depends on the
// hardware and H.264 on its profile: the player finds out by trying.
var chromiumCodecs = map[string]bool{"h264": true, "hevc": true, "vp8": true, "vp9": true, "av1": true}

// NeedsConversion reports whether a video surely can't play as it is and has
// to go through PlayCommand (ADR-0009). ext is lowercase without the dot;
// codec is "" when unknown, or when there is no picture.
func NeedsConversion(ext, codec string) bool {
	return unreadableExts[ext] || (codec != "" && !chromiumCodecs[codec])
}

// Command is a program to run without a shell.
type Command struct {
	Program string   `json:"program"`
	Args    []string `json:"args"`
	// SeekOption and a number of seconds go before Args to start further on.
	// To start at the beginning they must be left out, not given as 0: AVI
	// files whose first packets have no timestamp (Xvid, DivX) fail a seek to
	// 0 after ffmpeg has already read past the first keyframe, and everything
	// up to the next one is decoded onto a gray picture.
	SeekOption string `json:"seekOption"`
}

// PlayCommand converts a video to WebM (VP9 and Opus) on stdout. Both
// encoders are in the LGPL build that ships (ADR-0018) and faster than real
// time at 1080p, the largest size it writes.
// The reader sets the pace: ffmpeg waits while its output pipe is full.
// Nil when ffmpeg is missing.
func (t *Tools) PlayCommand(path string) *Command {
	if !t.Available() {
		return nil
	}
	return &Command{Program: t.FFmpeg, SeekOption: "-ss", Args: []string{
		"-nostdin", "-v", "error", "-protocol_whitelist", protocols, "-i", path,
		"-map", "0:V:0?", "-map", "0:a:0?", "-sn", "-dn", "-map_metadata", "-1",
		// Television and camcorder pictures are interlaced; others pass through.
		// Chromium can't decode VP9 in full range, as Motion-JPEG cameras record.
		"-vf", "bwdif=mode=send_frame:deint=interlaced,scale=w='min(iw,1920)':h='min(ih,1920)':force_original_aspect_ratio=decrease:force_divisible_by=2:out_range=tv",
		"-c:v", "libvpx-vp9", "-pix_fmt", "yuv420p", "-deadline", "realtime", "-cpu-used", "8",
		"-row-mt", "1", "-tile-columns", "2", "-threads", "4",
		// Constant quality, capped.
		"-crf", "24", "-b:v", "8M",
		// Gaps in the sound (common in AVI) are filled, so it stays in sync.
		"-af", "aresample=async=1", "-c:a", "libopus", "-ac", "2", "-b:a", "160k",
		// Short clusters: the first one leaves ffmpeg after a second of video, not five.
		"-cluster_time_limit", "1000", "-f", "webm", "pipe:1",
	}}
}

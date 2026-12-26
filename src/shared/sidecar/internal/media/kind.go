// Package media classifies directory entries. Detection at scan time is by
// extension only (ADR-0015); content sniffing happens lazily in Stage 02.
package media

import "strings"

// Kind is stored in entries.kind. Values are part of the index schema.
// File and Link exist since the index stores every entry (ADR-0026): the
// viewer's media scope never returns them.
type Kind int

const (
	KindDir   Kind = 0
	KindImage Kind = 1
	KindVideo Kind = 2
	KindFile  Kind = 3 // any other regular file
	KindLink  Kind = 4 // symlink, junction or mount point; never followed
)

// IsMedia reports whether k is an image or a video.
func (k Kind) IsMedia() bool { return k == KindImage || k == KindVideo }

func (k Kind) String() string {
	switch k {
	case KindDir:
		return "dir"
	case KindImage:
		return "image"
	case KindVideo:
		return "video"
	case KindFile:
		return "file"
	case KindLink:
		return "link"
	}
	return "unknown"
}

// ParseKind is the inverse of String for protocol input.
func ParseKind(s string) (Kind, bool) {
	switch s {
	case "dir":
		return KindDir, true
	case "image":
		return KindImage, true
	case "video":
		return KindVideo, true
	case "file":
		return KindFile, true
	case "link":
		return KindLink, true
	}
	return 0, false
}

// BRS §6.
var byExt = map[string]Kind{
	"jpg": KindImage, "jpeg": KindImage, "jpe": KindImage, "jfif": KindImage,
	"png": KindImage, "apng": KindImage, "webp": KindImage, "gif": KindImage, "bmp": KindImage,
	"tif": KindImage, "tiff": KindImage, "mpo": KindImage,
	// Read by ffmpeg (internal/video, still.go).
	"avif": KindImage, "heic": KindImage, "heif": KindImage, "hif": KindImage, "jxl": KindImage,
	"svg": KindImage, "ico": KindImage,
	"jp2": KindImage, "j2k": KindImage, "j2c": KindImage, "jpf": KindImage, "jpx": KindImage, "jls": KindImage,
	"psd": KindImage, "tga": KindImage, "dds": KindImage, "pcx": KindImage, "qoi": KindImage, "sgi": KindImage, "dpx": KindImage,
	"exr": KindImage, "hdr": KindImage, "pfm": KindImage,
	"ppm": KindImage, "pgm": KindImage, "pbm": KindImage, "pnm": KindImage, "pam": KindImage, "xbm": KindImage, "xpm": KindImage,
	// Camera RAW, through the preview inside (internal/imaging, raw.go).
	"arw": KindImage, "sr2": KindImage, "cr2": KindImage, "cr3": KindImage, "nef": KindImage, "nrw": KindImage,
	"dng": KindImage, "orf": KindImage, "ori": KindImage, "pef": KindImage, "raf": KindImage, "rw2": KindImage,
	"rwl": KindImage, "srw": KindImage, "x3f": KindImage, "kdc": KindImage,
	"mp4": KindVideo, "m4v": KindVideo, "webm": KindVideo, "mov": KindVideo, "mkv": KindVideo,
	// Not played by Chromium itself: converted while they play (internal/video, ADR-0009).
	"avi": KindVideo, "divx": KindVideo, "wmv": KindVideo, "asf": KindVideo, "flv": KindVideo, "f4v": KindVideo,
	"mpg": KindVideo, "mpeg": KindVideo, "mpe": KindVideo, "m1v": KindVideo, "m2v": KindVideo, "vob": KindVideo,
	"m2ts": KindVideo, "m2t": KindVideo, "3gp": KindVideo, "3g2": KindVideo, "ogv": KindVideo, "ogm": KindVideo,
	"rm": KindVideo, "rmvb": KindVideo, "mxf": KindVideo, "dv": KindVideo, "wtv": KindVideo, "qt": KindVideo,
}

// Ext returns the lowercase extension without the dot ("" if none).
func Ext(name string) string {
	i := strings.LastIndexByte(name, '.')
	if i <= 0 || i == len(name)-1 {
		return ""
	}
	return strings.ToLower(name[i+1:])
}

// Classify reports the media kind of a file name, or ok=false if the file is
// not a supported media file.
func Classify(name string) (kind Kind, ext string, ok bool) {
	ext = Ext(name)
	kind, ok = byExt[ext]
	return kind, ext, ok
}

// minStreamSize: no TypeScript source is this large, and a second of video is.
const minStreamSize = 512 << 10

// ClassifyFile is Classify for a file whose size is known. ".ts" and ".mts"
// are camcorder and television recordings, and also TypeScript sources. A
// recording is made of packets of 188 or 192 bytes, so its size tells them
// apart without opening the file; the name alone says "not media".
func ClassifyFile(name string, size int64) (kind Kind, ext string, ok bool) {
	kind, ext, ok = Classify(name)
	if !ok && (ext == "ts" || ext == "mts") && size >= minStreamSize && (size%188 == 0 || size%192 == 0) {
		return KindVideo, ext, true
	}
	return kind, ext, ok
}

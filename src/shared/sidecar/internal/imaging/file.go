package imaging

import (
	"image"
	"io"
	"sync/atomic"
)

// FileDecoder reads formats that need the whole file rather than a stream:
// camera RAW (raw.go) and everything ffmpeg reads (internal/video, ADR-0006).
type FileDecoder interface {
	Decoder
	// ProbeFile returns size and orientation; Path and Decoder are filled in by the registry.
	ProbeFile(path, ext string) (Probe, error)
	// DecodeFile decodes the picture. fit is the long edge it is needed at,
	// 0 for full size; only a vector format makes use of it.
	DecodeFile(p Probe, fit int) (image.Image, error)
}

// OtherFormat is the decoder family of every format the editor cannot write
// and that has no metadata reader.
const OtherFormat = "other"

// NoStream is embedded by a FileDecoder: it has no use for the stream methods.
type NoStream struct{}

func (NoStream) Name() string                           { return OtherFormat }
func (NoStream) Config(io.Reader) (image.Config, error) { return image.Config{}, ErrUnsupported }
func (NoStream) Decode(io.Reader) (image.Image, error)  { return nil, ErrUnsupported }

var external atomic.Pointer[FileDecoder]

// SetExternal adds the decoder that depends on a program found at startup
// to every registry; nil removes it. Its formats are then unsupported.
func SetExternal(d FileDecoder) {
	if d == nil {
		external.Store(nil)
		return
	}
	external.Store(&d)
}

func decodeAt(p Probe, fit int) (image.Image, error) {
	if fd, ok := p.Decoder.(FileDecoder); ok {
		return fd.DecodeFile(p, fit)
	}
	return DecodeFile(p)
}

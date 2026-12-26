# ADR-0006 — Decoder Abstraction

## Status

Accepted

## Decision

Create a Go decoder interface independent from the UI and index schema.

Conceptual interface:

```go
type Decoder interface {
    CanDecode(ctx context.Context, path string) bool
    DecodeThumbnail(ctx context.Context, path string, profile PreviewProfile) (PreviewResult, error)
    DecodePreview(ctx context.Context, path string, profile PreviewProfile) (PreviewResult, error)
    ReadMetadata(ctx context.Context, path string) (ImageMetadata, error)
}
```

## Implementation note (Stage 02)

The interface is realized as `imaging.Decoder` (`CanDecode`, `Config`, `Decode`) behind an `imaging.Registry`,
with a two-step pipeline: `ProbeFile` (header, EXIF orientation, used for memory budgeting) and `Render`
(decode, box + Catmull-Rom downscale, orient, encode). Metadata extraction beyond dimensions/orientation is
deferred to Stage 05/07.

## MVP

Implement the simplest reliable decoder path for the core formats required by the stage.

## Extensibility

The architecture must support adding AVIF, HEIF/HEIC and RAW without changing React components or cache semantics.

## Amendment: AVIF, HEIC, RAW and other formats (2026-12-26, owner request)

Two decoders work on the file rather than on a stream (`imaging.FileDecoder`), and both belong to the family `other`:

- **ffmpeg** (`internal/video/still.go`), the build already shipped for posters (ADR-0018), so no new library: AVIF, HEIC/HEIF,
  JPEG XL, JPEG 2000, JPEG-LS, SVG, ICO, PSD, TGA, DDS, PCX, QOI, SGI, DPX, EXR, Radiance HDR, PNM/PAM/PFM, XBM and XPM. It is
  added to every registry at startup (`imaging.SetExternal`) and writes one RGBA picture to a pipe. Without ffmpeg these
  have no preview, and nothing is recorded, so they get one once it is installed.
  - The size of a HEIC or AVIF comes from its own item tables (`heif.go`): ffprobe reports the tiles of a phone picture,
    not the picture. An SVG is measured in Go and drawn at the size it is needed.
  - No `-vf` on a HEIC: ffmpeg joins the tiles itself only when no filter is named. EXR, HDR and PFM hold linear light and
    are brought to display gamma; DPX and the rest are shown as stored.
  - ffmpeg may open files and pipes only (`-protocol_whitelist`), for videos too.
- **Camera RAW** (`imaging/raw.go`, pure Go): the largest JPEG preview stored in ARW, SR2, CR2, CR3, NEF, NRW, DNG, ORF, ORI, PEF,
  RAF, RW2, RWL, SRW, X3F and KDC, turned as the file says. The sensor data is not developed. A file without a preview
  of at least 320 px is "unsupported" (some DNG; CRW, DCR, ERF, MRW, IIQ and GPR are not listed for that reason).

AVIF, SVG and ICO also show the original when zoomed, since Chromium reads them; the others show the viewer-fit preview.
The editor opens all of them and saves as another format, like WebP. Not covered: EPS, AI, EMF, WMF and XCF.

Measured (i9-13900K): 35-60 ms for a small picture, about 270 ms for a 12 MP iPhone HEIC, 20-330 ms for RAW; searching a
32 MB RAW file without a preview takes 10 ms once it is in the file cache.

## Packaging rule

If a decoder depends on native libraries, package the correct library per target OS/CPU architecture and test it in packaged builds.

Do not assume a codec is available merely because it works on the developer machine.

package app

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"panelyth/sidecar/internal/archive"
	"panelyth/sidecar/internal/imaging"
	"panelyth/sidecar/internal/index"
	"panelyth/sidecar/internal/media"
	"panelyth/sidecar/internal/remote"
	"panelyth/sidecar/internal/rpc"
	"panelyth/sidecar/internal/video"
)

// mimeByExt covers the indexed media extensions (internal/media).
var mimeByExt = map[string]string{
	"jpg": "image/jpeg", "jpeg": "image/jpeg", "jpe": "image/jpeg", "jfif": "image/jpeg",
	"png": "image/png", "apng": "image/apng", "gif": "image/gif", "webp": "image/webp", "bmp": "image/bmp",
	"tif": "image/tiff", "tiff": "image/tiff",
	"mp4": "video/mp4", "m4v": "video/mp4", "webm": "video/webm", "mov": "video/quicktime", "mkv": "video/x-matroska",
	"avi": "video/x-msvideo", "wmv": "video/x-ms-wmv", "3gp": "video/3gpp", "ogv": "video/ogg", "qt": "video/quicktime", "f4v": "video/mp4",
	"mpo": "image/jpeg", "avif": "image/avif", "svg": "image/svg+xml", "ico": "image/x-icon", "heic": "image/heic", "heif": "image/heif", "jxl": "image/jxl",
}

// browserImage lists formats Chromium displays natively; others (TIFF) are
// shown through the viewer-fit preview only.
var browserImage = map[string]bool{"jpg": true, "jpeg": true, "jpe": true, "jfif": true, "png": true, "gif": true, "webp": true, "bmp": true,
	"avif": true, "svg": true, "ico": true, "mpo": true, "apng": true}

// MaxOriginalPixels caps originals handed to Chromium (ARCHITECTURE-ANALYSIS
// M9); larger images are viewed through viewer-fit.
const MaxOriginalPixels = 50_000_000

// resolveProbeWait bounds the video probe in media.resolve. The probe only
// adds size, duration and codec names; playback must not wait for it behind
// the posters' probes or a drive that is waking up, and main gives the whole
// call 10 s. A probe cut short is not cached, so the next open asks again.
const resolveProbeWait = 3 * time.Second

type (
	mediaResolveParams struct {
		EntryID int64 `json:"entryId"`
	}
	// Returned to Electron main only; the renderer never sees the path.
	mediaResolveResult struct {
		Path      string `json:"path"`
		Kind      string `json:"kind"`
		Mime      string `json:"mime"`
		SizeBytes int64  `json:"sizeBytes"`
		Width     int    `json:"width"`
		Height    int    `json:"height"`
		// Original is true when the renderer may load the original file.
		Original bool `json:"original"`
		// Videos (ffprobe, ADR-0018); 0 / "" when unknown or ffprobe is missing.
		DurationMs int64  `json:"durationMs"`
		VideoCodec string `json:"videoCodec"`
		AudioCodec string `json:"audioCodec"`
		// Convert turns a video into one Chromium plays: main streams the
		// command's output. Null for images, and without ffmpeg.
		Convert *video.Command `json:"convert"`
		// NeedsConversion is true when the file itself surely can't play;
		// otherwise Convert is for when Chromium turns the file down.
		NeedsConversion bool `json:"needsConversion"`
	}
)

// fileResolveResult is returned to Electron main only (Stage C05): the
// commander's lister and quick view read any file's bytes through a token.
type fileResolveResult struct {
	Path      string `json:"path"`
	Kind      string `json:"kind"`
	Mime      string `json:"mime"`
	SizeBytes int64  `json:"sizeBytes"`
}

func (s *indexService) registerMedia(srv *rpc.Server) {
	reg := imaging.DefaultRegistry()
	rpc.Register(srv, "media.resolve", func(ctx context.Context, p mediaResolveParams) (mediaResolveResult, error) {
		return s.mediaResolve(ctx, reg, p)
	})
	rpc.Register(srv, "file.resolve", s.fileResolve)
}

// fileResolve validates that an indexed entry is a readable regular file
// (any kind; a link counts when its target is a file) and returns what main
// needs to serve it read-only. Folders are refused.
func (s *indexService) fileResolve(ctx context.Context, p mediaResolveParams) (fileResolveResult, error) {
	if remote.IsID(p.EntryID) {
		return s.remoteFileResolve(ctx, p.EntryID)
	}
	if archive.IsID(p.EntryID) {
		return s.archiveFileResolve(ctx, p.EntryID)
	}
	paths, err := s.store.EntryPaths(ctx, []int64{p.EntryID})
	if err != nil {
		return fileResolveResult{}, dbError(err)
	}
	if len(paths) == 0 || paths[0].Path == "" {
		return fileResolveResult{}, rpc.NewError(rpc.CodeNotFound, "not in the index")
	}
	e := paths[0]
	if e.Kind == media.KindDir {
		return fileResolveResult{}, rpc.NewError(rpc.CodeInvalidArgument, "a folder has no contents to view")
	}
	fi, err := os.Stat(e.Path)
	if err != nil {
		return fileResolveResult{}, statError(err, "file")
	}
	if !fi.Mode().IsRegular() {
		return fileResolveResult{}, rpc.NewError(rpc.CodeInvalidArgument, "not a regular file")
	}
	mime := "application/octet-stream"
	if e.Kind.IsMedia() {
		if m, ok := mimeByExt[media.Ext(filepath.Base(e.Path))]; ok {
			mime = m
		}
	}
	return fileResolveResult{Path: e.Path, Kind: e.Kind.String(), Mime: mime, SizeBytes: fi.Size()}, nil
}

// mediaResolve validates that the entry is an indexed image or video that
// still exists, and returns what Electron main needs to serve it.
func (s *indexService) mediaResolve(ctx context.Context, reg *imaging.Registry, p mediaResolveParams) (mediaResolveResult, error) {
	var src index.Source
	if archive.IsID(p.EntryID) || remote.IsID(p.EntryID) {
		// An image or video inside an archive or on a server: its temporary copy.
		f, err := s.fileResolve(ctx, p)
		if err != nil {
			return mediaResolveResult{}, err
		}
		kind, ok := media.ParseKind(f.Kind)
		if !ok || !kind.IsMedia() {
			return mediaResolveResult{}, rpc.NewError(rpc.CodeNotFound, "not an image or video")
		}
		src = index.Source{Path: f.Path, Kind: kind, Ext: media.Ext(f.Path)}
	} else {
		srcs, err := s.store.Sources(ctx, []int64{p.EntryID})
		if err != nil {
			return mediaResolveResult{}, dbError(err)
		}
		found, ok := srcs[p.EntryID]
		if !ok {
			return mediaResolveResult{}, rpc.NewError(rpc.CodeNotFound, "not an indexed image or video")
		}
		src = found
	}
	fi, err := os.Stat(src.Path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return mediaResolveResult{}, rpc.NewError(rpc.CodeNotFound, "file no longer exists")
	case errors.Is(err, fs.ErrPermission):
		return mediaResolveResult{}, rpc.NewError(rpc.CodePermissionDenied, "no permission to read this file")
	case err != nil:
		return mediaResolveResult{}, rpc.NewError(rpc.CodeInvalidPath, err.Error())
	}
	res := mediaResolveResult{Path: src.Path, Kind: src.Kind.String(), Mime: mimeByExt[src.Ext], SizeBytes: fi.Size()}
	if src.Kind == media.KindImage {
		// Header probe (~1 ms): display dimensions after EXIF orientation.
		if probe, perr := reg.ProbeFile(src.Path, src.Ext); perr == nil {
			res.Width, res.Height = probe.DisplaySize()
			res.Original = browserImage[src.Ext] && probe.Pixels() <= MaxOriginalPixels
		} else if errors.Is(perr, imaging.ErrUnsupported) {
			return res, rpc.NewError(rpc.CodeUnsupportedMedia, "this image format can't be shown")
		} else if !errors.Is(perr, imaging.ErrTooLarge) {
			return res, rpc.NewError(rpc.CodeCorruptMedia, "image cannot be read")
		}
		return res, nil
	}
	// Videos play through Chromium, from the original file or, where it can't
	// read that, from a conversion made while it plays. The probe adds
	// size, duration and codec names for the player and its error messages.
	res.Original = true
	res.Convert = s.video.PlayCommand(src.Path)
	res.NeedsConversion = video.NeedsConversion(src.Ext, "")
	pctx, cancel := context.WithTimeout(ctx, resolveProbeWait)
	info, err := s.video.Probe(pctx, src.Path, fi.Size(), fi.ModTime().UnixNano())
	cancel()
	switch {
	case errors.Is(err, video.ErrCorrupt):
		return res, rpc.NewError(rpc.CodeCorruptMedia, "video cannot be read")
	case err != nil:
		// No ffprobe, timeout or cancelled: Chromium still gets to try.
		return res, nil
	}
	res.Width, res.Height, res.DurationMs = info.Width, info.Height, info.DurationMs
	res.VideoCodec, res.AudioCodec = info.VideoCodec, info.AudioCodec
	res.NeedsConversion = video.NeedsConversion(src.Ext, info.VideoCodec)
	return res, nil
}

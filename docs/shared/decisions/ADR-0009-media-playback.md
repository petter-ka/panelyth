# ADR-0009 — Local Video Playback

## Status

Accepted

Amended 2026-10-05 (ADR-0027, proposed): for the commander's app view, the token protocol also serves non-media files,
read-only, for the lister and quick view.

## Decision

Use Electron/Chromium media capabilities for local video playback where supported. Go owns discovery, metadata and cached poster generation.

## Implementation note (Stage 04)

`panelyth-media://m/<token>` exists: 128-bit random tokens in a bounded LRU in Electron main map to paths validated by
the sidecar (`media.resolve`, callable by main only); responses stream with HTTP Range (206). Stage 04 uses it for
image originals; Stage 06 adds video. `media.open` (renderer) returns only the token URL, never a path.

## Implementation note (Stage 06)

- Videos always get a token URL. `media.resolve` adds `durationMs`, `videoCodec` and `audioCodec` from ffprobe
  (ADR-0018), or zero/empty values without it. A file ffprobe can't read is `CORRUPT_MEDIA`.
- The preview pane plays the original in a `<video preload="metadata">` from the token URL. Seeking uses HTTP Range
  (206), so no media bytes cross IPC. Leaving the item removes `src` and calls `load()`, which releases the decoder and
  the stream.
- Unsupported states are explicit. A media error 3/4 (decode, unsupported source) is "can't be played here", with the
  codec name and **Open with default app**. When metadata loads with `videoWidth` 0 although ffprobe saw a video
  stream, Chromium is playing only the audio of a video codec it can't decode, so playback stops and the same state is
  shown. Error 2 (network: moved or unreadable) offers **Try again**. `CORRUPT_MEDIA` shows "damaged".
- Full screen is element full screen on the player. The session permission handler allows only `fullscreen`, and only
  for the app's own origin; everything else is still denied.

## Amendment: the app's own trouble is not the file's (2026-10-18, owner request)

"Can't be played here — Open with default app" showed far more often than files were unplayable. A sample of the
owner's library (683 videos played in the app's Chromium) found 94 % playing, about 3 % that Chromium can't decode
(Motion-JPEG, SVQ3 and MPEG-4 Part 2 video) and 3 % playing without sound (AC-3, DTS, E-AC-3 and MP2 audio). The rest
of the messages came from errors of the app itself: `media.open` failing with `TIMEOUT`, `BUSY`, `SIDECAR_UNAVAILABLE`
or `CANCELLED` (the sidecar still starting, a drive spinning up, the ffprobe slots taken by posters) was mapped to
"unsupported", and the failure was kept for that file for the rest of the session.

- Only `UNSUPPORTED_MEDIA` and media errors 3 and 4 say "can't be played here". The app's own failures are a fourth
  state, **unavailable** ("This video can't be opened right now", with **Try again**), and so is media error 1
  (aborted).
- `requestMedia` (`viewerImages.ts`) asks again after 1 s and 3 s on those codes, staying in the loading state, and
  never keeps a failure for the next look at the file.
- `media.resolve` waits at most 3 s for the video probe (`resolveProbeWait`): the probe only adds size, duration and
  codec names, and main gives the whole call 10 s. A probe cut short is not cached.

## Amendment: AVI and WMV are converted while they play (2026-12-26, owner request)

Chromium has no demuxer for AVI and WMV, so these files were not listed as videos at all. They are now videos
(`internal/media`), get posters like the others (ADR-0018), and play through ffmpeg.

- `media.resolve` adds `convert`: the ffmpeg command, built in Go (`video.PlayCommand`), returned to main only. It is
  null without ffmpeg; the player then says "can't be played here", as before. The renderer learns only
  `converted: true`.
- Main runs the command when the token URL is loaded with `?t=<seconds>` and streams its output as the response (`convertedMedia.ts`):
  WebM with VP9 and Opus, at most 1920 px on the long edge. Both encoders are in the LGPL build. No file is written, and
  no bytes cross IPC. ffmpeg waits while nobody reads, so a paused video stops converting.
- Bounded: one conversion per token, four in all. One ends when its response is closed, when the player seeks, and with
  the app. Selecting a video starts none (`preload="none"` until the first play).
- The stream has no length and no ranges. The length comes from ffprobe, and seeking loads `url?t=<seconds>`, a new
  conversion from there, 200 ms after the last move of the slider. Repeat and resume work the same way.
- **Never `-ss 0`.** In AVI files whose first packets have no timestamp (Xvid and DivX with B-frames), a seek to the first
  half second fails after ffmpeg has read past the first keyframe, and the picture stays gray and blocky. A start
  under 1 s is the beginning, without a seek; posters that early are decoded up to, not seeked to.
- Measured (i9-13900K): 10 s of 1080p converts in about 1.3 s; the first data after a seek in a 10-minute file comes
  after 0.2-0.3 s. A file whose sound ends long before its picture takes seconds to seek past that point.

### Extended to every video Chromium can't play (2026-12-26, owner request)

- **Known beforehand** (`needsConversion`, the renderer's `converted`): AVI and WMV, and any video codec other than H.264,
  HEVC, VP8, VP9 and AV1 (MPEG-4 Part 2, Motion-JPEG, SVQ3, ProRes and so on in MP4, MOV and MKV). Only the conversion is
  loaded.
- **Found out by trying** (`convertible`): every other video carries the command too. When Chromium turns the file down
  (media error 3 or 4, or sound without a picture), the player loads the conversion from the same position, playing if it
  was. This covers HEVC without hardware support, unusual H.264 profiles and files with the wrong extension.
- **More containers** Chromium can't open are listed as videos and always converted: ASF, DivX, FLV, MPEG-1/2 (`mpg`, `mpeg`, `mpe`,
  `m1v`, `m2v`, `vob`), transport streams (`ts`, `mts`, `m2ts`, `m2t`), 3GP/3G2 (their AMR sound), OGM, RealMedia, MXF, DV and WTV.
  OGV, F4V and QT play from the file where Chromium can.
- `.ts` and `.mts` are also TypeScript. They count as videos from 512 KiB, when the size is a multiple of the packet
  (188 or 192 bytes); inside archives and on servers, where only the name is looked at, they stay files.
- Interlaced pictures are deinterlaced, and pictures with non-square pixels (DVD, DV) get their display width, in posters
  too. Full-range video (Motion-JPEG cameras) is converted to limited range: Chromium fails to decode VP9 otherwise.
- "Can't be played here" is left for videos the conversion can't play either, and for systems without ffmpeg.
- Not converted: videos that play without sound (AC-3, DTS, E-AC-3 or MP2 audio). Their picture plays from the file at
  full quality, which a conversion would reduce.

## Implementation note (Stage C05)

`file.open` (commander only) mints tokens for any file kind, bound to the commander's origin; the scheme is
registered with `corsEnabled`, answers `OPTIONS` preflights for `Range`, and only the commander's CSP may `fetch()`
it. The lister and quick view read 64 KiB chunks with Range (a 4 MiB LRU per open file). `ImageViewer` and
`VideoPlayer` moved to `src/shared/media-ui` and serve both apps (ADR-0025).

## Rules

- video bytes do not flow through normal RPC
- media URLs are validated/controlled
- poster frames are cache-backed
- unsupported codec/container states are handled explicitly

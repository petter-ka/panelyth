import type { Thumb } from "@panelyth/contracts"
import {
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
  type RefObject,
} from "react"
import {
  formatTime,
  problemFromCode,
  problemFromMediaError,
  SEEK_STEP_S,
  setLoop,
  setMuted,
  setVolume,
  unsupportedDetail,
  useVideoPrefs,
  VOLUME_STEP,
  type VideoProblem,
} from "./video"
import { retry, useViewerImage, type FitLane } from "./viewerImages"
import {
  ExitFullscreenIcon,
  FullscreenIcon,
  MuteIcon,
  PauseIcon,
  PlayIcon,
  RepeatIcon,
  VideoGlyph,
  VolumeIcon,
} from "./icons"
import { mediaPort } from "./port"
import { useIdle } from "./useIdle"
import { flushResume, readResume, recordResume, usablePoint, type ResumePoint } from "./resume"
import { t } from "@panelyth/i18n"
import { LoadingIndicator } from "@panelyth/ui"

/** While playing, the position is saved about this often. */
const RESUME_SAVE_EVERY_MS = 15_000

/** Converted videos: seeking starts a new conversion, once the slider or a held key rests. */
const RESTART_DELAY_MS = 200
/** The last start position is this far before the end, so there is something to show. */
const RESTART_END_MARGIN_S = 1
/** Closer to the beginning than this, it starts there: a seek so early can lose the first keyframe. */
const RESTART_MIN_S = 1

interface VideoPlayerProps {
  entryId: number
  name: string
  /** The tile's poster, shown until the sharper pane poster is decoded. */
  placeholder: Thumb | null
  /** Changes when the user asked to play this video (Enter / double-click). */
  playToken: number | null
  /** With playToken: also enter full screen (double-click on the tile). */
  playFullscreen?: boolean
  /** Use the app's full viewport overlay when native fullscreen is unavailable. */
  appFullscreen?: boolean
  /** Leaves the app-level fullscreen surface. */
  onExitFullscreen?: () => void
  /**
   * The host owns full screen (the media window, which leaves it for a
   * smaller window): the button and F go back with this out of full screen,
   * and Esc is left to the host.
   */
  onEnterFullscreen?: () => void
  /** Replaces the double-click fullscreen toggle (the media window closes instead). */
  onDoubleClick?: () => void
  /** Preview lane for Try again (the viewer's preview pane by default). */
  lane?: FitLane
  /** Full screen: the controls hid after the mouse rested (the media window hides its header too). */
  onIdleChange?: (idle: boolean) => void
  /** True while the pointer is on the media window's header: nothing hides then. */
  chromeHover?: RefObject<boolean>
}

const control =
  "flex size-7 shrink-0 items-center justify-center rounded-md text-text enabled:hover:bg-raised disabled:text-muted"

/**
 * Local video playback (Stage 06, ADR-0009). Chromium plays the original
 * file from a panelyth-media token URL (HTTP Range, so seeking never reads
 * the whole file); no media bytes travel over IPC. The poster comes from
 * the Go poster cache (ADR-0018). Render with key={entryId}.
 *
 * Videos Chromium can't play (AVI, WMV, old codecs) arrive as a conversion
 * made while they play, known beforehand or once Chromium turned the file down: a live stream without a length or ranges. Its element counts
 * from where the stream began, so the position is that start plus the
 * element's time, and seeking loads the stream again from the new position.
 *
 * Playback state lives here, not in a store: timeupdate fires about four
 * times a second and must only re-render this component.
 */
export function VideoPlayer({
  entryId,
  name,
  placeholder,
  playToken,
  playFullscreen = false,
  appFullscreen = false,
  onExitFullscreen,
  onEnterFullscreen,
  onDoubleClick,
  lane = "pane",
  onIdleChange,
  chromeHover,
}: VideoPlayerProps) {
  const { fit, media } = useViewerImage(entryId)
  const { volume, muted, loop, autoHide } = useVideoPrefs()
  const rootRef = useRef<HTMLDivElement>(null)
  const videoRef = useRef<HTMLVideoElement>(null)
  const [playing, setPlaying] = useState(false)
  const [current, setCurrent] = useState(0)
  const [duration, setDuration] = useState<number | null>(null)
  const [started, setStarted] = useState(false)
  const [mediaProblem, setMediaProblem] = useState<VideoProblem | null>(null)
  // The first frame has arrived; playback is waiting for data.
  const [frame, setFrame] = useState(false)
  const [stalled, setStalled] = useState(false)
  const [fullscreen, setFullscreen] = useState(false)

  const info = media?.status === "ready" ? media.media : null
  const url = info?.url ?? null
  // Chromium turned the file down: from then on its conversion plays.
  const [fallback, setFallback] = useState(false)
  const converted = (info?.converted ?? false) || fallback
  // Refs for callbacks that outlive a render.
  const convertedRef = useRef(converted)
  convertedRef.current = converted
  // Converted videos: where the stream begins (n counts the restarts), and a seek not yet carried out.
  const [stream, setStream] = useState({ start: 0, play: false, n: 0 })
  const streamStart = useRef(0)
  const pendingSeek = useRef<number | null>(null)
  const restartTimer = useRef<ReturnType<typeof setTimeout> | null>(null)
  const src = url && converted ? `${url}?t=${stream.start.toFixed(3)}` : url
  const problem: VideoProblem | null =
    media?.status === "failed" ? problemFromCode(media.code) : mediaProblem
  const total = duration ?? (info && info.durationMs > 0 ? info.durationMs / 1000 : 0)
  const totalRef = useRef(total)
  totalRef.current = total
  const poster =
    fit?.status === "ready" && fit.decoded ? fit.thumb.url : (placeholder?.url ?? undefined)

  // Volume and mute follow the session preference.
  useEffect(() => {
    const v = videoRef.current
    if (!v) return
    v.volume = volume
    v.muted = muted
  }, [volume, muted, url])

  const positionOf = (v: HTMLVideoElement): number =>
    convertedRef.current
      ? (pendingSeek.current ?? streamStart.current + v.currentTime)
      : v.currentTime
  /** NaN while unknown. */
  const lengthOf = (v: HTMLVideoElement): number =>
    convertedRef.current ? totalRef.current || NaN : v.duration
  const loadStream = (start: number, play: boolean): void => {
    if (restartTimer.current) clearTimeout(restartTimer.current)
    restartTimer.current = null
    pendingSeek.current = null
    streamStart.current = start
    setStream((s) => ({ start, play, n: s.n + 1 }))
    setStalled(startedRef.current)
  }
  const streamStartFor = (to: number): number => {
    const wanted = Math.min(to, totalRef.current - RESTART_END_MARGIN_S)
    return wanted < RESTART_MIN_S ? 0 : wanted
  }
  /**
   * Loads a converted video again from a position; seeks in quick succession
   * become one. It goes on playing when it was, or when asked to play.
   */
  const restart = (to: number, forcePlay: boolean, delay = 0): void => {
    const start = streamStartFor(to)
    pendingSeek.current = start
    setCurrent(start)
    if (restartTimer.current) clearTimeout(restartTimer.current)
    restartTimer.current = setTimeout(
      () => loadStream(start, forcePlay || videoRef.current?.paused === false),
      delay,
    )
  }
  /** Chromium can't play this: its conversion goes on from here, or the player says so. */
  const giveUp = (reason: VideoProblem): void => {
    const v = videoRef.current
    if (reason !== "unsupported" || converted || !info?.convertible || !v) {
      if (v && !v.error) v.pause()
      setMediaProblem(reason)
      return
    }
    const start = streamStartFor(v.currentTime)
    setFallback(true)
    setCurrent(start)
    loadStream(start, !v.paused)
  }
  useEffect(
    () => () => {
      if (restartTimer.current) clearTimeout(restartTimer.current)
    },
    [],
  )
  useLayoutEffect(() => {
    const v = videoRef.current
    if (!v || stream.n === 0) return
    // The same position twice leaves src unchanged; load() starts it over either way.
    v.load()
    if (stream.play) void v.play().catch(() => undefined)
  }, [stream])

  // Long videos continue where they stopped (resume.ts): the saved position
  // is read once, and applied when both it and the video's metadata are in.
  const resumePoint = useRef<ResumePoint | undefined>(undefined)
  const resumeRead = useRef(false)
  const resumeApplied = useRef(false)
  const lastSaved = useRef(0)
  const startedRef = useRef(false)
  startedRef.current = started
  const applyResume = (): void => {
    const v = videoRef.current
    if (!v || resumeApplied.current || !resumeRead.current) return
    const length = lengthOf(v)
    if (!Number.isFinite(length)) return
    const live = convertedRef.current
    if (!live && v.readyState < 1) return // no metadata yet
    resumeApplied.current = true
    const at = usablePoint(resumePoint.current, length)
    if (at === null) return
    if (live) {
      restart(at, false)
      return
    }
    v.currentTime = at
    setCurrent(at)
  }
  useEffect(() => {
    let live = true
    void readResume(entryId).then((point) => {
      if (!live) return
      resumePoint.current = point
      resumeRead.current = true
      applyResume()
    })
    return () => {
      live = false
    }
    // applyResume only reads refs; it runs again from the metadata event.
  }, [entryId])
  // A conversion need not run from the start first: its length is known without it.
  useEffect(() => {
    if (url && converted) applyResume()
  }, [url, converted])
  // Saves where the video is: on pause and end, every few seconds while it
  // plays, and when it goes away. Only a video that was started is saved.
  const saveResume = (v: HTMLVideoElement): void => {
    // Not before the saved position was applied: a start from 0:00 must not erase it.
    if (!startedRef.current || !resumeApplied.current) return
    lastSaved.current = Date.now()
    const length = lengthOf(v)
    recordResume(entryId, v.ended ? length : positionOf(v), length)
  }
  useEffect(() => {
    const v = videoRef.current
    if (!v || !url) return
    const onHide = (): void => {
      saveResume(v)
      void flushResume()
    }
    window.addEventListener("pagehide", onHide)
    return () => {
      window.removeEventListener("pagehide", onHide)
      onHide()
    }
    // saveResume reads refs and the entry id, which is fixed per player (key={entryId}).
  }, [url])

  // Release the decoder and the file stream when this video goes away.
  useEffect(() => {
    const v = videoRef.current
    if (!v || !url) return
    return () => {
      v.pause()
      v.removeAttribute("src")
      v.load()
    }
  }, [url])

  // Run during the double-click commit so Chromium still sees the tile gesture.
  // Commander launches also use the app-level overlay if this request is denied.
  const fullscreenToken = useRef<number | null>(null)
  useLayoutEffect(() => {
    const root = rootRef.current
    if (playToken === null || !playFullscreen || !root || fullscreenToken.current === playToken)
      return
    fullscreenToken.current = playToken
    root.focus()
    if (document.fullscreenElement !== root) void root.requestFullscreen().catch(() => undefined)
  }, [playToken, playFullscreen])

  // Enter / double-click on the tile: play once the URL is known.
  const handledToken = useRef<number | null>(null)
  useEffect(() => {
    const v = videoRef.current
    if (playToken === null || !v || !url || handledToken.current === playToken) return
    handledToken.current = playToken
    rootRef.current?.focus()
    void v.play().catch(() => undefined)
  }, [playToken, url])

  useEffect(() => {
    if (playToken === null) videoRef.current?.pause()
  }, [playToken])

  useEffect(() => {
    const onChange = (): void => setFullscreen(document.fullscreenElement === rootRef.current)
    document.addEventListener("fullscreenchange", onChange)
    return () => document.removeEventListener("fullscreenchange", onChange)
  }, [])

  // Full screen: the controls (and the media window's header)
  // hide when the mouse rests; moving it, a click or a key brings them back.
  // Playing or paused (owner request 2026-10-27: a paused frame is looked at
  // too); not while the pointer is on the controls, and not at all when
  // Settings says to keep them.
  const immersive = fullscreen || appFullscreen
  const overControls = useRef(false)
  const hold = useMemo<RefObject<boolean>>(
    () => ({
      get current() {
        return overControls.current || (chromeHover?.current ?? false)
      },
    }),
    [chromeHover],
  )
  // Settings → Appearance → Full screen can keep them shown.
  const hidden = useIdle(immersive && autoHide, hold)
  useEffect(() => onIdleChange?.(hidden), [hidden, onIdleChange])

  const toggle = (): void => {
    const v = videoRef.current
    if (!v || problem) return
    // A converted stream can't go back by itself.
    if (v.ended && converted) restart(0, true)
    else if (v.paused || v.ended) void v.play().catch(() => undefined)
    else v.pause()
  }
  const seek = (to: number): void => {
    const v = videoRef.current
    if (!v || !Number.isFinite(to)) return
    if (converted) {
      if (total > 0) restart(to, false, RESTART_DELAY_MS)
      return
    }
    const t = Math.min(Math.max(0, to), total || v.duration || 0)
    v.currentTime = t
    setCurrent(t)
  }
  const toggleFullscreen = (): void => {
    if (appFullscreen) {
      if (document.fullscreenElement) {
        void document
          .exitFullscreen()
          .catch(() => undefined)
          .finally(() => onExitFullscreen?.())
      } else onExitFullscreen?.()
      return
    }
    if (onEnterFullscreen && !document.fullscreenElement) {
      onEnterFullscreen()
      return
    }
    if (document.fullscreenElement) void document.exitFullscreen().catch(() => undefined)
    else void rootRef.current?.requestFullscreen().catch(() => undefined)
  }

  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>): void => {
    // Sliders handle their own arrows.
    if ((e.target as HTMLElement).tagName === "INPUT" && e.key.startsWith("Arrow")) {
      e.stopPropagation()
      return
    }
    const keys: Record<string, () => void> = {
      " ": toggle,
      k: toggle,
      ArrowLeft: () => seek(current - SEEK_STEP_S),
      ArrowRight: () => seek(current + SEEK_STEP_S),
      ArrowUp: () => setVolume(volume + VOLUME_STEP),
      ArrowDown: () => setVolume(volume - VOLUME_STEP),
      Home: () => seek(0),
      End: () => seek(total),
      m: () => setMuted(!muted),
      l: () => setLoop(!loop),
      f: toggleFullscreen,
      // Electron leaves leaving HTML full screen to the page.
      ...((fullscreen || appFullscreen) && !onEnterFullscreen ? { Escape: toggleFullscreen } : {}),
    }
    const action = keys[e.key]
    if (!action || e.ctrlKey || e.metaKey || e.altKey) return
    e.preventDefault()
    e.stopPropagation()
    action()
  }

  const state = problem
    ? "error"
    : !url
      ? "loading"
      : playing
        ? "playing"
        : started
          ? "paused"
          : "ready"
  const unavailable = !url || !!problem
  // Full screen works on the poster of a video that can't play, and leaving it always works.
  const noFullscreen = !url && !problem && !fullscreen && !appFullscreen

  return (
    <div
      ref={rootRef}
      tabIndex={0}
      onKeyDown={onKeyDown}
      aria-label={t("Video player: {name}", { name })}
      data-testid="video-player"
      data-state={state}
      data-problem={problem ?? undefined}
      data-controls={hidden ? "hidden" : "shown"}
      className={`relative flex h-full w-full flex-col bg-canvas outline-none @container ${hidden ? "cursor-none" : ""}`}
    >
      <div
        className="relative min-h-0 flex-1 bg-canvas"
        onDoubleClick={(e) => {
          // A video that can't play still answers like the others, as a still picture.
          if (!url && !problem && !onDoubleClick) return
          if (e.target instanceof Element && e.target.closest("button, input, [role=slider]"))
            return
          if (onDoubleClick) onDoubleClick()
          else toggleFullscreen()
        }}
      >
        {url && !problem && (
          <video
            ref={videoRef}
            src={src ?? undefined}
            // Seeking a converted video loads it again: no poster in between.
            poster={converted && started ? undefined : poster}
            // A conversion starts with playback, not when the video is only selected.
            preload={converted && !started ? "none" : "metadata"}
            playsInline
            className="absolute inset-0 size-full object-contain"
            data-testid="video-element"
            loop={loop && !converted}
            onClick={toggle}
            onPlay={() => {
              if (lastSaved.current === 0) lastSaved.current = Date.now()
              setPlaying(true)
              setStarted(true)
            }}
            onPause={(e) => {
              setPlaying(false)
              saveResume(e.currentTarget)
              void flushResume()
            }}
            onEnded={(e) => {
              if (converted && loop) {
                restart(0, true)
                return
              }
              setPlaying(false)
              saveResume(e.currentTarget)
              void flushResume()
            }}
            onTimeUpdate={(e) => {
              setCurrent(positionOf(e.currentTarget))
              if (Date.now() - lastSaved.current > RESUME_SAVE_EVERY_MS) saveResume(e.currentTarget)
            }}
            onDurationChange={(e) => {
              // A live stream's own duration only says how much of it arrived.
              if (converted) return
              const d = e.currentTarget.duration
              if (Number.isFinite(d)) setDuration(d)
            }}
            onLoadedData={() => {
              setFrame(true)
              setStalled(false)
            }}
            onWaiting={() => setStalled(true)}
            onPlaying={() => {
              setFrame(true)
              setStalled(false)
            }}
            onCanPlay={() => setStalled(false)}
            onLoadedMetadata={(e) => {
              applyResume()
              // Chromium plays the audio of a file whose video codec it can't
              // decode: the element reports no picture although ffprobe saw one.
              if (e.currentTarget.videoWidth === 0 && info && info.width > 0) {
                giveUp("unsupported")
              }
            }}
            onError={(e) => {
              // Nothing to convert from that position (a wrong duration): back to the start.
              if (converted && streamStart.current > 0) {
                restart(0, false)
                return
              }
              giveUp(problemFromMediaError(e.currentTarget.error?.code))
            }}
          />
        )}
        {(!url || problem) && (
          <div className="absolute inset-0 flex items-center justify-center text-muted">
            {poster ? (
              <img
                src={poster}
                alt=""
                draggable={false}
                className={`size-full object-contain ${problem ? "opacity-30" : ""}`}
              />
            ) : (
              <VideoGlyph size={48} />
            )}
          </div>
        )}
        {problem && (
          <ProblemView
            problem={problem}
            detail={unsupportedDetail(info?.videoCodec ?? "", info?.audioCodec ?? "")}
            onOpen={() =>
              void mediaPort()
                .openWithSystem(entryId)
                .catch(() => undefined)
            }
            onRetry={() => {
              setMediaProblem(null)
              retry(entryId, lane)
            }}
          />
        )}
        {/* The file is being prepared, played before its first frame, or waiting for data. */}
        {!problem && (!url || stalled || (started && !frame)) && (
          <div className="pointer-events-none absolute inset-0 z-[5] flex items-center justify-center">
            {/* At once over an empty frame; after a moment over the poster. */}
            <LoadingIndicator delayed={!!poster} />
          </div>
        )}
        {url && !problem && !started && (
          <button
            type="button"
            onClick={toggle}
            // Mouse shortcut only: the toolbar's Play is the accessible control.
            tabIndex={-1}
            aria-hidden="true"
            className="absolute top-1/2 left-1/2 flex size-12 -translate-1/2 items-center justify-center rounded-full border border-border bg-chrome-solid/85 text-text hover:border-muted"
          >
            <PlayIcon size={22} />
          </button>
        )}
      </div>
      <div
        role="toolbar"
        aria-label={t("Playback controls")}
        onPointerEnter={() => (overControls.current = true)}
        onPointerLeave={() => (overControls.current = false)}
        // Full screen: over the picture, translucent, and gone while the mouse rests,
        // so the video keeps its size when they hide.
        className={`flex h-10 shrink-0 items-center gap-1 border-t border-border px-1.5 ${
          immersive
            ? `absolute inset-x-0 bottom-0 z-10 bg-chrome-solid/80 backdrop-blur-md transition-opacity duration-200 motion-reduce:transition-none ${hidden ? "pointer-events-none opacity-0" : "opacity-100"}`
            : "bg-chrome"
        }`}
      >
        <span
          className={unavailable ? "inline-flex" : "contents"}
          data-tooltip-content={playing ? t("Pause (Space)") : t("Play (Space)")}
        >
          <button
            type="button"
            className={control}
            onClick={toggle}
            disabled={unavailable}
            style={unavailable ? { pointerEvents: "none" } : undefined}
            aria-label={playing ? t("Pause") : t("Play")}
          >
            {playing ? <PauseIcon /> : <PlayIcon />}
          </button>
        </span>
        <span className="shrink-0 px-1 text-2xs text-muted tabular-nums" data-testid="video-time">
          {formatTime(current)} / {formatTime(total)}
        </span>
        <Slider
          label={t("Seek")}
          value={current}
          max={total}
          step={0.1}
          disabled={!url || !!problem || total <= 0}
          onChange={seek}
          valueText={t("{current} of {total}", {
            current: formatTime(current),
            total: formatTime(total),
          })}
          className="min-w-12 flex-1"
          testId="video-seek"
        />
        <button
          type="button"
          className={control}
          onClick={() => setLoop(!loop)}
          aria-label={t("Repeat")}
          aria-pressed={loop}
          data-tooltip-content={loop ? t("Repeat: on (L)") : t("Repeat: off (L)")}
          data-testid="video-repeat"
        >
          <span className={loop ? "text-accent" : "text-muted"}>
            <RepeatIcon />
          </span>
        </button>
        <button
          type="button"
          className={control}
          onClick={() => setMuted(!muted)}
          aria-label={muted ? t("Unmute") : t("Mute")}
          aria-pressed={muted}
          data-tooltip-content={muted ? t("Unmute (M)") : t("Mute (M)")}
        >
          {muted ? <MuteIcon /> : <VolumeIcon />}
        </button>
        <Slider
          label={t("Volume")}
          value={muted ? 0 : volume}
          max={1}
          step={0.05}
          onChange={setVolume}
          valueText={`${Math.round((muted ? 0 : volume) * 100)}%`}
          className="hidden w-16 @[320px]:block"
          testId="video-volume"
        />
        <span
          className={noFullscreen ? "inline-flex" : "contents"}
          data-tooltip-content={
            fullscreen || appFullscreen ? t("Exit full screen (F)") : t("Full screen (F)")
          }
        >
          <button
            type="button"
            className={control}
            onClick={toggleFullscreen}
            disabled={noFullscreen}
            style={noFullscreen ? { pointerEvents: "none" } : undefined}
            aria-label={fullscreen || appFullscreen ? t("Exit full screen") : t("Full screen")}
          >
            {fullscreen || appFullscreen ? <ExitFullscreenIcon /> : <FullscreenIcon />}
          </button>
        </span>
      </div>
    </div>
  )
}

interface SliderProps {
  label: string
  value: number
  max: number
  step: number
  disabled?: boolean
  onChange: (value: number) => void
  valueText: string
  className?: string
  testId: string
}

/** A native range input styled with the accent; keyboard and a11y come free. */
function Slider({
  label,
  value,
  max,
  step,
  disabled,
  onChange,
  valueText,
  className = "",
  testId,
}: SliderProps) {
  return (
    <input
      type="range"
      min={0}
      max={max > 0 ? max : 1}
      step={step}
      value={max > 0 ? Math.min(value, max) : 0}
      disabled={disabled}
      aria-label={label}
      aria-valuetext={valueText}
      onChange={(e) => onChange(Number(e.currentTarget.value))}
      className={`h-1 cursor-pointer accent-accent disabled:cursor-default disabled:opacity-40 ${className}`}
      data-testid={testId}
    />
  )
}

function ProblemView({
  problem,
  detail,
  onOpen,
  onRetry,
}: {
  problem: VideoProblem
  detail: string
  onOpen: () => void
  onRetry: () => void
}) {
  const content: Record<VideoProblem, { title: string; text: string; action: ReactNode }> = {
    unsupported: {
      title: t("This video can't be played here"),
      text: detail,
      action: <ActionButton onClick={onOpen}>{t("Open with default app")}</ActionButton>,
    },
    missing: {
      title: t("This video can't be opened"),
      text: t("The file was moved, deleted or can't be read."),
      action: <ActionButton onClick={onRetry}>{t("Try again")}</ActionButton>,
    },
    damaged: {
      title: t("This video is damaged"),
      text: t("The file can't be read as a video."),
      action: <ActionButton onClick={onOpen}>{t("Open with default app")}</ActionButton>,
    },
    unavailable: {
      title: t("This video can't be opened right now"),
      text: t("The drive may still be waking up, or Panelyth is busy. Try again in a moment."),
      action: <ActionButton onClick={onRetry}>{t("Try again")}</ActionButton>,
    },
  }
  const c = content[problem]
  return (
    <div
      className="absolute inset-0 flex flex-col items-center justify-center gap-2 p-4 text-center"
      role="status"
      data-testid="video-problem"
    >
      <p className="text-sm font-medium">{c.title}</p>
      <p className="max-w-sm text-xs text-muted">{c.text}</p>
      <div className="mt-2">{c.action}</div>
    </div>
  )
}

function ActionButton({ onClick, children }: { onClick: () => void; children: ReactNode }) {
  return (
    <button
      type="button"
      onClick={onClick}
      className="h-7 rounded-md border border-border bg-raised px-2.5 text-xs text-text hover:border-muted"
    >
      {children}
    </button>
  )
}

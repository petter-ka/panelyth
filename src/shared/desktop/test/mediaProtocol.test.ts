import type { ChildProcess } from "node:child_process"
import { EventEmitter } from "node:events"
import { PassThrough } from "node:stream"
import { describe, expect, it, vi } from "vitest"

vi.mock("electron", () => ({ protocol: {} }))

const {
  MediaTokens,
  corsHeaders,
  mintMediaUrl,
  parseMediaStart,
  parseMediaUrl,
  parseRange,
  toFileOpenResult,
  toMediaOpenResult,
} = await import("../src/main/mediaProtocol")
const { Conversions } = await import("../src/main/convertedMedia")
const { allowPermission, contentSecurityPolicy } = await import("../src/main/security")

const resolved = {
  path: "/videos/clip.mp4",
  kind: "video" as const,
  mime: "video/mp4",
  sizeBytes: 1000,
  width: 1920,
  height: 1080,
  original: true,
  durationMs: 12_345,
  videoCodec: "h264",
  audioCodec: "aac",
  convert: null,
  needsConversion: false,
}

describe("media.open result", () => {
  it("gives a video a token URL plus probe fields, never the path", () => {
    const tokens = new MediaTokens()
    const r = toMediaOpenResult(resolved, tokens)
    expect(r).toMatchObject({ kind: "video", width: 1920, durationMs: 12_345, videoCodec: "h264" })
    expect(parseMediaUrl(r.url!)).not.toBeNull()
    expect(JSON.stringify(r)).not.toContain("/videos")
    expect(tokens.get(parseMediaUrl(r.url!)!)).toEqual({
      path: "/videos/clip.mp4",
      mime: "video/mp4",
    })
  })

  it("mints nothing when only previews may be shown (TIFF, > 50 MP)", () => {
    const tokens = new MediaTokens()
    const r = toMediaOpenResult(
      { ...resolved, kind: "image", mime: "image/tiff", original: false },
      tokens,
    )
    expect(r.url).toBeNull()
    expect(tokens.size).toBe(0)
  })
})

describe("converted videos (ADR-0009)", () => {
  const convert = { program: "/bin/ffmpeg", args: ["-i", "/videos/a.avi"], seekOption: "-ss" }

  it("tells the renderer the URL is a conversion, never the command", () => {
    const tokens = new MediaTokens()
    const r = toMediaOpenResult(
      { ...resolved, path: "/videos/a.avi", convert, needsConversion: true },
      tokens,
    )
    expect(r).toMatchObject({ converted: true, convertible: true })
    expect(JSON.stringify(r)).not.toMatch(/ffmpeg|videos/)
    expect(tokens.get(parseMediaUrl(r.url!)!)).toMatchObject({ convert })
    // A file Chromium should play keeps the conversion to fall back on; without ffmpeg there is none.
    expect(toMediaOpenResult({ ...resolved, convert }, tokens)).toMatchObject({
      converted: false,
      convertible: true,
    })
    expect(toMediaOpenResult({ ...resolved, needsConversion: true }, tokens)).toMatchObject({
      converted: false,
      convertible: false,
    })
  })

  it("takes a start position from the URL and nothing else", () => {
    const url = `panelyth-media://m/${"0".repeat(32)}`
    expect(parseMediaStart(url)).toBeNull()
    expect(parseMediaStart(`${url}?t=0.000`)).toBe(0)
    expect(parseMediaStart(`${url}?t=12.500`)).toBe(12.5)
    expect(parseMediaUrl(`${url}?t=12.500`)).toBe("0".repeat(32))
    for (const bad of ["?t=", "?t=-1", "?t=1e9", "?t=1;x", "?t=1&t=2", "?t=99999999"])
      expect(parseMediaUrl(url + bad)).toBeNull()
  })

  it("runs one conversion per token, a few in all, and ends one nobody reads", async () => {
    const children: { args: readonly string[]; kill: () => void; stdout: PassThrough }[] = []
    const conversions = new Conversions((_program, args) => {
      const child = Object.assign(new EventEmitter(), {
        args,
        stdout: new PassThrough(),
        kill: vi.fn(),
      })
      children.push(child)
      return child as unknown as ChildProcess
    })
    conversions.open("a", convert, 0)
    expect(children[0]!.args).toEqual(["-i", "/videos/a.avi"])
    // A seek replaces the token's conversion.
    const second = conversions.open("a", convert, 12.5)
    expect(children[1]!.args).toEqual(["-ss", "12.500", "-i", "/videos/a.avi"])
    expect(children[0]!.kill).toHaveBeenCalled()
    expect(conversions.size).toBe(1)
    await second.cancel()
    await vi.waitFor(() => expect(children[1]!.kill).toHaveBeenCalled())
    for (const token of ["b", "c", "d", "e"]) conversions.open(token, convert, 0)
    expect(conversions.size).toBe(4)
  })
})

describe("permissions", () => {
  it("allows only element fullscreen, only for our own page", () => {
    expect(allowPermission("fullscreen", "app://panelyth/index.html", "app://panelyth")).toBe(true)
    expect(allowPermission("fullscreen", "https://example.com/", "app://panelyth")).toBe(false)
    for (const p of ["media", "clipboard-read", "notifications", "openExternal", "pointerLock"])
      expect(allowPermission(p, "app://panelyth/index.html", "app://panelyth")).toBe(false)
  })
})

describe("media tokens", () => {
  it("mints opaque 128-bit tokens that resolve to the validated target", () => {
    const tokens = new MediaTokens()
    const url = mintMediaUrl(tokens, { path: "/photos/a.jpg", mime: "image/jpeg" })
    const token = parseMediaUrl(url)
    expect(token).toMatch(/^[0-9a-f]{32}$/)
    expect(url).not.toContain("photos")
    expect(tokens.get(token!)).toEqual({ path: "/photos/a.jpg", mime: "image/jpeg" })
  })

  it("keeps a bounded LRU; recently used tokens survive", () => {
    const tokens = new MediaTokens(3)
    const a = tokens.mint({ path: "/a", mime: "" })
    const b = tokens.mint({ path: "/b", mime: "" })
    tokens.mint({ path: "/c", mime: "" })
    tokens.get(a) // touch a
    tokens.mint({ path: "/d", mime: "" })
    expect(tokens.size).toBe(3)
    expect(tokens.get(a)).toBeDefined()
    expect(tokens.get(b)).toBeUndefined()
  })

  it.each([
    "panelyth-media://m/../../etc/passwd",
    "panelyth-media://m/ABCDEF0123456789ABCDEF0123456789",
    `panelyth-media://x/${"0".repeat(32)}`,
    `panelyth-media://m/${"0".repeat(32)}?x=1`,
    `panelyth-media://m/${"0".repeat(31)}`,
    "file:///etc/passwd",
  ])("rejects %s", (url) => {
    expect(parseMediaUrl(url)).toBeNull()
  })
})

describe("byte ranges", () => {
  it.each([
    [null, null],
    ["bytes=0-99", { start: 0, end: 99 }],
    ["bytes=100-", { start: 100, end: 999 }],
    ["bytes=-100", { start: 900, end: 999 }],
    ["bytes=900-5000", { start: 900, end: 999 }],
    ["bytes=1000-", "invalid"],
    ["bytes=5-2", "invalid"],
    ["bytes=0-1,5-9", "invalid"],
    ["bytes=-0", "invalid"],
    ["items=0-1", "invalid"],
  ] as const)("%s", (header, expected) => {
    expect(parseRange(header, 1000)).toEqual(expected)
  })
})

describe("file tokens for the commander (Stage C05, ADR-0027)", () => {
  const resolved = {
    path: "/logs/big.log",
    kind: "file" as const,
    mime: "application/octet-stream",
    sizeBytes: 9,
  }

  it("mints a token bound to the commander's origin, never exposing the path", () => {
    const tokens = new MediaTokens()
    const r = toFileOpenResult(resolved, tokens, "app://commander")
    expect(r).toMatchObject({ kind: "file", mime: "application/octet-stream", sizeBytes: 9 })
    expect(JSON.stringify(r)).not.toContain("/logs")
    const token = parseMediaUrl(r.url)!
    expect(tokens.get(token)).toEqual({
      path: "/logs/big.log",
      mime: "application/octet-stream",
      fetchOrigin: "app://commander",
    })
  })

  it("allows fetch() only from the minting origin; element loads carry no Origin", () => {
    const fileTarget = {
      path: "/a",
      mime: "application/octet-stream",
      fetchOrigin: "app://commander",
    }
    expect(corsHeaders(fileTarget, null)).toEqual({})
    expect(corsHeaders(fileTarget, "app://commander")).toMatchObject({
      "Access-Control-Allow-Origin": "app://commander",
    })
    expect(corsHeaders(fileTarget, "app://panelyth")).toBe("denied")
    expect(corsHeaders(fileTarget, "null")).toBe("denied")
    // The viewer's media tokens are never fetch()able.
    const mediaTarget = { path: "/a.jpg", mime: "image/jpeg" }
    expect(corsHeaders(mediaTarget, "app://panelyth")).toBe("denied")
    expect(corsHeaders(mediaTarget, null)).toEqual({})
  })
})

describe("token fetch is the commander's only (Stage C05, ADR-0027)", () => {
  it("gives fetch() access to token URLs in the commander's CSP alone", () => {
    const connect = (csp: string) => csp.split("; ").find((d) => d.startsWith("connect-src"))
    expect(connect(contentSecurityPolicy(null))).toBe("connect-src 'self'")
    expect(connect(contentSecurityPolicy(null, true))).toBe("connect-src 'self' panelyth-media:")
    expect(connect(contentSecurityPolicy("http://localhost:5173"))).toBe(
      "connect-src 'self' ws://localhost:5173",
    )
    expect(connect(contentSecurityPolicy("http://localhost:5174", true))).toBe(
      "connect-src 'self' panelyth-media: ws://localhost:5174",
    )
    // Both apps still show images and play videos from tokens.
    for (const csp of [contentSecurityPolicy(null), contentSecurityPolicy(null, true)]) {
      expect(csp).toContain("img-src 'self' data: panelyth-thumb: panelyth-media:")
      expect(csp).toContain("media-src panelyth-media:")
    }
  })
})

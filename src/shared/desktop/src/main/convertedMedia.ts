import type { MediaConvertCommand } from "@panelyth/contracts"
import { spawn, type ChildProcess } from "node:child_process"
import { Readable } from "node:stream"

/** What the running conversions are kept to; a player uses one. */
const MAX_RUNNING = 4

/**
 * Videos Chromium can't play (AVI, WMV, old codecs), converted while they play
 * (ADR-0009): the sidecar decides the command, main streams its output as the
 * answer to the token URL. Nothing is written to disk. ffmpeg waits while
 * nobody reads, so a paused video costs no CPU.
 *
 * A player seeks by asking again from another position, so a token has one
 * conversion at a time; the oldest one ends when there are too many.
 */
export class Conversions {
  private readonly running = new Map<string, ChildProcess>()

  constructor(
    private readonly start: (program: string, args: readonly string[]) => ChildProcess = (
      program,
      args,
    ) => spawn(program, args, { stdio: ["ignore", "pipe", "ignore"], windowsHide: true }),
  ) {}

  get size(): number {
    return this.running.size
  }

  open(token: string, command: MediaConvertCommand, startSeconds: number): ReadableStream {
    this.stop(token)
    for (const oldest of this.running.keys()) {
      if (this.running.size < MAX_RUNNING) break
      this.stop(oldest)
    }
    // From the beginning means no seek: one to 0 can lose the first keyframe.
    const seek = startSeconds > 0 ? [command.seekOption, startSeconds.toFixed(3)] : []
    const child = this.start(command.program, [...seek, ...command.args])
    this.running.set(token, child)
    const out = child.stdout!
    const done = (): void => {
      if (this.running.get(token) === child) this.running.delete(token)
    }
    child.once("exit", done)
    // ffmpeg could not be started: the player gets an error, not an endless wait.
    child.once("error", (error) => {
      done()
      out.destroy(error)
    })
    // The player went away or asked for another position.
    out.once("close", () => child.kill())
    return Readable.toWeb(out) as ReadableStream
  }

  stop(token: string): void {
    const child = this.running.get(token)
    this.running.delete(token)
    child?.kill()
  }
}

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { DROP_FLASH_MS, flashDrop, leaveDrop, showDropOver } from "./dropHover"

let a: HTMLElement
let b: HTMLElement
const over = (el: Element) => el.hasAttribute("data-drop-over")

beforeEach(() => {
  a = document.createElement("div")
  b = document.createElement("div")
  a.append(document.createElement("span"))
})
afterEach(() => {
  showDropOver(null)
  vi.useRealTimers()
})

describe("drop hover (ADR-0049)", () => {
  it("marks one target at a time", () => {
    showDropOver(a)
    expect([over(a), over(b)]).toEqual([true, false])
    showDropOver(b)
    expect([over(a), over(b)]).toEqual([false, true])
  })

  it("stays over a target's children and ends when the pointer leaves it", () => {
    showDropOver(a)
    leaveDrop({ currentTarget: a, relatedTarget: a.firstChild })
    expect(over(a)).toBe(true)
    // Leaving one target late never clears the next one.
    leaveDrop({ currentTarget: b, relatedTarget: null })
    expect(over(a)).toBe(true)
    leaveDrop({ currentTarget: a, relatedTarget: null })
    expect(over(a)).toBe(false)
  })

  it("flashes once on the drop", () => {
    vi.useFakeTimers()
    showDropOver(a)
    flashDrop(a)
    expect(over(a)).toBe(false)
    expect(a.hasAttribute("data-dropped")).toBe(true)
    vi.advanceTimersByTime(DROP_FLASH_MS)
    expect(a.hasAttribute("data-dropped")).toBe(false)
  })
})

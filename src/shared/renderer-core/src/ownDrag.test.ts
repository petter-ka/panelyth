import { afterEach, describe, expect, it } from "vitest"
import { beginOwnDrag, endOwnDrag, foreignFiles, ownDrag } from "./ownDrag"

const files = { types: ["Files"] } as unknown as DataTransfer
const text = { types: ["text/plain"] } as unknown as DataTransfer

afterEach(() => endOwnDrag())

describe("own drag (ADR-0040)", () => {
  it("is what this view drags while files are over it, and nothing else", () => {
    expect(ownDrag(files)).toBeNull()
    beginOwnDrag("left")
    expect(ownDrag(files)).toBe("left")
    expect(ownDrag(text)).toBeNull()
    expect(ownDrag(null)).toBeNull()
  })

  it("ends when a pointer moves with no button held, presses again, or the window loses the focus", () => {
    beginOwnDrag("left")
    // Still held (the OS drag is starting): it stays.
    window.dispatchEvent(new MouseEvent("pointermove", { buttons: 1 }))
    expect(ownDrag(files)).toBe("left")
    window.dispatchEvent(new MouseEvent("pointermove", { buttons: 0 }))
    expect(ownDrag(files)).toBeNull()

    beginOwnDrag("right")
    window.dispatchEvent(new MouseEvent("pointerdown"))
    expect(ownDrag(files)).toBeNull()

    beginOwnDrag("right")
    window.dispatchEvent(new FocusEvent("blur"))
    expect(ownDrag(files)).toBeNull()
  })
})

describe("files from other apps (ADR-0049)", () => {
  it("are files that this view is not dragging itself", () => {
    expect(foreignFiles(files)).toBe(true)
    expect(foreignFiles(text)).toBe(false)
    expect(foreignFiles(null)).toBe(false)
    beginOwnDrag("left")
    expect(foreignFiles(files)).toBe(false)
  })

  it("are not a picture dragged out of a web page", () => {
    const picture = { types: ["text/uri-list", "text/html", "Files"] } as unknown as DataTransfer
    expect(foreignFiles(picture)).toBe(false)
  })
})

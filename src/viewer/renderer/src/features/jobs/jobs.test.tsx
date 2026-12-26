import type { JobSnapshot } from "@panelyth/contracts"
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { useGlobalShortcuts } from "../../app/shortcuts"
import { ContentPane } from "../../components/ContentPane"
import { JobDialogs } from "../../components/jobs/JobDialogs"
import { Notice } from "../../components/Notice"
import { installFakeBridge, makeItems } from "../../test/fakeBridge"
import { mockViewport } from "../../test/viewport"
import { openFolder, resetFolderStore, startFolderMonitoring } from "../folder/folderStore"
import { startSidecarMonitoring, useSidecarStore } from "../system/sidecarStore"
import { selectAll, useSelectionStore } from "../tiles/selectionStore"
import { resetJobsStore, startJobMonitoring } from "./jobsStore"
import { applyPattern, parsePattern } from "./pattern"

let stop: (() => void)[] = []

function Harness() {
  useGlobalShortcuts()
  return (
    <>
      <ContentPane />
      <JobDialogs />
      <Notice />
    </>
  )
}

async function setup(items = makeItems(6, 1)) {
  const bridge = installFakeBridge()
  bridge.backend.items = items
  stop = [startSidecarMonitoring(), startFolderMonitoring(), startJobMonitoring()]
  render(<Harness />)
  await act(() => openFolder("/photos/Trip"))
  await screen.findByText("IMG_2.jpg")
  return bridge
}

const tile = (name: string) => screen.getByRole("gridcell", { name })

function snap(p: Partial<JobSnapshot>): JobSnapshot {
  return {
    jobId: 1,
    kind: "copy",
    state: "running",
    total: 10,
    done: 0,
    failed: 0,
    skipped: 0,
    bytesTotal: 0,
    bytesDone: 0,
    current: "",
    destination: "Trip",
    error: "",
    startedMs: 1,
    finishedMs: 0,
    bytesPerSec: 0,
    etaMs: 0,
    ...p,
  }
}

beforeEach(() => {
  mockViewport(1000, 800)
  resetFolderStore()
  resetJobsStore()
  useSidecarStore.setState({ status: null, info: null, pingMs: null, error: null })
})
afterEach(() => {
  stop.forEach((f) => f())
  vi.restoreAllMocks()
})

describe("rename pattern preview", () => {
  // Same cases as TestPattern in src/shared/sidecar/internal/jobs.
  it.each([
    ["Holiday {n:000}", "IMG_1.JPG", false, 7, "Holiday 007.JPG"],
    ["{name}-{n}", "a.b.png", false, 12, "a.b-12.png"],
    ["{n:00} {name}", "Album", true, 3, "03 Album"],
    ["x{n:0}", "a.jpg", false, 1234, "x1234.jpg"],
  ])("%s on %s", (pattern, name, isDir, n, want) => {
    const parts = parsePattern(pattern)
    expect(parts).not.toBeNull()
    expect(applyPattern(parts!, name, isDir, n)).toBe(want)
  })

  it.each(["", "plain", "{ext}", "{n", "{n:0a}", "{n:}"])("rejects %j", (bad) => {
    expect(parsePattern(bad)).toBeNull()
  })
})

describe("clipboard and delete", () => {
  it("copies and pastes with descriptors, never id lists", async () => {
    const bridge = await setup()
    await userEvent.click(tile("IMG_2.jpg"))
    await userEvent.keyboard("{Control>}c{/Control}")
    await waitFor(() => expect(bridge.api.clip.set).toHaveBeenCalledTimes(1))
    const [sel, mode] = bridge.api.clip.set.mock.calls[0]!
    expect(mode).toBe("copy")
    expect(sel).toEqual({ queryId: 1, version: 1, ranges: [[2, 3]], include: [], exclude: [] })

    await userEvent.keyboard("{Control>}v{/Control}")
    await waitFor(() =>
      expect(bridge.api.clip.paste).toHaveBeenCalledWith("/photos/Trip", "keepBoth"),
    )
    const panel = await screen.findByTestId("jobs-panel")
    expect(within(panel).getByText("Copying 1 item to Trip")).toBeInTheDocument()
  })

  it("Ctrl+C on one picture also puts the picture on the OS clipboard", async () => {
    const bridge = await setup()
    await userEvent.click(tile("IMG_2.jpg"))
    await userEvent.keyboard("{Control>}c{/Control}")
    await waitFor(() => expect(bridge.api.clipboard.copyImage).toHaveBeenCalledWith(3))
    expect(bridge.api.clip.set).toHaveBeenCalledTimes(1) // Ctrl+V in Panelyth still works
    expect(await screen.findByTestId("notice")).toHaveTextContent("Picture copied to the clipboard")

    bridge.api.clipboard.copyImage.mockResolvedValueOnce({
      ok: false,
      e: { code: "CORRUPT_MEDIA", message: "image cannot be read" },
    } as never)
    await userEvent.keyboard("{Control>}c{/Control}")
    await waitFor(() =>
      expect(screen.getByTestId("notice")).toHaveTextContent(
        "Couldn't copy the picture: image cannot be read",
      ),
    )
    expect(screen.getByTestId("notice")).toHaveAttribute("data-tone", "error")
  })

  it("Ctrl+C on several items copies files only, and says so", async () => {
    const user = userEvent.setup()
    const bridge = await setup()
    await user.click(tile("IMG_2.jpg"))
    await user.keyboard("{Shift>}")
    await user.click(tile("IMG_4.jpg"))
    await user.keyboard("{/Shift}{Control>}c{/Control}")
    await waitFor(() => expect(bridge.api.clip.set).toHaveBeenCalledTimes(1))
    expect(bridge.api.clipboard.copyImage).not.toHaveBeenCalled()
    expect(await screen.findByTestId("notice")).toHaveTextContent("3 items copied.")
  })

  it("Delete moves to trash at once; Shift+Delete asks first", async () => {
    const bridge = await setup()
    act(() => selectAll(6))
    await userEvent.keyboard("{Delete}")
    await waitFor(() => expect(bridge.backend.jobs).toHaveLength(1))
    expect(bridge.backend.jobs[0]).toEqual({
      kind: "trash",
      source: { selection: { queryId: 1, version: 1, ranges: [[0, 6]], include: [], exclude: [] } },
    })

    await userEvent.keyboard("{Shift>}{Delete}{/Shift}")
    const dialog = await screen.findByRole("dialog", { name: "Delete permanently?" })
    expect(bridge.backend.jobs).toHaveLength(1) // nothing deleted before confirming
    await userEvent.click(within(dialog).getByTestId("confirm-delete"))
    await waitFor(() => expect(bridge.backend.jobs).toHaveLength(2))
    expect(bridge.backend.jobs[1]!.kind).toBe("delete")
  })

  it("ignores file shortcuts while typing", async () => {
    const bridge = await setup()
    await userEvent.click(tile("IMG_2.jpg"))
    await userEvent.click(screen.getByRole("searchbox"))
    await userEvent.keyboard("{Delete}{Control>}c{/Control}")
    expect(bridge.api.jobs.start).not.toHaveBeenCalled()
    expect(bridge.api.clip.set).not.toHaveBeenCalled()
  })
})

describe("dragging tiles", () => {
  it("drags the selection as files (to other apps too); a folder tile takes it as a copy or move", async () => {
    const bridge = await setup()
    await userEvent.click(tile("IMG_2.jpg"))
    const start = { preventDefault: vi.fn() }
    await act(async () => {
      fireEvent.dragStart(screen.getByText("IMG_2.jpg"), { dataTransfer: start })
    })
    // The OS drags the files (main resolves their paths); the page's own drag never starts.
    expect(bridge.api.drag.start).toHaveBeenCalledTimes(1)
    expect(bridge.api.drag.start.mock.calls[0]![0]).toMatchObject({ queryId: expect.any(Number) })
    // What the page sees of the OS's drag of files: files, no data of ours.
    const files = { types: ["Files"], getData: () => "", dropEffect: "" }
    await act(async () => {
      fireEvent.dragOver(tile("folder 1"), { dataTransfer: files })
      fireEvent.drop(tile("folder 1"), { dataTransfer: files })
    })
    expect(await screen.findByRole("dialog", { name: "Copy or move items?" })).toBeInTheDocument()
  })
})

describe("files from other apps (ADR-0049)", () => {
  const foreign = (...names: string[]) => ({
    types: ["Files"],
    files: names.map((n) => new File(["x"], n)),
    getData: () => "",
    dropEffect: "",
  })
  const drop = async (target: Element, dataTransfer: object) => {
    await act(async () => {
      fireEvent.dragOver(target, { dataTransfer })
    })
    const over = screen.getByTestId("content-drop").hasAttribute("data-drop-over")
    await act(async () => {
      fireEvent.drop(target, { dataTransfer })
    })
    return over
  }

  it("dropped on the tiles go into the open folder, after the copy-or-move question", async () => {
    const bridge = await setup()
    const data = foreign("a.jpg", "b.jpg")
    expect(await drop(tile("IMG_2.jpg"), data)).toBe(true)
    expect(data.dropEffect).toBe("copy")
    expect(bridge.api.drag.take).toHaveBeenCalledWith(data.files)
    const dialog = await screen.findByRole("dialog", { name: "Copy or move items?" })
    expect(screen.getByTestId("content-drop")).not.toHaveAttribute("data-drop-over")
    await userEvent.click(within(dialog).getByRole("button", { name: "Copy" }))
    await waitFor(() => expect(bridge.api.jobs.start).toHaveBeenCalledTimes(1))
    expect(bridge.api.jobs.start.mock.calls[0]![0]).toMatchObject({
      kind: "copy",
      destination: "/photos/Trip",
      source: { selection: { queryId: 900, ranges: [[0, 2]] } },
    })
  })

  it("dropped on a folder tile go into that folder, asked once", async () => {
    const bridge = await setup()
    expect(await drop(tile("folder 1"), foreign("a.jpg"))).toBe(false)
    expect(await screen.findByRole("dialog", { name: "Copy or move items?" })).toBeInTheDocument()
    expect(bridge.api.drag.take).toHaveBeenCalledTimes(1)
  })

  it("already in the open folder: says so and asks nothing", async () => {
    const bridge = await setup()
    bridge.api.drag.take.mockResolvedValueOnce({
      ok: true,
      r: {
        selection: { queryId: 900, version: 1, ranges: [[0, 1]], include: [], exclude: [] },
        count: 1,
        missing: 0,
        folder: { dirId: 1, path: "/photos/Trip" },
      },
    })
    await drop(tile("IMG_2.jpg"), foreign("IMG_1.jpg"))
    expect(
      await screen.findByText("The dropped items are already in this folder."),
    ).toBeInTheDocument()
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument()
  })
})

describe("progress panel", () => {
  it("follows job.progress, cancels and shows failed items", async () => {
    const bridge = await setup()
    bridge.push("job.progress", snap({ done: 3, current: "IMG_3.jpg" }))
    const row = await screen.findByTestId("job")
    expect(row).toHaveTextContent("Copying 10 items to Trip")
    expect(row).toHaveTextContent("3 of 10")
    await userEvent.click(within(row).getByRole("button", { name: "Cancel" }))
    expect(bridge.api.jobs.cancel).toHaveBeenCalledWith(1)

    // A late running snapshot must not undo the final state.
    act(() => {
      bridge.push("job.progress", snap({ state: "completed", done: 9, failed: 1, finishedMs: 2 }))
      bridge.push("job.progress", snap({ done: 5 }))
    })
    expect(screen.getByTestId("job")).toHaveAttribute("data-state", "completed")
    await userEvent.click(screen.getByRole("button", { name: "Details" }))
    const errors = await screen.findByTestId("job-errors")
    expect(errors).toHaveTextContent("IMG_1.jpg")
    expect(errors).toHaveTextContent("The item is open.")
  })

  it("can be dismissed once finished", async () => {
    const bridge = await setup()
    bridge.push("job.progress", snap({ state: "completed", done: 10, finishedMs: 2 }))
    await userEvent.click(await screen.findByRole("button", { name: "Dismiss" }))
    expect(screen.queryByTestId("jobs-panel")).not.toBeInTheDocument()
  })
})

describe("rename", () => {
  it("F2 on one item renames it and shows Go's validation error", async () => {
    const bridge = await setup()
    await userEvent.click(tile("IMG_2.jpg"))
    await userEvent.keyboard("{F2}")
    const input = await screen.findByTestId("rename-input")
    expect(input).toHaveValue("IMG_2.jpg")
    await userEvent.clear(input)
    await userEvent.type(input, "a/b.jpg{Enter}")
    expect(await screen.findByRole("alert")).toHaveTextContent("can't contain")
    await userEvent.clear(input)
    await userEvent.type(input, "Beach.jpg{Enter}")
    await waitFor(() => expect(bridge.api.entry.rename).toHaveBeenLastCalledWith(3, "Beach.jpg"))
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument())
  })

  it("F2 on several items previews the pattern and starts one job", async () => {
    const bridge = await setup()
    await userEvent.click(tile("IMG_2.jpg"))
    fireEvent.mouseDown(tile("IMG_4.jpg"), { shiftKey: true })
    await userEvent.keyboard("{F2}")
    const preview = await screen.findByTestId("rename-preview")
    expect(preview).toHaveTextContent("IMG_2 001.jpg")
    expect(preview).toHaveTextContent("IMG_4 003.jpg")
    const pattern = screen.getByTestId("pattern-input")
    await userEvent.clear(pattern)
    await userEvent.type(pattern, "plain")
    expect(screen.getByRole("button", { name: "Rename 3" })).toBeDisabled()
    await userEvent.clear(pattern)
    // userEvent treats { as a key descriptor; {{ types a literal brace.
    await userEvent.type(pattern, "Trip {{n}")
    await userEvent.click(screen.getByRole("button", { name: "Rename 3" }))
    await waitFor(() => expect(bridge.backend.jobs).toHaveLength(1))
    expect(bridge.backend.jobs[0]).toMatchObject({ kind: "rename", pattern: "Trip {n}", start: 1 })
  })
})

describe("user metadata", () => {
  it("shows favorite and rating badges on tiles", async () => {
    const items = makeItems(4)
    items[1] = { ...items[1]!, favorite: true, rating: 4 }
    await setup(items)
    const badges = screen.getAllByTestId("user-badge")
    expect(badges).toHaveLength(1)
    expect(badges[0]).toHaveAccessibleName("Favorite, 4 stars")
  })

  it("filters by favorites with a new session", async () => {
    const bridge = await setup()
    await userEvent.click(screen.getByRole("button", { name: "Favorites" }))
    await waitFor(() =>
      expect(bridge.api.query.open).toHaveBeenLastCalledWith(
        expect.objectContaining({ favorite: true, minRating: 0, tags: [] }),
      ),
    )
  })

  it("the batch bar acts on two or more selected items", async () => {
    const bridge = await setup()
    await userEvent.click(tile("IMG_2.jpg"))
    expect(screen.queryByTestId("batch-bar")).not.toBeInTheDocument()
    fireEvent.mouseDown(tile("IMG_3.jpg"), { ctrlKey: true })
    const bar = await screen.findByTestId("batch-bar")
    expect(bar).toHaveTextContent("2 selected")
    fireEvent.click(within(bar).getByRole("button", { name: "Favorite" }))
    await waitFor(() => expect(bridge.backend.jobs).toHaveLength(1))
    expect(bridge.backend.jobs[0]).toMatchObject({
      kind: "favorite",
      favorite: true,
      source: { selection: { ranges: [[2, 3]], include: [4] } },
    })
  })

  it("the batch bar inverts and clears the selection", async () => {
    await setup()
    await userEvent.click(tile("IMG_2.jpg"))
    fireEvent.mouseDown(tile("IMG_3.jpg"), { ctrlKey: true })
    const bar = await screen.findByTestId("batch-bar")
    // Six entries, two selected: the other four.
    fireEvent.click(within(bar).getByRole("button", { name: "Invert" }))
    expect(bar).toHaveTextContent("4 selected")
    expect(tile("IMG_2.jpg")).toHaveAttribute("aria-selected", "false")
    expect(tile("IMG_4.jpg")).toHaveAttribute("aria-selected", "true")
    // Ranges for the gaps; the Ctrl+clicked tile becomes one exclusion. No list of ids.
    const { ranges, include, exclude } = useSelectionStore.getState()
    expect(ranges).toEqual([
      [0, 2],
      [3, 6],
    ])
    expect([include.size, exclude.size]).toEqual([0, 1])
    fireEvent.click(within(bar).getByRole("button", { name: "Clear selection" }))
    expect(screen.queryByTestId("batch-bar")).not.toBeInTheDocument()
    expect(tile("IMG_4.jpg")).toHaveAttribute("aria-selected", "false")
  })
})

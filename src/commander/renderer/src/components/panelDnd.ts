import type { DragEvent } from "react"
import {
  dragSource,
  dragStart,
  dropFiles,
  dropOn,
  isPanelDrag,
  panelTarget,
  type CopyTarget,
} from "../features/files"
import {
  endOwnDrag,
  flashDrop,
  foreignFiles,
  isMarked,
  leaveDrop,
  ownDrag,
  showDropOver,
} from "@panelyth/renderer-core"
import { moveCursor, pageStoreOf, parentRows, useListingStore } from "../features/listing"
import { markNone, marksDescriptor, marksOf } from "../features/marks"
import type { Side } from "../features/panels"

// Drag and drop between the panels (Stage C04, CFR-27): rows drag the marks
// (or, for an unmarked row, that row); a drop opens the copy dialog (Shift
// moves) with the target's folder. Tabs and drive buttons are targets too.
// Files of this computer go as the OS's drag, so other apps take them as
// well (ADR-0040). Files dragged in from other apps land on the same targets
// (ADR-0049).

const rowOf = (e: DragEvent): number | null => {
  const el = (e.target as HTMLElement).closest<HTMLElement>("[data-row]")
  return el ? Number(el.dataset.row) : null
}

/** Drag-source and drop-target handlers of a panel's view body. */
export function panelDnd(side: Side) {
  return {
    onDragStart(e: DragEvent): void {
      const row = rowOf(e)
      const p = useListingStore.getState()[side]
      const index = row === null ? -1 : row - parentRows(p)
      const item = index >= 0 ? pageStoreOf(side).getItem(index) : undefined
      if (row === null || !item) {
        e.preventDefault()
        return
      }
      // An unmarked row drags itself, not the marks.
      if (!marksDescriptor(side) || !isMarked(marksOf(side), index, item.id)) {
        markNone(side)
        moveCursor(side, row)
      }
      if (!dragStart(side, e.nativeEvent)) e.preventDefault()
    },
    ...dropTarget(
      side,
      () => {
        const p = useListingStore.getState()[side]
        // An archive panel takes no drops (archives are read-only, ADR-0030).
        return p.archive ? null : panelTarget(side)
      },
      // The list scrolls; the area around it does not, so its frame stays put.
      (el) => el.closest<HTMLElement>("[data-menu-area]"),
    ),
  }
}

/** Dropping a panel's items on its own folder does nothing (copy here is Shift+F5). */
function onOwnFolder(from: Side | null, side: Side, t: CopyTarget): boolean {
  if (from !== side) return false
  const own = useListingStore.getState()[from]
  return (
    (t.dirId !== null && t.dirId === own.dirId) ||
    (t.remoteDirId !== undefined && t.remoteDirId === own.remote?.dirId)
  )
}

/**
 * Drop handlers for anything that stands for a folder of `side`'s panel. The
 * element itself (class drop-target) shows the hover, or the one `shownOn` names.
 */
export function dropTarget(
  side: Side,
  target: () => CopyTarget | null,
  shownOn: (el: HTMLElement) => HTMLElement | null = (el) => el,
) {
  const shown = (e: DragEvent): HTMLElement | null => shownOn(e.currentTarget as HTMLElement)
  const accepts = (e: DragEvent): boolean =>
    (isPanelDrag(e.dataTransfer) || foreignFiles(e.dataTransfer)) && target() !== null
  return {
    onDragOver(e: DragEvent): void {
      if (!accepts(e)) return
      e.preventDefault()
      // The OS's drag of files is always answered with a copy: Shift still moves,
      // read at the drop. Answering "move" would let the other app delete its
      // files while they are still being copied here.
      const inApp = ownDrag(e.dataTransfer) === null && !foreignFiles(e.dataTransfer)
      e.dataTransfer.dropEffect = e.shiftKey && inApp ? "move" : "copy"
      const t = target()
      const nothing = t !== null && onOwnFolder(ownDrag<Side>(e.dataTransfer), side, t)
      showDropOver(nothing ? null : shown(e))
    },
    onDragLeave(e: DragEvent): void {
      leaveDrop(e, shown(e))
    },
    onDrop(e: DragEvent): void {
      showDropOver(null)
      const from = dragSource(e.nativeEvent)
      const t = target()
      if (!from && t && foreignFiles(e.dataTransfer)) {
        e.preventDefault()
        flashDrop(shown(e))
        // Read now: the list is empty once the event is over.
        void dropFiles(side, t, Array.from(e.dataTransfer.files), e.shiftKey)
        return
      }
      if (!from || !t) return
      e.preventDefault()
      endOwnDrag()
      if (onOwnFolder(from, side, t)) return
      flashDrop(shown(e))
      dropOn(from, t, e.shiftKey)
    },
  }
}

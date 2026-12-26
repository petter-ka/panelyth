import { flashDrop, foreignFiles, leaveDrop, showDropOver } from "@panelyth/renderer-core"
import { useEffect, type DragEvent } from "react"
import { notify } from "../features/clipboard/clipboard"
import { isScanning, openFolderDialog, useFolderStore } from "../features/folder/folderStore"
import { askDropTransfer, takeDrop } from "../features/jobs/jobsStore"
import { useStartupStore } from "../features/settings/startupFolder"
import { useSidecarStore } from "../features/system/sidecarStore"
import { EmptyState } from "./EmptyState"
import { FolderSummary } from "./FolderSummary"
import { FolderToolbar } from "./FolderToolbar"
import { GridPlaceholder } from "./GridPlaceholder"
import { BatchBar } from "./jobs/BatchBar"
import { JobsPanel } from "./jobs/JobsPanel"
import { TileView } from "./tiles/TileView"
import { t } from "@panelyth/i18n"

/**
 * A failed open keeps the current folder on screen; the error is announced
 * instead of replacing it.
 */
function useOpenErrorNotice(): void {
  const error = useFolderStore((s) => s.error)
  const hasItems = useFolderStore((s) => (s.query?.total ?? 0) > 0)
  useEffect(() => {
    if (error && hasItems) notify(error, "error")
  }, [error, hasItems])
}

function Body() {
  const state = useSidecarStore((s) => s.status?.state ?? null)
  const lastError = useSidecarStore((s) => s.status?.lastError ?? s.error)
  const folder = useFolderStore((s) => s.folder)
  const opening = useFolderStore((s) => s.opening)
  const error = useFolderStore((s) => s.error)
  const hasItems = useFolderStore((s) => (s.query?.total ?? 0) > 0)
  const scanning = useFolderStore((s) => isScanning(s.progress, s.folder))
  const starting = useStartupStore((s) => s.pending)

  if (state === "failed") {
    return (
      <EmptyState
        tone="danger"
        title={t("The Panelyth backend stopped")}
        description={
          lastError ??
          t(
            "The background service could not be started. Restart Panelyth; details are in the log.",
          )
        }
      />
    )
  }
  if (state !== "ready") return <GridPlaceholder />
  if (error && !hasItems) {
    return <EmptyState tone="danger" title={t("Couldn't open the folder")} description={error} />
  }
  // The first folder is on its way: tiles to come, not "No folder open".
  if (!folder && (starting || opening)) return <GridPlaceholder />
  if (!folder) {
    return (
      <EmptyState
        title={t("No folder open")}
        description={t("Open a folder to start browsing images and videos.")}
        action={
          <button
            type="button"
            className="h-8 rounded-md bg-accent px-3 text-xs text-accent-foreground"
            disabled={opening}
            onClick={() => void openFolderDialog()}
          >
            {t("Open folder…")}
          </button>
        }
      />
    )
  }
  if (hasItems) return <TileView />
  if (scanning || opening) return <GridPlaceholder />
  return (
    <EmptyState
      title={t("No images or videos here")}
      description={t("This folder has no supported images, videos or subfolders.")}
    />
  )
}

/**
 * Files from another app (ADR-0049) dropped anywhere but on a folder tile go
 * into the open folder. This view's own tiles are in that folder already.
 */
const folderDrop = {
  onDragOver(e: DragEvent<HTMLElement>): void {
    // A folder tile under the pointer has taken it.
    if (e.defaultPrevented) return
    if (!foreignFiles(e.dataTransfer) || !useFolderStore.getState().folder) {
      showDropOver(null)
      return
    }
    e.preventDefault()
    e.dataTransfer.dropEffect = "copy"
    showDropOver(e.currentTarget)
  },
  onDragLeave: leaveDrop,
  onDrop(e: DragEvent<HTMLElement>): void {
    showDropOver(null)
    const folder = useFolderStore.getState().folder
    if (!folder || !foreignFiles(e.dataTransfer)) return
    const payload = takeDrop(e.dataTransfer)
    if (!payload) return
    e.preventDefault()
    flashDrop(e.currentTarget)
    askDropTransfer(payload, folder.path, folder.name)
  },
}

export function ContentPane() {
  useOpenErrorNotice()
  return (
    <main
      aria-label={t("Content")}
      data-pane="content"
      className="glass-region flex h-full min-h-0 min-w-0 flex-col"
    >
      <FolderToolbar />
      <FolderSummary />
      {/* Canvas: the neutral field media is shown on. */}
      <div
        className="drop-target drop-area min-h-0 flex-1 overflow-hidden bg-canvas"
        data-testid="content-drop"
        {...folderDrop}
      >
        <Body />
        <BatchBar />
        <JobsPanel />
      </div>
    </main>
  )
}

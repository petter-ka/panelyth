# ADR-0049 — Files Dropped from Other Apps

## Status

Accepted (2026-12-02), at the owner's request, outside the stage list, like ADR-0040, whose last open point it
answers. Amends ADR-0027 (one new method in both profiles), ADR-0026 (a session budget for drops) and CFR-27 (drag
and drop takes files from other apps).

## Context

- ADR-0040 drags files out of both apps. Files dragged in from a file manager were refused.
- The page that receives a drop gets `File` objects without paths. Electron's `webUtils.getPathForFile` gives the path
  of a `File`, in the preload only. A `File` that a page builds itself has none.
- ADR-0027 keeps paths out of the renderer: actions take entry ids or selection descriptors.
- Copy and move jobs, the copy dialogs and uploads all take a selection of a query session.

## Decision

- **One method, `drag.take`** (both profiles). The page hands the dropped `File` objects to the preload. The preload
  reads their paths and leaves out any `File` that has none. Main checks the paths (absolute, at most 10,000, at most
  1,000,000 characters) and Go answers.
- **Go makes a selection of them.** It reads each item from disk (links are not followed), writes it to the index as
  find results are written, in chunks of 1,000, and opens a session over exactly those entries. The result is
  `{ selection, count, missing, folder }`. A whole drive, and an item that can't be read, count as missing.
- **The session has its own owner** (`drop`, 4 sessions), so a drop never closes a folder of the app it lands on.
- **Everything after that is as before.** The selection goes to the copy dialog and the job queue the app already has.
- **Where files can be dropped:**
  - commander: a panel, a tab, a drive button and a node of the folder tree, as in-app drags. Shift moves. A panel on
    a connection uploads. An archive panel takes nothing. "Show the copy dialog on a drop" applies.
  - viewer: a folder tile, a place or folder in the sidebar, and anywhere else on the content pane (the open folder).
    The app asks whether to copy or move.
- **The target shows itself:** the one under the pointer is framed and tinted, and the one that took the drop flashes
  once (`dropHover.ts`, `.drop-target` in `@panelyth/ui`). In-app drags use the same look. The element is marked
  directly, so a drag renders nothing in React. No motion under `prefers-reduced-motion`.
- **The answer to the other app is always "copy".** A file manager that is told "move" deletes its files itself,
  while they are still being copied here. A move is done by our own job.
- **A drop on the folder that holds the items does nothing** and says so (`folder`).
- **Not taken:** pictures dragged out of a web page. They have no file behind them; their drag carries HTML, and a
  file manager's does not.

## Consequences

- A page still can't name a path. It can only pass on files the user dropped on it, or picked.
- An in-app drag whose marker ended early (ADR-0040) is now taken as files from another app. They are the same files.
- Like a paste, the viewer copies every dropped file, including those it does not show.
- A program that deletes its temporary files right after the drop (some archive tools) may do so before the job reads
  them. Those items fail in the job, which says so.
- FR-01 lists drag and drop as a way to open a folder in the viewer. That is still open: a folder dropped on the
  viewer is copied or moved, after the question.
- Measured: 1,000 dropped files become a selection in 42 ms (`BenchmarkDragTake`, files already in the index).
- The e2e spec drops files that have real paths, through a synthetic drop event. The OS's own drag is checked by hand.

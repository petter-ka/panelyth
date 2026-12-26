import { webUtils } from "electron"

/**
 * The paths of files dropped from another app (ADR-0049). Only a File the
 * user dropped has one: a File a page builds itself gives "", and is left out.
 */
export const droppedPaths = (files: readonly File[]): string[] =>
  files.map((file) => webUtils.getPathForFile(file)).filter((path) => path !== "")

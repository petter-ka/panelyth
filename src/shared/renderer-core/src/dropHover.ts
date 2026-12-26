// The look of a drop target (ADR-0049): the one under the pointer is framed,
// and the one that took a drop flashes once. A dragover fires many times a
// second, so this marks the element itself (data-drop-over, data-dropped;
// @panelyth/ui styles.css draws both) and renders nothing in React.

/** How long the flash shows; the same as `drop-flash` in styles.css. */
export const DROP_FLASH_MS = 350

let over: HTMLElement | null = null

/** The drop target under the pointer, or null once there is none. */
export function showDropOver(el: HTMLElement | null): void {
  if (over === el) return
  over?.removeAttribute("data-drop-over")
  over = el
  el?.setAttribute("data-drop-over", "")
}

/** The pointer left `el` (not for one of its children). */
export function leaveDrop(
  e: { currentTarget: Element; relatedTarget: unknown },
  el?: HTMLElement | null,
): void {
  const target = el ?? e.currentTarget
  if (e.relatedTarget instanceof Node && target.contains(e.relatedTarget)) return
  if (over === target) showDropOver(null)
}

/** `el` took the drop: it flashes once. */
export function flashDrop(el: HTMLElement | null): void {
  showDropOver(null)
  if (!el) return
  el.setAttribute("data-dropped", "")
  setTimeout(() => el.removeAttribute("data-dropped"), DROP_FLASH_MS)
}

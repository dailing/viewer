export function readingPositionKey(scope: "chat" | "file", id: string): string {
  return `viewer.readingPosition.v1:${scope}:${id}`;
}

export function readReadingPosition<T>(key: string, parse: (value: unknown) => T | undefined): T | undefined {
  const raw = localStorage.getItem(key);
  if (raw === null) return undefined;
  try {
    return parse(JSON.parse(raw) as unknown);
  } catch {
    return undefined;
  }
}

export function writeReadingPosition(key: string, value: unknown): void {
  try {
    localStorage.setItem(key, JSON.stringify(value));
  } catch {
    // A full or unavailable localStorage must not interrupt scrolling.
  }
}

export function clearReadingPosition(key: string): void {
  try {
    localStorage.removeItem(key);
  } catch {
    // Best-effort browser-local UI state.
  }
}

/** Re-apply a manual reading anchor while diagrams, fonts and images settle.
 * Any direct interaction with the viewport cancels the pending restoration. */
export function stabilizeScrollRestore(scroller: HTMLElement, apply: () => void, durationMs = 1200): () => void {
  let active = true;
  const run = (): void => { if (active) apply(); };
  const observer = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(run);
  observer?.observe(scroller);
  for (const child of Array.from(scroller.children).slice(0, 500)) {
    if (child instanceof HTMLElement) observer?.observe(child);
  }
  const timer = setTimeout(cancel, durationMs);
  scroller.addEventListener("wheel", cancel, { passive: true });
  scroller.addEventListener("pointerdown", cancel, { passive: true });
  scroller.addEventListener("touchstart", cancel, { passive: true });
  scroller.addEventListener("keydown", cancel);
  run();

  function cancel(): void {
    if (!active) return;
    active = false;
    clearTimeout(timer);
    observer?.disconnect();
    scroller.removeEventListener("wheel", cancel);
    scroller.removeEventListener("pointerdown", cancel);
    scroller.removeEventListener("touchstart", cancel);
    scroller.removeEventListener("keydown", cancel);
  }

  return cancel;
}

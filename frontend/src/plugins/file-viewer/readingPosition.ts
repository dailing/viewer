import {
  clearReadingPosition,
  readReadingPosition,
  readingPositionKey,
  writeReadingPosition,
} from "../../shell/readingPositions";

export interface DomReadingAnchor {
  path: number[];
  tag: string;
  text: string;
  offset: number;
  ratio: number;
}

export type FileReadingPosition =
  | { kind: "dom"; top: number; ratio: number; anchor?: DomReadingAnchor }
  | { kind: "line"; top: number; ratio: number; line: number; offset: number }
  | { kind: "pdf"; top: number; ratio: number; page: number; pageRatio: number };

function scrollRatio(scroller: HTMLElement): number {
  return scroller.scrollTop / Math.max(1, scroller.scrollHeight - scroller.clientHeight);
}

/** Capture a semantic DOM anchor for rendered documents. The element text is
 * preferred over child indices so inserted siblings do not move the target. */
export function captureDomAnchor(wrap: HTMLElement, root: HTMLElement): DomReadingAnchor | null {
  if (wrap.scrollTop === 0) return null;
  const top = wrap.getBoundingClientRect().top;
  const path: number[] = [];
  let current: Element = root;
  for (let depth = 0; depth < 8; depth += 1) {
    let next: Element | null = null;
    let index = 0;
    for (const child of Array.from(current.children)) {
      if (child.getBoundingClientRect().bottom > top + 2) {
        next = child;
        break;
      }
      index += 1;
    }
    if (next === null) break;
    path.push(index);
    current = next;
  }
  if (path.length === 0) return null;
  return {
    path,
    tag: current.tagName.toLowerCase(),
    text: (current.textContent ?? "").replace(/\s+/g, " ").trim().slice(0, 80),
    offset: current.getBoundingClientRect().top - top,
    ratio: scrollRatio(wrap),
  };
}

export function restoreDomAnchor(
  wrap: HTMLElement,
  root: HTMLElement,
  anchor: DomReadingAnchor,
  setScroll: (value: number) => void = (value) => { wrap.scrollTop = value; },
): void {
  if (anchor.text !== "") {
    for (const element of Array.from(root.querySelectorAll(anchor.tag))) {
      const text = (element.textContent ?? "").replace(/\s+/g, " ").trim();
      if (text.startsWith(anchor.text)) {
        const delta = element.getBoundingClientRect().top - wrap.getBoundingClientRect().top - anchor.offset;
        setScroll(wrap.scrollTop + delta);
        return;
      }
    }
  }
  let current: Element = root;
  for (const index of anchor.path) {
    const next = current.children.item(index);
    if (next === null) {
      setScroll(anchor.ratio * Math.max(1, wrap.scrollHeight - wrap.clientHeight));
      return;
    }
    current = next;
  }
  const delta = current.getBoundingClientRect().top - wrap.getBoundingClientRect().top - anchor.offset;
  setScroll(wrap.scrollTop + delta);
}

export function captureDomReadingPosition(wrap: HTMLElement, root: HTMLElement | null): FileReadingPosition | null {
  if (root === null || wrap.scrollTop <= 2) return null;
  const anchor = captureDomAnchor(wrap, root) ?? undefined;
  return { kind: "dom", top: wrap.scrollTop, ratio: scrollRatio(wrap), anchor };
}

export function captureLineReadingPosition(scroller: HTMLElement, textElement: HTMLElement = scroller): FileReadingPosition | null {
  if (scroller.scrollTop <= 2) return null;
  const declared = Number.parseFloat(getComputedStyle(textElement).lineHeight);
  const lineHeight = Number.isFinite(declared) && declared > 0 ? declared : 20;
  const line = Math.floor(scroller.scrollTop / lineHeight);
  return {
    kind: "line",
    top: scroller.scrollTop,
    ratio: scrollRatio(scroller),
    line,
    offset: scroller.scrollTop - line * lineHeight,
  };
}

export function capturePdfReadingPosition(scroller: HTMLElement): FileReadingPosition | null {
  if (scroller.scrollTop <= 2) return null;
  const scrollerRect = scroller.getBoundingClientRect();
  for (const element of scroller.querySelectorAll<HTMLElement>(".pdf-page")) {
    const rect = element.getBoundingClientRect();
    const contentTop = rect.top - scrollerRect.top + scroller.scrollTop;
    if (contentTop + rect.height > scroller.scrollTop && rect.height > 0) {
      return {
        kind: "pdf",
        top: scroller.scrollTop,
        ratio: scrollRatio(scroller),
        page: Number(element.dataset.page ?? 1),
        pageRatio: (scroller.scrollTop - contentTop) / rect.height,
      };
    }
  }
  return null;
}

export function restoreFileReadingPosition(
  scroller: HTMLElement,
  root: HTMLElement | null,
  position: FileReadingPosition,
  textElement: HTMLElement = scroller,
): boolean {
  if (position.kind === "pdf") {
    for (const element of scroller.querySelectorAll<HTMLElement>(".pdf-page")) {
      if (Number(element.dataset.page ?? 0) !== position.page) continue;
      const rect = element.getBoundingClientRect();
      const scrollerRect = scroller.getBoundingClientRect();
      scroller.scrollTop = rect.top - scrollerRect.top + scroller.scrollTop + position.pageRatio * rect.height;
      return true;
    }
    scroller.scrollTop = scroller.scrollHeight;
    return false;
  }
  if (position.kind === "line") {
    const declared = Number.parseFloat(getComputedStyle(textElement).lineHeight);
    const lineHeight = Number.isFinite(declared) && declared > 0 ? declared : 20;
    scroller.scrollTop = position.line * lineHeight + position.offset;
    return true;
  }
  if (position.anchor && root !== null) restoreDomAnchor(scroller, root, position.anchor);
  else scroller.scrollTop = position.ratio * Math.max(1, scroller.scrollHeight - scroller.clientHeight);
  return true;
}

function finite(value: unknown): value is number {
  return typeof value === "number" && Number.isFinite(value);
}

function parseDomAnchor(value: unknown): DomReadingAnchor | undefined {
  if (value === null || typeof value !== "object") return undefined;
  const anchor = value as Record<string, unknown>;
  if (!Array.isArray(anchor.path) || !anchor.path.every((part) => Number.isInteger(part) && part >= 0)) return undefined;
  if (typeof anchor.tag !== "string" || typeof anchor.text !== "string" || !finite(anchor.offset) || !finite(anchor.ratio)) return undefined;
  return { path: [...anchor.path], tag: anchor.tag, text: anchor.text, offset: anchor.offset, ratio: anchor.ratio };
}

export function parseFileReadingPosition(value: unknown): FileReadingPosition | undefined {
  if (value === null || typeof value !== "object") return undefined;
  const position = value as Record<string, unknown>;
  if (!finite(position.top) || position.top < 0 || !finite(position.ratio) || position.ratio < 0) return undefined;
  if (position.kind === "line") {
    if (!Number.isInteger(position.line) || (position.line as number) < 0 || !finite(position.offset)) return undefined;
    return { kind: "line", top: position.top, ratio: position.ratio, line: position.line as number, offset: position.offset };
  }
  if (position.kind === "pdf") {
    if (!Number.isInteger(position.page) || (position.page as number) < 1 || !finite(position.pageRatio)) return undefined;
    return { kind: "pdf", top: position.top, ratio: position.ratio, page: position.page as number, pageRatio: position.pageRatio };
  }
  if (position.kind === "dom") {
    const anchor = position.anchor === undefined ? undefined : parseDomAnchor(position.anchor);
    if (position.anchor !== undefined && anchor === undefined) return undefined;
    return { kind: "dom", top: position.top, ratio: position.ratio, anchor };
  }
  return undefined;
}

function storageKey(path: string, mode: string): string {
  return readingPositionKey("file", `${mode}:${path}`);
}

export function loadFileReadingPosition(path: string, mode: string): FileReadingPosition | undefined {
  return readReadingPosition(storageKey(path, mode), parseFileReadingPosition);
}

export function storeFileReadingPosition(path: string, mode: string, position: FileReadingPosition): void {
  writeReadingPosition(storageKey(path, mode), position);
}

export function clearFileReadingPosition(path: string, mode: string): void {
  clearReadingPosition(storageKey(path, mode));
}

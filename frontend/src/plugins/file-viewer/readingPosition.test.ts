import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  captureDomReadingPosition,
  clearFileReadingPosition,
  loadFileReadingPosition,
  parseFileReadingPosition,
  restoreFileReadingPosition,
  storeFileReadingPosition,
  type FileReadingPosition,
} from "./readingPosition";

function storageMock(): Storage {
  const values = new Map<string, string>();
  return {
    get length() { return values.size; },
    clear: () => values.clear(),
    getItem: (key) => values.get(key) ?? null,
    key: (index) => [...values.keys()][index] ?? null,
    removeItem: (key) => { values.delete(key); },
    setItem: (key, value) => { values.set(key, value); },
  };
}

function element(rect: { top: number; bottom?: number; height?: number }, tag = "p", text = "target"): HTMLElement {
  return {
    tagName: tag.toUpperCase(),
    textContent: text,
    children: [],
    getBoundingClientRect: () => ({
      top: rect.top,
      bottom: rect.bottom ?? rect.top + (rect.height ?? 100),
      height: rect.height ?? 100,
    }),
  } as unknown as HTMLElement;
}

describe("file reading positions", () => {
  beforeEach(() => { vi.stubGlobal("localStorage", storageMock()); });

  it("persists positions independently by absolute path and preview mode", () => {
    const rendered: FileReadingPosition = { kind: "line", top: 240, ratio: 0.4, line: 12, offset: 0 };
    const source: FileReadingPosition = { kind: "line", top: 100, ratio: 0.2, line: 5, offset: 0 };
    storeFileReadingPosition("/tmp/a.md", "render", rendered);
    storeFileReadingPosition("/tmp/a.md", "source", source);
    storeFileReadingPosition("/tmp/b.md", "render", { kind: "pdf", top: 500, ratio: 0.5, page: 4, pageRatio: 0.25 });
    expect(loadFileReadingPosition("/tmp/a.md", "render")).toEqual(rendered);
    expect(loadFileReadingPosition("/tmp/a.md", "source")).toEqual(source);
    expect(loadFileReadingPosition("/tmp/b.md", "render")?.kind).toBe("pdf");
    clearFileReadingPosition("/tmp/a.md", "render");
    expect(loadFileReadingPosition("/tmp/a.md", "render")).toBeUndefined();
    expect(loadFileReadingPosition("/tmp/a.md", "source")).toEqual(source);
  });

  it("validates stored discriminated unions and semantic anchors", () => {
    expect(parseFileReadingPosition({ kind: "pdf", top: 10, ratio: 0.1, page: 0, pageRatio: 0 })).toBeUndefined();
    expect(parseFileReadingPosition({ kind: "line", top: 10, ratio: 0.1, line: -1, offset: 0 })).toBeUndefined();
    expect(parseFileReadingPosition({ kind: "dom", top: 10, ratio: 0.1, anchor: { path: [0, "bad"], tag: "p", text: "x", offset: 0, ratio: 0.1 } })).toBeUndefined();
    expect(parseFileReadingPosition({ kind: "dom", top: 10, ratio: 0.1 })).toEqual({ kind: "dom", top: 10, ratio: 0.1, anchor: undefined });
  });

  it("captures a rendered block and restores its viewport-relative offset", () => {
    const first = element({ top: -100, bottom: 50 });
    const second = element({ top: 120, bottom: 300 }, "h2", "Section target");
    const root = { children: [first, second] } as unknown as HTMLElement;
    const wrap = {
      scrollTop: 200,
      scrollHeight: 1000,
      clientHeight: 400,
      getBoundingClientRect: () => ({ top: 100 }),
    } as unknown as HTMLElement;
    const captured = captureDomReadingPosition(wrap, root);
    expect(captured).toMatchObject({ kind: "dom", top: 200 });
    expect(captured?.kind === "dom" ? captured.anchor : undefined).toMatchObject({ path: [1], tag: "h2", text: "Section target", offset: 20 });

    const restoredElement = element({ top: 140 }, "h2", "Section target continued");
    const restoredRoot = { querySelectorAll: () => [restoredElement] } as unknown as HTMLElement;
    const restored = restoreFileReadingPosition(wrap, restoredRoot, captured as FileReadingPosition);
    expect(restored).toBe(true);
    expect(wrap.scrollTop).toBe(220);
  });

  it("falls back to the document end when a saved PDF page no longer exists", () => {
    const wrap = {
      scrollTop: 100,
      scrollHeight: 800,
      clientHeight: 400,
      querySelectorAll: () => [],
      getBoundingClientRect: () => ({ top: 0 }),
    } as unknown as HTMLElement;
    const restored = restoreFileReadingPosition(wrap, null, { kind: "pdf", top: 400, ratio: 0.5, page: 9, pageRatio: 0.2 });
    expect(restored).toBe(false);
    expect(wrap.scrollTop).toBe(800);
  });
});

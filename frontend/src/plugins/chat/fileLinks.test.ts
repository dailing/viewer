import { describe, expect, it } from "vitest";
import { renderMarkdown } from "../../utils/markdownRender";
import { parseViewerFilePath, viewerFileLinkOpensNewPane } from "./fileLinks";

describe("Viewer file links", () => {
  it("resolves absolute paths and decodes URL-escaped file names", () => {
    expect(parseViewerFilePath("viewer-file:///mnt/a/runtime.go")).toBe("/mnt/a/runtime.go");
    expect(parseViewerFilePath("viewer-file:///mnt/a/space%20file%23%3F.txt")).toBe("/mnt/a/space file#?.txt");
    expect(parseViewerFilePath("viewer-file:///mnt/%E6%96%87%E4%BB%B6.md")).toBe("/mnt/文件.md");
  });

  it("rejects other schemes, relative paths, authorities, and unsupported suffixes", () => {
    for (const href of [
      "https://example.com/viewer-file:///mnt/a",
      "file:///mnt/a",
      "viewer-file://server/mnt/a",
      "viewer-file:relative/a",
      "viewer-file:///mnt/a?line=3",
      "viewer-file:///mnt/a#L3",
      "viewer-file:///mnt/a/%00",
    ]) {
      expect(parseViewerFilePath(href), href).toBeNull();
    }
  });

  it("rejects malformed URL escapes", () => {
    expect(parseViewerFilePath("viewer-file:///mnt/a/%ZZ")).toBeNull();
  });

  it("uses browser-style modified clicks to force a new pane", () => {
    expect(viewerFileLinkOpensNewPane({ ctrlKey: false, metaKey: false })).toBe(false);
    expect(viewerFileLinkOpensNewPane({ ctrlKey: true, metaKey: false })).toBe(true);
    expect(viewerFileLinkOpensNewPane({ ctrlKey: false, metaKey: true })).toBe(true);
  });

  it("passes explicit file links through the production Markdown renderer", () => {
    const rendered = renderMarkdown("[space file](<viewer-file:///mnt/a/space file.txt>)");
    expect(rendered).toContain('<a href="viewer-file:///mnt/a/space%20file.txt">space file</a>');
    expect(parseViewerFilePath("viewer-file:///mnt/a/space%20file.txt")).toBe("/mnt/a/space file.txt");
  });
});

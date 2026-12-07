const VIEWER_FILE_PREFIX = "viewer-file:///";

/** Browser-style modified clicks force a new pane; ordinary clicks follow Shell openMode. */
export function viewerFileLinkOpensNewPane(event: Pick<MouseEvent, "ctrlKey" | "metaKey">): boolean {
  return event.ctrlKey || event.metaKey;
}

/** Resolve the explicit Chat file-link scheme to an absolute local path. */
export function parseViewerFilePath(href: string): string | null {
  if (!href.startsWith(VIEWER_FILE_PREFIX)) return null;
  try {
    const url = new URL(href);
    if (url.protocol !== "viewer-file:" || url.host !== "" || url.search !== "" || url.hash !== "") return null;
    const path = decodeURIComponent(url.pathname);
    if (!path.startsWith("/") || path.includes("\0")) return null;
    return path;
  } catch {
    return null;
  }
}

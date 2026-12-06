const VIEWER_FILE_PREFIX = "viewer-file:///";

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

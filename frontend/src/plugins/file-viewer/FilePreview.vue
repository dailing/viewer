<script setup lang="ts">
/**
 * File preview area: routes by extension — image / video (ticket URL streamed
 * by the gateway's by-reference data plane, framework §6.2), markdown / html /
 * latex / notebook (rendered, with a source mode toggled from the pane chrome),
 * otherwise utf-8 text. Oversized reads come back as `too_large` and binary
 * files as base64; both get a plain notice instead of a preview.
 *
 * Open files are watched server-side (file:_:watch, renewed on an interval;
 * the server entry expires if the browser dies): an external change pushes
 * one `file:_:changed` event and the preview reloads. The watch RPC reply
 * doubles as a digest heartbeat — after a background-tab throttle or bus
 * reconnect, a baseline mismatch triggers the same reload. The pane chrome's
 * refresh action bumps `reloadTick` for a manual re-read.
 */
import { computed, inject, nextTick, onMounted, onUnmounted, ref, watch } from "vue";

import { RpcError } from "@viewer/bus-sdk";
import type { BusFrame } from "@viewer/bus-sdk";

import type { PluginCtx } from "../../shell/ctx";
import ReadingPositionButton from "../../shell/ReadingPositionButton.vue";
import { stabilizeScrollRestore } from "../../shell/readingPositions";
import { renderMarkdown, renderMermaidIn } from "../../utils/markdownRender";
import { randomUUID } from "../../utils/randomUUID";
import type { PreviewMode } from "./instanceStore";
import NotebookPreview from "./NotebookPreview.vue";
import PdfPreview from "./PdfPreview.vue";
import TexPreview from "./TexPreview.vue";
import VideoPreview from "./VideoPreview.vue";
import {
  captureDomReadingPosition,
  captureLineReadingPosition,
  clearFileReadingPosition,
  loadFileReadingPosition,
  restoreFileReadingPosition,
  storeFileReadingPosition,
  type FileReadingPosition,
} from "./readingPosition";
import { fileTicketUrl, readFile } from "../../services/fileData";
import { formatBytes } from "../../services/formatBytes";
import { kindForPath } from "../../services/fileTypes";

const props = defineProps<{
  path: string | null;
  mode: PreviewMode;
  /** Bumped by the pane's manual-refresh action; forces a re-read. */
  reloadTick: number;
  /** PDF margin crop percentages (0–100 per axis); a change remounts PdfPreview. */
  trimX: number;
  trimY: number;
  /** PDF theme mapping toggle; purely presentational, no refetch on change. */
  themeMap: boolean;
}>();

const injectedCtx = inject<PluginCtx>("pluginCtx");
if (injectedCtx === undefined) throw new Error("FilePreview must be mounted inside PluginPaneHost");
const ctx: PluginCtx = injectedCtx;

const TEXT_MAX_BYTES = 4 * 1024 * 1024;
const WATCH_RENEW_MS = 60_000;

type Status = "empty" | "loading" | "ready" | "too-large" | "binary" | "deleted" | "error";
interface PositionPreview {
  captureReadingPosition: () => FileReadingPosition | null;
  restoreReadingPosition: (position: FileReadingPosition) => boolean;
}

interface WatchReply {
  path: string;
  exists: boolean;
  sha256?: string;
}

const status = ref<Status>("empty");
const error = ref("");
const limit = ref(0);
const text = ref("");
const imageUrl = ref("");
const videoUrl = ref("");
/** Path whose content is on screen; same-path reloads keep the old render mounted. */
let loadedPath: string | null = null;
let loadGeneration = 0;
const rootRef = ref<HTMLElement | null>(null);
const renderedRef = ref<HTMLElement | null>(null);
/** Bumped by server change events; PdfPreview reloads in place and disposes
 * superseded rasters instead of being remounted. */
const autoTick = ref(0);
const pdfRef = ref<PositionPreview | null>(null);
const texRef = ref<PositionPreview | null>(null);
const notebookRef = ref<PositionPreview | null>(null);
const savedReadingPosition = ref<FileReadingPosition | undefined>();
const previewReady = ref(false);
const returnDismissed = ref(false);
const returnLoading = ref(false);
let readingInteraction = false;
let readingPositionTimer: ReturnType<typeof setTimeout> | undefined;
let cancelReadingRestore: (() => void) | undefined;
let pdfRemountPosition: FileReadingPosition | null = null;

const kind = computed(() => (props.path === null ? null : kindForPath(props.path)));
const pdfKey = computed(() => `${props.path ?? ""}:${props.trimX}x${props.trimY}`);
const rendered = computed(() =>
  kind.value === "markdown" && props.mode === "render" && status.value === "ready"
    ? renderMarkdown(text.value)
    : "",
);

function supportsReadingPosition(path: string | null, mode: PreviewMode): boolean {
  if (path === null) return false;
  const previewKind = kindForPath(path);
  return ["text", "markdown", "latex", "notebook", "pdf"].includes(previewKind)
    || (previewKind === "html" && mode === "source");
}

function captureReadingPosition(path = props.path, mode = props.mode): FileReadingPosition | null {
  if (!supportsReadingPosition(path, mode) || path === null) return null;
  const previewKind = kindForPath(path);
  if (previewKind === "pdf") return pdfRef.value?.captureReadingPosition() ?? null;
  if (previewKind === "notebook") return notebookRef.value?.captureReadingPosition() ?? null;
  if (previewKind === "latex" && mode === "render") return texRef.value?.captureReadingPosition() ?? null;
  if (previewKind === "markdown" && mode === "render") {
    return renderedRef.value ? captureDomReadingPosition(renderedRef.value, renderedRef.value) : null;
  }
  const scroller = rootRef.value?.querySelector<HTMLElement>(".preview-text");
  return scroller ? captureLineReadingPosition(scroller) : null;
}

function restoreReadingPosition(position: FileReadingPosition): boolean {
  if (!previewReady.value || props.path === null) return false;
  const previewKind = kindForPath(props.path);
  if (previewKind === "pdf") return pdfRef.value?.restoreReadingPosition(position) ?? false;
  if (previewKind === "notebook") return notebookRef.value?.restoreReadingPosition(position) ?? false;
  if (previewKind === "latex" && props.mode === "render") return texRef.value?.restoreReadingPosition(position) ?? false;
  const scroller = previewKind === "markdown" && props.mode === "render"
    ? renderedRef.value
    : rootRef.value?.querySelector<HTMLElement>(".preview-text");
  if (!scroller) return false;
  if (position.kind === "pdf") return false;
  cancelReadingRestore?.();
  let restored = false;
  cancelReadingRestore = stabilizeScrollRestore(scroller, () => {
    restored = restoreFileReadingPosition(scroller, scroller, position);
  });
  return restored;
}

function prepareReadingPosition(path: string | null, mode: PreviewMode): void {
  if (readingPositionTimer !== undefined) { clearTimeout(readingPositionTimer); readingPositionTimer = undefined; }
  cancelReadingRestore?.();
  savedReadingPosition.value = path ? loadFileReadingPosition(path, mode) : undefined;
  previewReady.value = false;
  returnDismissed.value = false;
  returnLoading.value = false;
  readingInteraction = false;
}

function saveReadingPosition(path = props.path, mode = props.mode): void {
  if (!readingInteraction || !path || !supportsReadingPosition(path, mode)) return;
  const position = captureReadingPosition(path, mode);
  if (position) storeFileReadingPosition(path, mode, position);
  else clearFileReadingPosition(path, mode);
}

function scheduleReadingPositionSave(): void {
  if (!readingInteraction) return;
  if (readingPositionTimer !== undefined) clearTimeout(readingPositionTimer);
  readingPositionTimer = setTimeout(() => {
    readingPositionTimer = undefined;
    saveReadingPosition();
  }, 150);
}

function noteReadingInteraction(): void {
  readingInteraction = true;
  scheduleReadingPositionSave();
}

function onPreviewReady(): void {
  previewReady.value = true;
  const pending = pdfRemountPosition;
  pdfRemountPosition = null;
  if (pending) void nextTick(() => pdfRef.value?.restoreReadingPosition(pending));
}

function returnToSavedReadingPosition(): void {
  const position = savedReadingPosition.value;
  const path = props.path;
  if (!position || !path || returnLoading.value) return;
  returnLoading.value = true;
  readingInteraction = true;
  const restored = restoreReadingPosition(position);
  if (!restored) {
    clearFileReadingPosition(path, props.mode);
    savedReadingPosition.value = undefined;
  }
  returnDismissed.value = true;
  returnLoading.value = false;
}

function onPageHide(): void { saveReadingPosition(); }

async function load(path: string | null, preserveScroll = false): Promise<void> {
  const generation = ++loadGeneration;
  // Watch/refresh reload of the file already on screen: keep the old render
  // mounted while fetching. Unmounting would destroy the scroll position —
  // TexPreview renders async after remount, so no restore could ever stick —
  // and flashing a loading state on every background change is noise.
  const keepMounted =
    preserveScroll && path !== null && path === loadedPath && status.value === "ready";
  if (!keepMounted) {
    status.value = path === null ? "empty" : "loading";
    previewReady.value = false;
    error.value = "";
    text.value = "";
    imageUrl.value = "";
    videoUrl.value = "";
  }
  if (path === null) {
    loadedPath = null;
    return;
  }
  const previewKind = kindForPath(path);
  if (previewKind === "pdf" || previewKind === "notebook") {
    // PdfPreview fetches its own pages; NotebookPreview streams the file via
    // the ticket data plane (bus reads cap at 1 MiB, notebooks with embedded
    // outputs routinely exceed it). The whole-file read is skipped.
    status.value = "ready";
    loadedPath = path;
    return;
  }
  try {
    if (previewKind === "image" || previewKind === "video") {
      // By-reference data plane: the browser streams the bytes straight from
      // the gateway — no base64 over the bus, no size cap, no RPC timeout on
      // large media. ServeContent supports Range requests for video seeking.
      const url = await fileTicketUrl(ctx.bus, path);
      if (generation !== loadGeneration) return;
      if (previewKind === "image") imageUrl.value = url;
      else videoUrl.value = url;
      status.value = "ready";
      loadedPath = path;
      previewReady.value = true;
      return;
    }
    const result = await readFile(ctx.bus, path, TEXT_MAX_BYTES);
    if (generation !== loadGeneration) return;
    if (result.encoding === "base64") {
      status.value = "binary";
      return;
    }
    text.value = result.content;
    status.value = "ready";
    loadedPath = path;
    await nextTick();
    if (generation === loadGeneration && !(previewKind === "latex" && props.mode === "render")) previewReady.value = true;
  } catch (cause) {
    if (generation !== loadGeneration) return;
    if (cause instanceof RpcError && cause.code === "too_large") {
      limit.value = TEXT_MAX_BYTES;
      status.value = "too-large";
    } else {
      error.value = cause instanceof Error ? cause.message : "读取失败";
      status.value = "error";
    }
  }
}

function retryVideo(): void {
  if (props.path !== null) void load(props.path);
}

// --- Server-side watch: one (path, watcher id) per open preview, renewed ---
const watcherId = randomUUID();
let watchedPath: string | null = null;
let lastDigest: string | null = null;
let renewTimer: ReturnType<typeof setInterval> | null = null;

function onWatchReply(reply: WatchReply): void {
  if (reply.path !== props.path) return;
  if (!reply.exists) {
    if (lastDigest !== null) {
      loadGeneration++;
      status.value = "deleted";
    }
    lastDigest = null;
    return;
  }
  const digest = reply.sha256 ?? null;
  if (lastDigest !== null && digest !== null && digest !== lastDigest) {
    // Missed events (background-tab throttle, bus reconnect): the renewal
    // heartbeat found a drift — reload like a change event would.
    autoTick.value += 1;
    void load(props.path, true);
  }
  lastDigest = digest;
}

function unwatchFile(): void {
  if (renewTimer !== null) {
    clearInterval(renewTimer);
    renewTimer = null;
  }
  if (watchedPath !== null) {
    ctx.bus
      .request("file:_:unwatch", { path: watchedPath, watcher: watcherId })
      .catch(() => undefined);
    watchedPath = null;
  }
  lastDigest = null;
}

function watchFile(path: string | null): void {
  unwatchFile();
  if (path === null) return;
  watchedPath = path;
  const renew = (): void => {
    ctx.bus
      .request("file:_:watch", { path, watcher: watcherId })
      .then((reply) => onWatchReply(reply as WatchReply))
      .catch(() => undefined);
  };
  renew();
  renewTimer = setInterval(renew, WATCH_RENEW_MS);
}

ctx.bus.subscribe("file:_:changed", (frame: BusFrame) => {
  const value = frame.value as { path?: string; exists?: boolean; sha256?: string } | null;
  if (value === null || value.path === undefined || value.path !== props.path) return;
  if (value.exists === false) {
    loadGeneration++;
    status.value = "deleted";
    lastDigest = null;
    return;
  }
  lastDigest = value.sha256 ?? lastDigest;
  autoTick.value += 1;
  void load(props.path, true);
});

watch(
  () => props.path,
  (path, previousPath) => {
    if (previousPath && previousPath !== path) saveReadingPosition(previousPath, props.mode);
    prepareReadingPosition(path, props.mode);
    pdfRemountPosition = null;
    watchFile(path);
    void load(path);
  },
  { immediate: true },
);

watch(
  () => props.mode,
  (mode, previousMode) => {
    if (props.path && mode !== previousMode) saveReadingPosition(props.path, previousMode);
    prepareReadingPosition(props.path, mode);
    void nextTick(() => {
      if ((kind.value === "latex" || kind.value === "notebook") && mode === "render") return;
      previewReady.value = status.value === "ready";
    });
  },
);

watch(
  () => [props.trimX, props.trimY],
  () => {
    if (kind.value !== "pdf") return;
    pdfRemountPosition = captureReadingPosition();
    previewReady.value = false;
  },
);

watch(
  () => props.reloadTick,
  () => {
    if (props.path !== null) void load(props.path, true);
  },
);

onMounted(() => {
  window.addEventListener("pagehide", onPageHide);
});

onUnmounted(() => {
  saveReadingPosition();
  if (readingPositionTimer !== undefined) clearTimeout(readingPositionTimer);
  cancelReadingRestore?.();
  window.removeEventListener("pagehide", onPageHide);
  loadGeneration++;
  unwatchFile();
});

// Mermaid fences need a post-render pass once the v-html is in the DOM.
watch([rendered, renderedRef], () => {
  if (rendered.value !== "") void renderMermaidIn(renderedRef.value, "files-preview");
});
</script>

<template>
  <div
    ref="rootRef"
    class="file-preview"
    @pointerdown="noteReadingInteraction"
    @wheel.passive="noteReadingInteraction"
    @touchstart.passive="noteReadingInteraction"
    @keydown="noteReadingInteraction"
  >
    <ReadingPositionButton
      v-if="savedReadingPosition && previewReady && !returnDismissed"
      :loading="returnLoading"
      @pointerdown.stop
      @restore="returnToSavedReadingPosition"
      @dismiss="returnDismissed = true"
    />
    <div v-if="status === 'empty'" class="preview-notice">
      <i class="bi bi-file-earmark"></i>
      <div>从文件列表选择文件</div>
    </div>
    <div v-else-if="status === 'loading'" class="preview-notice">
      <i class="bi bi-arrow-repeat"></i>
      <div>正在加载…</div>
    </div>
    <div v-else-if="status === 'too-large'" class="preview-notice">
      <i class="bi bi-exclamation-circle"></i>
      <div>文件太大，无法预览（上限 {{ formatBytes(limit) }}）</div>
    </div>
    <div v-else-if="status === 'binary'" class="preview-notice">
      <i class="bi bi-file-earmark-binary"></i>
      <div>二进制文件，无法预览</div>
    </div>
    <div v-else-if="status === 'deleted'" class="preview-notice">
      <i class="bi bi-file-earmark-x"></i>
      <div>文件已被删除或移动</div>
    </div>
    <div v-else-if="status === 'error'" class="preview-notice">
      <i class="bi bi-exclamation-triangle"></i>
      <div>{{ error }}</div>
    </div>
    <template v-else>
      <PdfPreview
        v-if="kind === 'pdf' && path !== null"
        :key="pdfKey"
        ref="pdfRef"
        :path="path"
        :trim-x="trimX"
        :trim-y="trimY"
        :theme-map="themeMap"
        :reload-tick="reloadTick + autoTick"
        @ready="onPreviewReady"
        @scroll="scheduleReadingPositionSave"
      />
      <div v-else-if="kind === 'image'" class="preview-image">
        <img :src="imageUrl" :alt="path ?? ''" />
      </div>
      <VideoPreview
        v-else-if="kind === 'video' && path !== null"
        :src="videoUrl"
        :label="path"
        @retry="retryVideo"
      />
      <iframe
        v-else-if="kind === 'html' && mode === 'render'"
        class="preview-html"
        sandbox=""
        :srcdoc="text"
        title="HTML 预览"
      ></iframe>
      <div
        v-else-if="kind === 'markdown' && mode === 'render'"
        ref="renderedRef"
        class="preview-markdown markdown-content"
        v-html="rendered"
        @scroll.passive="scheduleReadingPositionSave"
      ></div>
      <TexPreview
        v-else-if="kind === 'latex' && mode === 'render' && path !== null"
        ref="texRef"
        :path="path"
        :source="text"
        @ready="onPreviewReady"
        @scroll="scheduleReadingPositionSave"
      />
      <NotebookPreview
        v-else-if="kind === 'notebook' && path !== null"
        ref="notebookRef"
        :path="path"
        :mode="mode"
        :reload-tick="reloadTick + autoTick"
        @ready="onPreviewReady"
        @scroll="scheduleReadingPositionSave"
      />
      <pre v-else class="preview-text" @scroll.passive="scheduleReadingPositionSave">{{ text }}</pre>
    </template>
  </div>
</template>

<style scoped>
.file-preview {
  background: var(--color-surface);
  color: var(--color-text);
  height: 100%;
  min-width: 0;
  overflow: hidden;
  position: relative;
}

.preview-notice {
  align-items: center;
  color: var(--color-text-subtle);
  display: flex;
  flex-direction: column;
  font-size: var(--font-size-ui-small);
  gap: 6px;
  height: 100%;
  justify-content: center;
  padding: 0 24px;
  text-align: center;
}

.preview-notice > i {
  font-size: calc(var(--font-size-ui) * 5 / 3);
}

.preview-image {
  align-items: center;
  display: flex;
  height: 100%;
  justify-content: center;
  overflow: auto;
  padding: 12px;
}

.preview-image img {
  max-height: 100%;
  max-width: 100%;
  object-fit: contain;
}

.preview-html {
  background: #fff;
  border: 0;
  height: 100%;
  width: 100%;
}

.preview-markdown {
  height: 100%;
  overflow: auto;
  padding: 12px 16px;
}

.preview-text {
  font-family: var(--font-family-mono, monospace);
  /* Plain-text preview tracks the CONTENT base (12px at the default 15px). */
  font-size: calc(var(--markdown-body-font-size) * 4 / 5);
  height: 100%;
  line-height: 1.5;
  margin: 0;
  overflow: auto;
  padding: 12px 16px;
  white-space: pre-wrap;
  word-break: break-all;
}
</style>

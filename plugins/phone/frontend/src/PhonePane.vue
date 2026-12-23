<script setup lang="ts">
import { computed, inject, nextTick, onMounted, ref, watchEffect } from "vue";
import { uuidv4, type PluginCtx } from "@viewer/bus-sdk";
import { HumanInputController } from "./humanInput";

interface Viewport { width: number; height: number }
interface VideoSettings { max_size: number; bitrate_kbps: number }
interface PhoneDevice {
  device_id: string;
  name: string;
  serial: string;
  managed: boolean;
  online: boolean;
  state: string;
  control_owner: string;
  viewport: Viewport;
  video: VideoSettings;
  stream_error?: string;
}
interface PhoneState { backend: string; devices: PhoneDevice[]; error?: string }
interface WatchResult {
  device_id: string;
  stream_name: string;
  ticket: string;
  viewport: Viewport;
  video: VideoSettings;
}
interface PhoneAction {
  action: "tap" | "swipe" | "type" | "key" | "launch" | "open_link" | "notifications";
  x?: number; y?: number; end_x?: number; end_y?: number;
  duration_ms?: number; direction?: string; text?: string; key?: string;
  package?: string; url?: string;
}
interface Gesture { pointerId: number; startX: number; startY: number; endX: number; endY: number; startedAt: number }

const injected = inject<PluginCtx>("pluginCtx");
if (injected === undefined) throw new Error("PhonePane requires pluginCtx");
const ctx: PluginCtx = injected;
const deviceID = ctx.instanceId;
const viewerID = uuidv4();
const stage = ref<HTMLDivElement>();
const video = ref<HTMLVideoElement>();
const keyboard = ref<HTMLTextAreaElement>();
const state = ref<PhoneState>({ backend: "adb-screenrecord", devices: [] });
const device = computed(() => state.value.devices.find((item) => item.device_id === deviceID));
const viewport = ref<Viewport>({ width: 1080, height: 2400 });
const maxSize = ref(ctx.storage.get("max_size", "720"));
const bitrate = ref(ctx.storage.get("bitrate_kbps", "4000"));
const textInput = ref("");
const packageInput = ref("");
const linkInput = ref("");
const apps = ref<string[]>([]);
const copied = ref(false);
const error = ref("");
const streamStatus = ref("连接中");
const humanLease = ref("");
let humanLeaseExpiresAt = 0;
const videoReady = ref(false);
const screenshotPath = ref("");
let peer: RTCPeerConnection | undefined;
let peerStreamID = "";
let rtcStarting = false;
let rtcGeneration = 0;
let watchInFlight = false;
let watchQueued = false;
let heartbeat = 0;
let resizeTimer: ReturnType<typeof setTimeout> | undefined;
let observer: ResizeObserver | undefined;
let gesture: Gesture | undefined;
let composing = false;

function syncState(next: PhoneState): void {
  state.value = next;
  const current = device.value;
  if (current && !current.managed) {
    ctx.dispose();
    return;
  }
  if (current?.viewport?.width) viewport.value = current.viewport;
}

async function ensureControl(takeover = false): Promise<boolean> {
  if (humanLease.value && !takeover && Date.now() + 1000 < humanLeaseExpiresAt) return true;
  try {
    const result = await ctx.bus.request<{ lease_id: string; expires_at: string }>("viewer.phone:_:control", { device_id: deviceID, viewer_id: viewerID, takeover });
    humanLease.value = result.lease_id;
    humanLeaseExpiresAt = Date.parse(result.expires_at);
    error.value = "";
    return true;
  } catch (caught) {
    error.value = caught instanceof Error ? caught.message : String(caught);
    return false;
  }
}

async function takeover(): Promise<void> {
  if (await humanInput.ensureControl(() => ensureControl(true))) keyboard.value?.focus();
}

async function releaseControl(): Promise<void> {
  await ctx.bus.request("viewer.phone:_:release", { device_id: deviceID });
  humanLease.value = "";
  humanLeaseExpiresAt = 0;
}

function scheduleWatch(delay = 200, restart = false): void {
  if (resizeTimer) clearTimeout(resizeTimer);
  resizeTimer = setTimeout(() => { void watchDevice(restart); }, delay);
}

async function watchDevice(restart = false): Promise<void> {
  if (watchInFlight) {
    watchQueued = true;
    return;
  }
  if (!stage.value || stage.value.clientWidth < 20 || stage.value.clientHeight < 20) return;
  watchInFlight = true;
  try {
    const result = await ctx.bus.request<WatchResult>("viewer.phone:_:watch", {
      device_id: deviceID,
      viewer_id: viewerID,
      max_size: Number(maxSize.value),
      bitrate_kbps: Number(bitrate.value),
      restart,
    });
    viewport.value = result.viewport;
    streamStatus.value = "视频协商中";
    error.value = "";
    if (!peer || peerStreamID !== result.stream_name || peer.connectionState === "failed" || peer.connectionState === "closed") {
      void startWebRTC(result.stream_name, result.ticket);
    }
  } catch (caught) {
    streamStatus.value = "视频不可用";
    error.value = caught instanceof Error ? caught.message : String(caught);
  } finally {
    watchInFlight = false;
    if (watchQueued) {
      watchQueued = false;
      scheduleWatch(0);
    }
  }
}

async function startWebRTC(streamID: string, ticket: string): Promise<void> {
  if (rtcStarting) return;
  rtcStarting = true;
  const generation = ++rtcGeneration;
  try {
    peer?.close();
    const next = new RTCPeerConnection();
    peer = next;
    peerStreamID = streamID;
    next.ontrack = (event) => {
      if (generation !== rtcGeneration || !video.value) return;
      video.value.srcObject = event.streams[0] ?? new MediaStream([event.track]);
      videoReady.value = true;
      streamStatus.value = "实时视频";
      void video.value.play().catch(() => undefined);
    };
    next.onconnectionstatechange = () => {
      if (generation !== rtcGeneration) return;
      if (next.connectionState === "failed" || next.connectionState === "closed") {
        streamStatus.value = "视频重连中";
        videoReady.value = false;
        peer = undefined;
        scheduleWatch(500);
      }
    };
    next.addTransceiver("video", { direction: "recvonly" });
    const offer = await next.createOffer();
    await next.setLocalDescription(offer);
    await new Promise<void>((resolve, reject) => {
      if (next.iceGatheringState === "complete") return resolve();
      const timer = setTimeout(() => reject(new Error("WebRTC ICE gathering timed out")), 8000);
      next.addEventListener("icegatheringstatechange", () => {
        if (next.iceGatheringState === "complete") {
          clearTimeout(timer);
          resolve();
        }
      });
    });
    const response = await fetch("/api/media/webrtc", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ stream_id: streamID, ticket, offer: next.localDescription }),
    });
    if (!response.ok) throw new Error(await response.text());
    const signal = await response.json() as { answer: RTCSessionDescriptionInit };
    if (generation !== rtcGeneration) return;
    await next.setRemoteDescription(signal.answer);
  } catch (caught) {
    if (generation === rtcGeneration) {
      streamStatus.value = "视频连接失败";
      error.value = caught instanceof Error ? caught.message : String(caught);
      peer?.close();
      peer = undefined;
    }
  } finally {
    rtcStarting = false;
  }
}

function changeSetting(key: "max_size" | "bitrate_kbps", value: string): void {
  ctx.storage.set(key, value);
  if (key === "max_size") maxSize.value = value;
  else bitrate.value = value;
  scheduleWatch(0);
}

async function copyID(): Promise<void> {
  try { await navigator.clipboard.writeText(deviceID); } catch {
    const input = document.createElement("textarea");
    input.value = deviceID;
    document.body.appendChild(input);
    input.select();
    document.execCommand("copy");
    input.remove();
  }
  copied.value = true;
  setTimeout(() => { copied.value = false; }, 1000);
}

async function sendAction(event: PhoneAction): Promise<void> {
  try {
    await ctx.bus.request("viewer.phone:_:action", { device_id: deviceID, viewer_id: viewerID, ...event }, { timeout: 8000 });
    error.value = "";
  } catch (caught) {
    humanLease.value = "";
    humanLeaseExpiresAt = 0;
    error.value = caught instanceof Error ? caught.message : String(caught);
  }
}

const humanInput = new HumanInputController<PhoneAction>(() => ensureControl(), sendAction);

async function key(name: string): Promise<void> { await humanInput.send({ action: "key", key: name }); }
async function swipe(direction: string): Promise<void> { await humanInput.send({ action: "swipe", direction }); }
async function sendText(): Promise<void> {
  const text = textInput.value;
  if (!text) return;
  error.value = "";
  if (await humanInput.send({ action: "type", text }) && !error.value) textInput.value = "";
}
async function launch(): Promise<void> {
  const packageName = packageInput.value.trim();
  if (packageName) await humanInput.send({ action: "launch", package: packageName });
}
async function openLink(): Promise<void> {
  const url = linkInput.value.trim();
  if (url) await humanInput.send({ action: "open_link", url });
}

async function saveScreenshot(): Promise<void> {
  try {
    const result = await ctx.bus.request<{ path: string }>("viewer.phone:_:screenshot", { device_id: deviceID });
    screenshotPath.value = result.path;
    error.value = "";
  } catch (caught) { error.value = caught instanceof Error ? caught.message : String(caught); }
}

async function loadApps(): Promise<void> {
  try {
    const result = await ctx.bus.request<{ apps: string[] }>("viewer.phone:_:apps", { device_id: deviceID });
    apps.value = result.apps;
  } catch { /* Device state reports permanent ADB failures. */ }
}

function point(event: PointerEvent | WheelEvent): { x: number; y: number } | undefined {
  const element = video.value;
  const rect = element?.getBoundingClientRect();
  if (!element || !rect || rect.width <= 0 || rect.height <= 0) return undefined;
  const width = element.videoWidth || viewport.value.width;
  const height = element.videoHeight || viewport.value.height;
  const scale = Math.min(rect.width / width, rect.height / height);
  const contentWidth = width * scale;
  const contentHeight = height * scale;
  const offsetX = (rect.width - contentWidth) / 2;
  const offsetY = (rect.height - contentHeight) / 2;
  const x = (event.clientX - rect.left - offsetX) / contentWidth;
  const y = (event.clientY - rect.top - offsetY) / contentHeight;
  if (x < 0 || x > 1 || y < 0 || y > 1) return undefined;
  return { x, y };
}

function pointerDown(event: PointerEvent): void {
  if (event.button !== 0) return;
  const p = point(event);
  if (!p) return;
  event.preventDefault();
  keyboard.value?.focus({ preventScroll: true });
  video.value?.setPointerCapture(event.pointerId);
  gesture = { pointerId: event.pointerId, startX: p.x, startY: p.y, endX: p.x, endY: p.y, startedAt: performance.now() };
}

function pointerMove(event: PointerEvent): void {
  if (!gesture || gesture.pointerId !== event.pointerId) return;
  const p = point(event);
  if (p) { gesture.endX = p.x; gesture.endY = p.y; }
}

function pointerUp(event: PointerEvent): void {
  if (!gesture || gesture.pointerId !== event.pointerId) return;
  event.preventDefault();
  const current = gesture;
  gesture = undefined;
  const p = point(event);
  if (p) { current.endX = p.x; current.endY = p.y; }
  const width = video.value?.videoWidth || viewport.value.width;
  const height = video.value?.videoHeight || viewport.value.height;
  const distance = Math.hypot((current.endX - current.startX) * width, (current.endY - current.startY) * height);
  if (distance < 12) {
    void humanInput.send({ action: "tap", x: current.startX, y: current.startY });
  } else {
    void humanInput.send({ action: "swipe", x: current.startX, y: current.startY, end_x: current.endX, end_y: current.endY, duration_ms: Math.max(80, Math.min(1000, Math.round(performance.now() - current.startedAt))) });
  }
}

function pointerCancel(): void { gesture = undefined; }

function wheel(event: WheelEvent): void {
  event.preventDefault();
  void humanInput.send({ action: "swipe", direction: event.deltaY >= 0 ? "up" : "down" });
}

const keyNames: Record<string, string> = {
  Backspace: "delete", Delete: "forward_delete", Enter: "enter", Tab: "tab", Escape: "back",
  ArrowUp: "up", ArrowDown: "down", ArrowLeft: "left", ArrowRight: "right", Home: "home", " ": "space",
};
function keyDown(event: KeyboardEvent): void {
  if (composing) return;
  const keyName = keyNames[event.key];
  if (!keyName) return;
  event.preventDefault();
  void humanInput.send({ action: "key", key: keyName });
}
function insertText(): void {
  if (composing || !keyboard.value) return;
  const text = keyboard.value.value;
  keyboard.value.value = "";
  if (text) void humanInput.send({ action: "type", text });
}
function compositionEnd(): void { composing = false; insertText(); }

watchEffect(() => {
  const current = device.value;
  ctx.setChrome({
    title: current?.name || "Phone",
    status: `${current?.online === false ? "离线" : current?.control_owner === "agent" ? "Agent 控制中" : current?.control_owner === "human" ? "人工控制" : "空闲"} · ${streamStatus.value} · ${viewport.value.width}×${viewport.value.height}`,
    actions: [
      { id: "copy", title: copied.value ? "已复制设备 ID" : `复制 ${deviceID}`, icon: copied.value ? "bi-check2" : "bi-clipboard", run: copyID },
      { id: "takeover", title: "接管手机（撤销其他控制 lease）", icon: "bi-hand-index", run: takeover },
      { id: "release", title: "释放当前控制 lease", icon: "bi-unlock", run: releaseControl },
      { id: "refresh", title: "重新采集并连接视频", icon: "bi-arrow-clockwise", run: () => { peer?.close(); peer = undefined; return watchDevice(true); } },
    ],
    controls: [
      { kind: "select", id: "max-size", title: "视频最长边像素", value: maxSize.value, options: ["360", "540", "720", "1080", "1440", "2160"], size: "compact", onChange: (value) => changeSetting("max_size", value) },
      { kind: "select", id: "bitrate", title: "H.264 码率（kbps）", value: bitrate.value, options: ["500", "1000", "2000", "4000", "8000", "12000", "20000"], size: "compact", onChange: (value) => changeSetting("bitrate_kbps", value) },
    ],
  });
});

onMounted(() => {
  ctx.bus.subscribe("viewer.phone:_:state", (frame) => syncState(frame.value as PhoneState));
  void ctx.bus.request<PhoneState>("viewer.phone:_:state").then(syncState).catch(() => undefined);
  observer = new ResizeObserver(() => scheduleWatch());
  if (stage.value) observer.observe(stage.value);
  void nextTick(() => watchDevice());
  void loadApps();
  heartbeat = window.setInterval(() => void watchDevice(), 10000);
  ctx.onDispose(() => {
    observer?.disconnect();
    if (resizeTimer) clearTimeout(resizeTimer);
    window.clearInterval(heartbeat);
    rtcGeneration++;
    peer?.close();
    void ctx.bus.request("viewer.phone:_:unwatch", { device_id: deviceID, viewer_id: viewerID }, { timeout: 2000 }).catch(() => undefined);
  });
});
</script>

<template>
  <div class="phone-page">
    <div class="device-row">
      <i class="bi bi-phone"></i>
      <strong>{{ device?.name || 'Android 手机' }}</strong>
      <code :title="deviceID">{{ device?.serial || deviceID }}</code>
      <button type="button" title="保存屏幕截图" @click="saveScreenshot"><i class="bi bi-camera"></i><span>截图</span></button>
    </div>
    <div v-if="error || state.error" class="phone-error">{{ error || state.error }}</div>
    <div v-if="screenshotPath" class="screenshot-row">截图已保存 <a :href="`viewer-file://${screenshotPath}`">{{ screenshotPath }}</a></div>
    <div ref="stage" class="video-stage" @wheel="wheel" @contextmenu.prevent>
      <video
        ref="video"
        autoplay
        muted
        playsinline
        :class="{ ready: videoReady }"
        @pointerdown="pointerDown"
        @pointermove="pointerMove"
        @pointerup="pointerUp"
        @pointercancel="pointerCancel"
      ></video>
      <div v-if="!videoReady" class="video-placeholder">
        <i class="bi bi-phone"></i>
        <span>{{ device?.online === false ? '手机离线或未授权 ADB' : streamStatus }}</span>
      </div>
      <div v-if="device?.control_owner === 'agent' && !humanLease" class="control-hint">Agent 控制中 · 点击顶部接管按钮可切换人工控制</div>
    </div>
    <div class="action-bar" aria-label="手机操作">
      <div class="action-group">
        <button type="button" title="返回" @click="key('back')"><i class="bi bi-arrow-left"></i><span>返回</span></button>
        <button type="button" title="主页" @click="key('home')"><i class="bi bi-house"></i><span>主页</span></button>
        <button type="button" title="最近任务" @click="key('recents')"><i class="bi bi-grid"></i><span>任务</span></button>
        <button type="button" title="通知栏" @click="humanInput.send({ action: 'notifications' })"><i class="bi bi-bell"></i><span>通知</span></button>
      </div>
      <div class="action-group swipes">
        <button type="button" title="向上滑动" @click="swipe('up')"><i class="bi bi-arrow-up"></i><span>上滑</span></button>
        <button type="button" title="向下滑动" @click="swipe('down')"><i class="bi bi-arrow-down"></i><span>下滑</span></button>
        <button type="button" title="向左滑动" @click="swipe('left')"><i class="bi bi-arrow-left"></i><span>左滑</span></button>
        <button type="button" title="向右滑动" @click="swipe('right')"><i class="bi bi-arrow-right"></i><span>右滑</span></button>
      </div>
      <form class="text-row" @submit.prevent="sendText">
        <input v-model="textInput" aria-label="输入手机文本" placeholder="文本（ADB 单行输入）" autocomplete="off" />
        <button type="submit" title="发送文本"><i class="bi bi-send"></i></button>
      </form>
      <details class="more-actions">
        <summary>App / 链接 / 电源</summary>
        <form class="text-row" @submit.prevent="launch">
          <input v-model="packageInput" list="phone-apps" aria-label="Android 包名" placeholder="package.name" autocomplete="off" />
          <datalist id="phone-apps"><option v-for="app in apps" :key="app" :value="app" /></datalist>
          <button type="submit" title="启动 App"><i class="bi bi-play"></i></button>
        </form>
        <form class="text-row" @submit.prevent="openLink">
          <input v-model="linkInput" aria-label="打开链接" placeholder="https://…" autocomplete="off" />
          <button type="submit" title="在手机上打开链接"><i class="bi bi-box-arrow-up-right"></i></button>
        </form>
        <button type="button" class="power-button" title="电源键" @click="key('power')"><i class="bi bi-power"></i><span>电源键</span></button>
      </details>
    </div>
    <textarea
      ref="keyboard"
      class="keyboard-input"
      aria-label="手机键盘输入"
      autocomplete="off"
      autocapitalize="off"
      autocorrect="off"
      spellcheck="false"
      @keydown="keyDown"
      @input="insertText"
      @compositionstart="composing = true"
      @compositionend="compositionEnd"
    ></textarea>
  </div>
</template>

<style scoped>
.phone-page { height: 100%; min-height: 0; display: flex; flex-direction: column; position: relative; background: #111; color: var(--color-text); overflow: hidden; }
.device-row { min-height: 30px; display: flex; align-items: center; gap: 7px; padding: 3px 8px; background: var(--color-canvas); color: var(--color-text-muted); font-size: var(--font-size-ui); }
.device-row strong { color: var(--color-text); font-weight: 500; }
.device-row code { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; user-select: all; }
button { border: 0; background: transparent; color: var(--color-text-muted); cursor: pointer; padding: 4px 6px; font: inherit; }
button:hover { color: var(--color-text); }
.device-row button, .action-group button, .power-button { display: inline-flex; align-items: center; gap: 4px; }
.phone-error, .screenshot-row { padding: 4px 8px; background: var(--color-canvas); font-size: calc(var(--font-size-ui) * 11 / 12); overflow-wrap: anywhere; }
.phone-error { color: var(--color-danger); }
.screenshot-row { color: var(--color-text-muted); }
.screenshot-row a { color: var(--color-text); }
.video-stage { flex: 1; min-height: 140px; position: relative; overflow: hidden; background: #090909; }
.video-stage video { display: block; width: 100%; height: 100%; object-fit: contain; opacity: 0; touch-action: none; user-select: none; cursor: crosshair; }
.video-stage video.ready { opacity: 1; }
.video-placeholder { position: absolute; inset: 0; display: flex; align-items: center; justify-content: center; flex-direction: column; gap: 10px; color: #888; pointer-events: none; }
.video-placeholder i { font-size: 30px; }
.control-hint { position: absolute; left: 8px; bottom: 8px; padding: 3px 6px; color: #ddd; background: rgb(0 0 0 / 55%); font-size: 11px; pointer-events: none; }
.action-bar { flex: 0 0 auto; display: flex; flex-wrap: wrap; align-items: center; gap: 3px 10px; padding: 4px 6px; background: var(--color-canvas); font-size: calc(var(--font-size-ui) * 11 / 12); }
.action-group { display: flex; align-items: center; gap: 1px; }
.action-group + .action-group { border-left: 1px solid var(--color-border); padding-left: 7px; }
.text-row { display: flex; align-items: center; min-width: 180px; flex: 1; gap: 2px; }
.text-row input { flex: 1; min-width: 0; border: 0; border-bottom: 1px solid var(--color-border); outline: 0; background: transparent; color: var(--color-text); font: inherit; padding: 4px 3px; }
.more-actions { flex: 1 1 100%; color: var(--color-text-muted); }
.more-actions summary { cursor: pointer; padding: 3px 5px; }
.more-actions[open] { display: grid; grid-template-columns: 1fr 1fr auto; gap: 6px; }
.more-actions[open] summary { grid-column: 1 / -1; }
.keyboard-input { position: absolute; width: 2px; height: 2px; left: 0; bottom: 0; opacity: 0; border: 0; resize: none; pointer-events: none; }
@media (max-width: 700px) { .action-group button span, .device-row button span { display: none; } .more-actions[open] { grid-template-columns: 1fr; } }
</style>

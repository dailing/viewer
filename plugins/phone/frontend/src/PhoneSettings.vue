<script setup lang="ts">
import { computed, inject, onMounted, onUnmounted, reactive, ref } from "vue";
import type { PluginCtx } from "@viewer/bus-sdk";

interface MCPStatus { enabled: boolean; running: boolean; port: number; url?: string; last_error?: string }
interface MCPState { agent: MCPStatus; control: MCPStatus }
interface PhoneDevice {
  device_id: string; name: string; serial: string; model: string;
  managed: boolean; online: boolean; state: string;
}
interface VirtualMachine {
  name: string; package: string; device: string; port: number; serial: string; device_id: string;
  status: "stopped" | "starting" | "running" | "failed"; running: boolean; service_active: boolean; managed: boolean;
}
interface SystemImage { package: string; label: string }
interface ResourceState { devices: PhoneDevice[]; virtual_machines: VirtualMachine[]; system_images: SystemImage[] }

const injected = inject<PluginCtx>("pluginCtx");
if (injected === undefined) throw new Error("PhoneSettings requires pluginCtx");
const ctx: PluginCtx = injected;
const state = reactive<MCPState>({
  agent: { enabled: true, running: false, port: 18741 },
  control: { enabled: false, running: false, port: 18742 },
});
const resources = reactive<ResourceState>({ devices: [], virtual_machines: [], system_images: [] });
const newMachine = reactive({ name: "", package: "", device: "pixel_7" });
const saving = ref(false);
const busy = ref("");
const loadingResources = ref(false);
const error = ref("");
const saved = ref(false);
let timer: ReturnType<typeof setInterval> | undefined;

const connectedDevices = computed(() => resources.devices.filter((device) =>
  !device.serial.startsWith("emulator-") && (device.online || device.managed),
));

async function loadMCP(): Promise<void> {
  try {
    const next = await ctx.bus.request<MCPState>("viewer.phone:_:mcp_status");
    Object.assign(state, next);
  } catch (caught) { error.value = caught instanceof Error ? caught.message : String(caught); }
}

async function loadResources(quiet = false): Promise<void> {
  if (loadingResources.value) return;
  loadingResources.value = true;
  try {
    const next = await ctx.bus.request<ResourceState>("viewer.phone:_:resources");
    resources.devices = next.devices ?? [];
    resources.virtual_machines = next.virtual_machines ?? [];
    resources.system_images = next.system_images ?? [];
    if (!newMachine.package && resources.system_images.length > 0) {
      newMachine.package = resources.system_images[0].package;
    }
  } catch (caught) {
    if (!quiet) error.value = caught instanceof Error ? caught.message : String(caught);
  } finally { loadingResources.value = false; }
}

async function perform(key: string, channel: string, payload: Record<string, unknown>): Promise<void> {
  if (busy.value) return;
  busy.value = key;
  error.value = "";
  try {
    await ctx.bus.request(channel, payload);
    await loadResources(true);
  } catch (caught) { error.value = caught instanceof Error ? caught.message : String(caught); }
  finally { busy.value = ""; }
}

async function createMachine(): Promise<void> {
  const name = newMachine.name.trim();
  if (!name || !newMachine.package) return;
  await perform("create", "viewer.phone:_:avd_create", {
    name, package: newMachine.package, device: newMachine.device,
  });
  if (!error.value) newMachine.name = "";
}

function removeMachine(machine: VirtualMachine): void {
  if (!window.confirm(`永久删除虚拟机 ${machine.name} 及其本地数据？此操作不可撤销。`)) return;
  void perform(`delete-${machine.name}`, "viewer.phone:_:avd_delete", { name: machine.name });
}

function setManaged(device: PhoneDevice, managed: boolean): void {
  void perform(`manage-${device.device_id}`, "viewer.phone:_:device_manage", {
    device_id: device.device_id, managed,
  });
}

function manageVirtual(machine: VirtualMachine): void {
  void perform(`manage-${machine.device_id}`, "viewer.phone:_:device_manage", {
    device_id: machine.device_id, managed: true,
  });
}

async function save(): Promise<void> {
  saving.value = true;
  error.value = "";
  saved.value = false;
  try {
    const next = await ctx.bus.request<MCPState>("viewer.phone:_:mcp_configure", {
      agent: { enabled: state.agent.enabled, port: Number(state.agent.port) },
      control: { enabled: state.control.enabled, port: Number(state.control.port) },
    });
    Object.assign(state, next);
    saved.value = true;
  } catch (caught) { error.value = caught instanceof Error ? caught.message : String(caught); }
  finally { saving.value = false; }
}

function statusLabel(machine: VirtualMachine): string {
  return { stopped: "已停止", starting: "启动中", running: "运行中", failed: "启动失败" }[machine.status];
}

onMounted(() => {
  void Promise.all([loadMCP(), loadResources()]);
  timer = setInterval(() => { if (!busy.value) void loadResources(true); }, 3000);
});
onUnmounted(() => { if (timer) clearInterval(timer); });
</script>

<template>
  <section class="phone-settings">
    <div class="section-heading">
      <div><h3>本地虚拟机</h3><p>开始会启动 AVD 并常驻 Sidebar；停止会关机、释放资源并退出管理。</p></div>
      <button type="button" class="icon-button" title="刷新资源" aria-label="刷新资源" :disabled="loadingResources" @click="loadResources()"><i class="bi bi-arrow-clockwise" /></button>
    </div>

    <div v-for="machine in resources.virtual_machines" :key="machine.name" class="resource-row">
      <div class="resource-name">
        <strong>{{ machine.name }}</strong>
        <span>{{ machine.package || '本地 AVD' }} · 端口 {{ machine.port }} · {{ statusLabel(machine) }}<template v-if="machine.managed"> · Sidebar 常驻</template></span>
      </div>
      <span class="status-dot" :class="machine.status" :title="statusLabel(machine)" />
      <div class="actions">
        <button v-if="machine.status === 'stopped' || machine.status === 'failed'" type="button" :disabled="!!busy" @click="perform(`start-${machine.name}`, 'viewer.phone:_:avd_start', { name: machine.name })"><i class="bi bi-play" /> 开始</button>
        <button v-else type="button" :disabled="!!busy" @click="perform(`stop-${machine.name}`, 'viewer.phone:_:avd_stop', { name: machine.name })"><i class="bi bi-stop" /> 停止</button>
        <button v-if="machine.running && !machine.managed" type="button" :disabled="!!busy" @click="manageVirtual(machine)"><i class="bi bi-phone" /> 打开控制</button>
        <button v-if="machine.status === 'stopped' || machine.status === 'failed'" type="button" class="icon-button danger" title="删除虚拟机及数据" :aria-label="`删除 ${machine.name}`" :disabled="!!busy" @click="removeMachine(machine)"><i class="bi bi-trash" /></button>
      </div>
    </div>
    <p v-if="!resources.virtual_machines.length">尚无本地 AVD。</p>

    <form class="create-row" @submit.prevent="createMachine">
      <input v-model="newMachine.name" required maxlength="64" pattern="[A-Za-z0-9][A-Za-z0-9_-]*" placeholder="虚拟机名称" aria-label="虚拟机名称" />
      <select v-model="newMachine.package" required aria-label="Android system image">
        <option value="" disabled>选择已安装镜像</option>
        <option v-for="image in resources.system_images" :key="image.package" :value="image.package">{{ image.label }}</option>
      </select>
      <button type="submit" :disabled="!!busy || !resources.system_images.length"><i class="bi bi-plus-lg" /> {{ busy === 'create' ? '新建中…' : '新建' }}</button>
    </form>

    <div class="section-heading devices-heading">
      <div><h3>已连接设备</h3><p>打开控制后常驻 Sidebar；退出管理会清理 watcher 和 lease，但不会关闭实体手机。</p></div>
    </div>
    <div v-for="device in connectedDevices" :key="device.device_id" class="resource-row">
      <div class="resource-name">
        <strong>{{ device.name || device.serial }}</strong>
        <span>{{ device.serial }} · {{ device.online ? '已连接' : device.state }}<template v-if="device.managed"> · Sidebar 常驻</template></span>
      </div>
      <span class="status-dot" :class="device.online ? 'running' : 'stopped'" />
      <button type="button" :disabled="!!busy || (!device.online && !device.managed)" @click="setManaged(device, !device.managed)">
        <i class="bi" :class="device.managed ? 'bi-box-arrow-right' : 'bi-phone'" /> {{ device.managed ? '退出管理' : '打开控制' }}
      </button>
    </div>
    <p v-if="!connectedDevices.length">没有发现已连接的实体设备。</p>

    <div class="mcp-heading"><h3>MCP</h3><p>Agent MCP 使用设备 lease 和语义快照；Control MCP 是网页同款低层人工控制接口。两者只监听本机回环地址。</p></div>
    <div v-for="kind in (['agent', 'control'] as const)" :key="kind" class="mcp-row">
      <label class="toggle"><input v-model="state[kind].enabled" type="checkbox" /> {{ kind === 'agent' ? 'phone-agent' : 'phone-control' }}</label>
      <input v-model.number="state[kind].port" type="number" min="1" max="65535" aria-label="MCP 端口" />
      <span :class="{ ok: state[kind].running }">{{ state[kind].running ? state[kind].url : '未运行' }}</span>
    </div>
    <div class="save-row">
      <button type="button" :disabled="saving" @click="save">{{ saving ? '保存中…' : '保存 MCP 配置' }}</button>
      <span v-if="saved" class="ok">已保存</span>
    </div>
    <p v-if="error" class="error">{{ error }}</p>
    <template v-for="kind in (['agent', 'control'] as const)" :key="`error-${kind}`">
      <p v-if="state[kind].last_error" class="error">{{ state[kind].last_error }}</p>
    </template>
  </section>
</template>

<style scoped>
.phone-settings { display: grid; gap: 11px; font-size: var(--font-size-ui); }
h3 { margin: 0 0 3px; font-size: 13px; font-weight: 600; }
p { margin: 0; color: var(--color-text-muted); line-height: 1.45; }
.section-heading { display: flex; align-items: flex-start; justify-content: space-between; gap: 12px; }
.devices-heading, .mcp-heading { padding-top: 10px; border-top: 1px solid var(--color-border); }
.resource-row { display: grid; grid-template-columns: minmax(180px, 1fr) 8px auto; align-items: center; gap: 10px; }
.resource-name { min-width: 0; display: grid; gap: 2px; }
.resource-name strong, .resource-name span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.resource-name span { color: var(--color-text-muted); font-size: 11px; }
.status-dot { width: 7px; height: 7px; border-radius: 50%; background: var(--color-text-muted); }
.status-dot.running { background: var(--color-success); }
.status-dot.starting { background: var(--color-warning); }
.status-dot.failed { background: var(--color-danger); }
.actions { display: flex; align-items: center; gap: 5px; }
.create-row { display: grid; grid-template-columns: minmax(130px, 0.7fr) minmax(220px, 1.3fr) auto; gap: 7px; }
input, select { min-width: 0; padding: 5px 7px; border: 1px solid var(--color-border); background: var(--color-canvas); color: var(--color-text); }
input[type="number"] { width: 90px; }
button { display: inline-flex; align-items: center; justify-content: center; gap: 5px; padding: 5px 8px; border: 1px solid var(--color-border); background: transparent; color: var(--color-text); cursor: pointer; white-space: nowrap; }
button:disabled { opacity: 0.5; cursor: default; }
.icon-button { width: 28px; height: 28px; padding: 0; }
.danger { color: var(--color-danger); }
.mcp-row { display: grid; grid-template-columns: minmax(130px, auto) 90px 1fr; align-items: center; gap: 10px; }
.toggle { display: flex; align-items: center; gap: 7px; }
span { overflow-wrap: anywhere; color: var(--color-text-muted); }
.save-row { display: flex; align-items: center; gap: 10px; }
.ok { color: var(--color-success); }
.error { color: var(--color-danger); white-space: pre-wrap; }
@media (max-width: 700px) {
  .resource-row { grid-template-columns: minmax(140px, 1fr) 8px; }
  .resource-row > .actions, .resource-row > button { grid-column: 1 / -1; justify-self: start; }
  .create-row { grid-template-columns: 1fr; }
}
</style>

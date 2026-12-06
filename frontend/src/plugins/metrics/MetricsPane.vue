<script setup lang="ts">
import { computed, inject, onMounted, onUnmounted, ref, watch } from "vue";
import type { PluginCtx } from "../../shell/ctx";
import ActivityHeatmap from "./ActivityHeatmap.vue";
import TrendChart from "./TrendChart.vue";
import { dateRange, formatCompact, formatDuration, localDateKey } from "./metricsFormat";

interface ChatOption { id: string; name: string }
interface TaskOption { id: string; chat_id: string; title: string; chat_name?: string }
interface MetricDay {
  date: string; tasks?: number; prompts?: number; turns?: number; decisions?: number; tool_calls?: number;
  calls?: number; attempts?: number; input_tokens: number; output_tokens: number; total_tokens: number;
}
interface TaskRank { task_id: string; chat_id?: string; title?: string; prompts?: number; turns?: number; decisions?: number; tool_calls?: number; attempts?: number; total_tokens: number }
interface TurnRank { turn_id: string; task_id: string; task_title: string; role_name: string; provider: string; model: string; started_at: number; duration_ms: number; total_tokens: number; tool_calls: number }
interface NamedRank { role_id?: string; name: string; turns?: number; calls?: number; attempts?: number; total_tokens?: number }
interface SourceRank { role_id: string; name: string; agent: string; provider: string; model: string; turns: number; turns_with_usage: number; usage_events: number; total_tokens: number }
interface Dashboard {
 sources?: SourceRank[];
  available?: boolean; from: number; to: number; timezone: string; summary: Record<string, number>; daily: MetricDay[];
  top_tasks?: TaskRank[]; top_turns?: TurnRank[]; top_roles?: NamedRank[]; top_tools?: NamedRank[];
  by_purpose?: NamedRank[]; by_model?: NamedRank[];
}

const injectedCtx = inject<PluginCtx>("pluginCtx");
if (!injectedCtx) throw new Error("MetricsPane must be mounted inside PluginPaneHost");
const ctx: PluginCtx = injectedCtx;
const ledger = ref(ctx.storage.get("ledger", "agent"));
const chats = ref<ChatOption[]>([]);
const tasks = ref<TaskOption[]>([]);
const tasksMore = ref(false);
const tasksLoading = ref(false);
let taskGeneration = 0;
let taskCursor: { before_updated_at?: number; before_id?: string } = {};
const chatID = ref(ctx.storage.get("chatID", ""));
const taskID = ref(ctx.storage.get("taskID", ""));
const initialRange = dateRange(30);
const fromDate = ref(ctx.storage.get("fromDate", initialRange.from));
const toDate = ref(ctx.storage.get("toDate", initialRange.to));
const granularity = ref(ctx.storage.get("granularity", "day"));
const agent = ref<Dashboard | null>(null);
const llm = ref<Dashboard | null>(null);
const loading = ref(false);
const errors = ref({ agent: "", llm: "" });
const error = computed(() => errors.value[ledger.value === "agent" ? "agent" : "llm"]);
const updatedAt = ref("");
const sourceSearch = ref("");
const filteredSources = computed(() => (agent.value?.sources ?? []).filter(row => `${row.name} ${row.agent} ${row.provider} ${row.model}`.toLowerCase().includes(sourceSearch.value.toLowerCase())));
let generation = 0;
const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone;

const current = computed(() => ledger.value === "agent" ? agent.value : llm.value);
const daily = computed(() => current.value?.daily ?? []);
const numericKeys: Array<Exclude<keyof MetricDay, "date">> = ["tasks", "prompts", "turns", "decisions", "tool_calls", "calls", "attempts", "input_tokens", "output_tokens", "total_tokens"];
const groupedDaily = computed<MetricDay[]>(() => {
  if (granularity.value === "day") return daily.value;
  const groups = new Map<string, MetricDay>();
  for (const point of daily.value) {
    const date = new Date(`${point.date}T12:00:00`);
    let key: string;
    if (granularity.value === "week") {
      const weekday = (date.getDay() + 6) % 7;
      date.setDate(date.getDate() - weekday);
      key = localDateKey(date);
    } else key = point.date.slice(0, 7);
    const row = groups.get(key) ?? { date: key, input_tokens: 0, output_tokens: 0, total_tokens: 0 };
    for (const name of numericKeys) {
      if (point[name] !== undefined) row[name] = (row[name] ?? 0) + Number(point[name]);
    }
    groups.set(key, row);
  }
  return [...groups.values()];
});
const tokenSeries = computed(() => [
  { name: "Input", color: "var(--color-accent)", values: groupedDaily.value.map((point) => point.input_tokens) },
  { name: "Output", color: "#39a58b", values: groupedDaily.value.map((point) => point.output_tokens) },
  { name: "Total", color: "#c69a53", values: groupedDaily.value.map((point) => point.total_tokens) },
]);
function selectDay(date: string): void { fromDate.value = date; toDate.value = date; void load(); }
function resetFilters(): void { taskID.value = ""; chatID.value = ""; void loadTasks().then(load); }
function downloadCSV(): void {
 const keys = ["date", ...numericKeys];
 const rows = [keys.join(","), ...groupedDaily.value.map(point => keys.map(key => point[key as keyof MetricDay] ?? "").join(","))];
 const url = URL.createObjectURL(new Blob(["\ufeff" + rows.join("\r\n")], { type: "text/csv;charset=utf-8" }));
 const link = document.createElement("a"); link.href = url; link.download = `metrics-${ledger.value}-${fromDate.value}-${toDate.value}.csv`; link.click(); URL.revokeObjectURL(url);
}
function summary(name: string): number { return Number(current.value?.summary?.[name] ?? 0); }
function percent(value: number): string { return `${value.toFixed(value > 0 && value < 10 ? 1 : 0)}%`; }
function taskTitle(id: string): string {
  return tasks.value.find((task) => task.id === id)?.title
    ?? agent.value?.top_tasks?.find((task) => task.task_id === id)?.title ?? id;
}
function selectTask(id: string): void {
  const task = tasks.value.find((item) => item.id === id);
  const ranked = agent.value?.top_tasks?.find((item) => item.task_id === id);
  const selectedChat = task?.chat_id ?? ranked?.chat_id;
  if (selectedChat && selectedChat !== chatID.value) chatID.value = selectedChat;
  taskID.value = id;
  void loadTasks().then(load);
}
function applyPreset(days: number): void {
  const range = dateRange(days);
  fromDate.value = range.from;
  toDate.value = range.to;
  void load();
}
async function loadTasks(append = false): Promise<void> {
  const requestGeneration = ++taskGeneration;
  const selectedChat = chatID.value;
  tasksLoading.value = true;
  try {
    const result = await ctx.bus.request("chat:_:tasks:list", { ...(selectedChat ? { chat_id: selectedChat } : {}), ...(append ? taskCursor : {}), limit: 100 }) as { tasks: TaskOption[]; has_more: boolean; next_updated_at?: number; next_id?: string };
    if (requestGeneration !== taskGeneration) return;
    tasks.value = append ? [...tasks.value, ...result.tasks.filter(task => !tasks.value.some(existing => existing.id === task.id))] : result.tasks;
    tasksMore.value = result.has_more;
    taskCursor = { before_updated_at: result.next_updated_at, before_id: result.next_id };
  } catch { if (requestGeneration === taskGeneration) { tasks.value = []; tasksMore.value = false; } }
  finally { if (requestGeneration === taskGeneration) tasksLoading.value = false; }
}
async function load(): Promise<void> {
  const currentGeneration = ++generation;
  loading.value = true;
  errors.value = { agent: "", llm: "" };
  ctx.storage.set("ledger", ledger.value); ctx.storage.set("chatID", chatID.value); ctx.storage.set("taskID", taskID.value);
  ctx.storage.set("fromDate", fromDate.value); ctx.storage.set("toDate", toDate.value); ctx.storage.set("granularity", granularity.value);
  const from = new Date(`${fromDate.value}T00:00:00`).getTime();
  const end = new Date(`${toDate.value}T00:00:00`); end.setDate(end.getDate() + 1);
  if (!Number.isFinite(from) || !Number.isFinite(end.getTime()) || from >= end.getTime()) {
   errors.value = { agent: "请选择有效的起止日期", llm: "请选择有效的起止日期" }; agent.value = null; llm.value = null; loading.value = false; return;
  }
  const payload = { from, to: end.getTime(), timezone, ...(chatID.value ? { chat_id: chatID.value } : {}), ...(taskID.value ? { task_id: taskID.value } : {}) };
  try {
    const results = await Promise.allSettled([
      ctx.bus.request("chat:_:metrics:dashboard", payload) as Promise<Dashboard>,
      ctx.bus.request("llm:_:metrics:dashboard", payload) as Promise<Dashboard>,
    ]);
    if (currentGeneration !== generation) return;
    for (const [index, result] of results.entries()) {
      const key = index === 0 ? "agent" : "llm";
      if (result.status === "fulfilled") { if (index === 0) agent.value = result.value; else llm.value = result.value; }
      else { errors.value[key] = result.reason instanceof Error ? result.reason.message : String(result.reason); if (index === 0) agent.value = null; else llm.value = null; }
    }
    updatedAt.value = new Date().toLocaleTimeString();
  } finally {
    if (currentGeneration === generation) loading.value = false;
  }
}
function changeChat(): void { taskID.value = ""; void loadTasks().then(load); }
watch(ledger, () => ctx.storage.set("ledger", ledger.value));
let refreshTimer: ReturnType<typeof setTimeout> | undefined;
function scheduleRefresh(): void { if (!refreshTimer) refreshTimer = setTimeout(() => { refreshTimer = undefined; void load(); }, 1500); }
ctx.bus.subscribe("chat:_:turn", scheduleRefresh);
onUnmounted(() => { generation++; taskGeneration++; clearTimeout(refreshTimer); ctx.bus.unsubscribe("chat:_:turn", scheduleRefresh); });
onMounted(async () => {
  try { chats.value = ((await ctx.bus.request("chat:_:chats:list", {})) as { chats: ChatOption[] }).chats; } catch { chats.value = []; }
  await loadTasks();
  await load();
});
</script>

<template>
  <section class="metrics-pane">
    <header class="toolbar">
      <div class="page-heading"><span class="eyebrow">WORKSPACE ANALYTICS</span><h1>用量与活动</h1><p>从真实调用了解工作量与 Token 去向</p></div>
      <div class="toolbar-actions">
      <div class="tabs" role="tablist">
        <button role="tab" :aria-selected="ledger === 'agent'" :class="{ active: ledger === 'agent' }" @click="ledger = 'agent'">Agent Token</button>
        <button role="tab" :aria-selected="ledger === 'llm'" :class="{ active: ledger === 'llm' }" @click="ledger = 'llm'">Viewer LLM</button>
      </div>
      <span class="updated">{{ loading ? "正在更新…" : updatedAt ? `更新于 ${updatedAt}` : "" }}</span><button title="导出当前趋势" :disabled="!current" @click="downloadCSV"><i class="bi bi-download" /> CSV</button>
      <button class="icon-button" title="刷新" :disabled="loading" @click="load"><i class="bi bi-arrow-clockwise" :class="{ spinning: loading }" /></button>
      </div>
    </header>

    <div class="filters">
      <label>从 <input v-model="fromDate" type="date" @change="load"></label>
      <label>到 <input v-model="toDate" type="date" @change="load"></label>
      <div class="presets"><button @click="applyPreset(7)">7 天</button><button @click="applyPreset(30)">30 天</button><button @click="applyPreset(90)">90 天</button></div>
      <select v-model="granularity" aria-label="聚合粒度" @change="ctx.storage.set('granularity', granularity)"><option value="day">按日</option><option value="week">按周</option><option value="month">按月</option></select>
      <select v-model="chatID" aria-label="Chat" @change="changeChat"><option value="">全部 Chat</option><option v-for="chat in chats" :key="chat.id" :value="chat.id">{{ chat.name }}</option></select>
      <select v-model="taskID" aria-label="Task" @change="load"><option value="">全部 Task</option><option v-if="taskID && !tasks.some(task => task.id === taskID)" :value="taskID">{{ taskTitle(taskID) }}</option><option v-for="task in tasks" :key="task.id" :value="task.id">{{ task.chat_name ? `${task.chat_name} / ` : "" }}{{ task.title }}</option></select>
      <button v-if="tasksMore" :disabled="tasksLoading" @click="loadTasks(true)">{{ tasksLoading ? "加载中…" : "更多 Task" }}</button>
    </div>
    <div v-if="chatID || taskID" class="filter-status"><span>当前范围：{{ chats.find(chat => chat.id === chatID)?.name ?? "全部 Chat" }}{{ taskID ? ` / ${taskTitle(taskID)}` : "" }}</span><button @click="resetFilters">清除范围筛选</button></div>
    <div v-if="error" class="error"><i class="bi bi-exclamation-triangle" /> {{ error }}</div>

    <div v-if="current" class="content" :aria-busy="loading">
      <p v-if="current.available === false" class="note">该账本当前不可用，请检查 LLM 服务状态。</p>
      <div class="summary-grid">
        <template v-if="ledger === 'agent'">
          <div><span>Tasks</span><strong :title="summary('tasks').toLocaleString()">{{ formatCompact(summary('tasks')) }}</strong></div>
          <div><span>Prompts</span><strong :title="summary('prompts').toLocaleString()">{{ formatCompact(summary('prompts')) }}</strong></div>
          <div><span>Turns</span><strong :title="summary('turns').toLocaleString()">{{ formatCompact(summary('turns')) }}</strong><small>{{ formatCompact(summary('failed_turns')) }} failed</small></div>
          <div><span>Decisions</span><strong :title="summary('decisions').toLocaleString()">{{ formatCompact(summary('decisions')) }}</strong><small>{{ formatCompact(summary('pending_decisions')) }} pending</small></div>
          <div><span>工具调用</span><strong :title="summary('tool_calls').toLocaleString()">{{ formatCompact(summary('tool_calls')) }}</strong></div>
          <div><span>Input</span><strong :title="summary('input_tokens').toLocaleString()">{{ formatCompact(summary('input_tokens')) }}</strong><small>cache {{ formatCompact(summary('cached_input_tokens')) }}</small></div>
          <div><span>Output</span><strong :title="summary('output_tokens').toLocaleString()">{{ formatCompact(summary('output_tokens')) }}</strong><small>reasoning {{ formatCompact(summary('reasoning_output_tokens')) }}</small></div>
          <div class="accent"><span>Total Tokens</span><strong :title="summary('total_tokens').toLocaleString()">{{ formatCompact(summary('total_tokens')) }}</strong><small>{{ formatCompact(summary('usage_events')) }} 次真实上报</small></div>
          <div><span>平均 Turn</span><strong>{{ formatDuration(summary('average_turn_latency_ms')) }}</strong></div>
          <div><span>Token 覆盖率</span><strong>{{ percent(summary('usage_coverage_percent')) }}</strong><small>{{ formatCompact(summary('turns_with_usage')) }} / {{ formatCompact(summary('turns')) }} turns</small></div>
        </template>
        <template v-else>
          <div><span>LLM Calls</span><strong :title="summary('calls').toLocaleString()">{{ formatCompact(summary('calls')) }}</strong><small>{{ formatCompact(summary('succeeded_calls')) }} succeeded</small></div>
          <div><span>Attempts</span><strong :title="summary('attempts').toLocaleString()">{{ formatCompact(summary('attempts')) }}</strong><small>含 fallback</small></div>
          <div><span>失败 Calls</span><strong :title="summary('failed_calls').toLocaleString()">{{ formatCompact(summary('failed_calls')) }}</strong></div>
          <div><span>Input</span><strong :title="summary('input_tokens').toLocaleString()">{{ formatCompact(summary('input_tokens')) }}</strong><small>cache {{ formatCompact(summary('cached_input_tokens')) }}</small></div>
          <div><span>Output</span><strong :title="summary('output_tokens').toLocaleString()">{{ formatCompact(summary('output_tokens')) }}</strong><small>reasoning {{ formatCompact(summary('reasoning_output_tokens')) }}</small></div>
          <div class="accent"><span>Total Tokens</span><strong :title="summary('total_tokens').toLocaleString()">{{ formatCompact(summary('total_tokens')) }}</strong><small>Viewer 自身调用</small></div>
          <div><span>平均 Attempt</span><strong>{{ formatDuration(summary('average_latency_ms')) }}</strong></div>
          <div><span>Usage 覆盖率</span><strong>{{ percent(summary('usage_coverage_percent')) }}</strong><small>{{ formatCompact(summary('usage_attempts')) }} / {{ formatCompact(summary('attempts')) }} attempts</small></div>
        </template>
      </div>

      <div class="visualizations">
      <section class="panel">
        <div class="section-title"><h2>Token 趋势</h2><span>{{ granularity === 'day' ? '按日' : granularity === 'week' ? '按周' : '按月' }} · {{ current.timezone }}</span></div>
        <TrendChart :labels="groupedDaily.map(point => point.date)" :series="tokenSeries" />
      </section>

      <section class="panel">
        <div class="section-title"><h2>活动日历</h2><span>按所选指标着色</span></div>
        <ActivityHeatmap :days="daily" :ledger="ledger" @select="selectDay" />
      </section>
      </div>

      <section v-if="ledger === 'agent'" class="panel sources-panel">
        <div class="section-title"><div><h2>Token 来源</h2><p class="note">保留执行时的 Role / Provider / Model，切换配置后分别记账。</p></div><input v-model="sourceSearch" type="search" aria-label="搜索用量来源" placeholder="搜索 Role、Provider、Model"></div>
        <div class="table-wrap"><table><thead><tr><th>Role / Agent</th><th>Provider / Model</th><th>Turns</th><th>上报覆盖</th><th>Tokens</th></tr></thead><tbody><tr v-for="row in filteredSources" :key="`${row.role_id}/${row.name}/${row.agent}/${row.provider}/${row.model}`"><td class="name">{{ row.name }}<small>{{ row.agent || '未知 Agent' }}</small></td><td class="name" :title="`${row.provider} / ${row.model}`">{{ row.provider || '默认 Provider' }}<small>{{ row.model || '默认模型' }}</small></td><td>{{ row.turns }}</td><td><span class="usage-status" :class="{ missing: !row.usage_events }" :title="`${row.turns_with_usage} / ${row.turns} 个范围内开始的 Turn 上报 usage；${row.usage_events} 条上报记录`">{{ row.usage_events ? row.turns ? `${row.turns_with_usage} / ${row.turns} Turns` : '范围外开始' : '未上报' }}</span></td><td :title="row.total_tokens.toLocaleString()">{{ row.usage_events ? formatCompact(row.total_tokens) : '—' }}</td></tr><tr v-if="!filteredSources.length"><td colspan="5" class="empty">{{ sourceSearch ? '没有匹配的来源' : '当前范围没有 Agent 活动' }}</td></tr></tbody></table></div>
        <p class="note source-note">未上报不代表零消耗。旧 Hermes 轮次缺少真实 usage，无法按 Turn 准确回填；更新后的轮次会自动采集。覆盖率按范围内开始的 Turn 计算，Token 按上报时间计入。</p>
      </section>

      <div v-if="ledger === 'llm'" class="breakdowns">
        <section class="panel"><div class="section-title"><h2>按用途</h2></div><div v-for="row in current.by_purpose ?? []" :key="row.name" class="breakdown-row"><span>{{ row.name }}</span><span>{{ formatCompact(row.calls ?? 0) }} calls / {{ formatCompact(row.attempts ?? 0) }} attempts</span><strong>{{ formatCompact(row.total_tokens) }}</strong></div></section>
        <section class="panel"><div class="section-title"><h2>按模型</h2></div><div v-for="row in current.by_model ?? []" :key="row.name" class="breakdown-row"><span>{{ row.name }}</span><span>{{ formatCompact(row.attempts ?? 0) }} attempts</span><strong>{{ formatCompact(row.total_tokens) }}</strong></div></section>
      </div>

      <div class="rankings">
        <section class="panel"><div class="section-title"><h2>Task Top 10</h2><span>点击可筛选</span></div><div class="table-wrap"><table><thead><tr><th>#</th><th>Task</th><th>{{ ledger === 'agent' ? 'Turns' : 'Attempts' }}</th><th>Tokens</th></tr></thead><tbody><tr v-for="(row, index) in current.top_tasks ?? []" :key="row.task_id" tabindex="0" @click="selectTask(row.task_id)" @keydown.enter="selectTask(row.task_id)" @keydown.space.prevent="selectTask(row.task_id)"><td>{{ index + 1 }}</td><td class="name" :title="taskTitle(row.task_id)">{{ taskTitle(row.task_id) }}</td><td>{{ formatCompact(ledger === 'agent' ? row.turns : row.attempts) }}</td><td>{{ formatCompact(row.total_tokens) }}</td></tr><tr v-if="!current.top_tasks?.length"><td colspan="4" class="empty">当前范围没有记录</td></tr></tbody></table></div></section>
        <section v-if="ledger === 'agent'" class="panel"><div class="section-title"><h2>Turn Top 10</h2></div><div class="table-wrap"><table><thead><tr><th>#</th><th>Turn / Role</th><th>工具</th><th>Tokens</th></tr></thead><tbody><tr v-for="(row, index) in current.top_turns ?? []" :key="row.turn_id" tabindex="0" @click="selectTask(row.task_id)" @keydown.enter="selectTask(row.task_id)" @keydown.space.prevent="selectTask(row.task_id)"><td>{{ index + 1 }}</td><td class="name"><span :title="row.task_title">{{ row.task_title }}</span><small>{{ row.role_name }} · {{ row.model || row.provider }}</small></td><td>{{ row.tool_calls }}</td><td>{{ formatCompact(row.total_tokens) }}</td></tr><tr v-if="!current.top_turns?.length"><td colspan="4" class="empty">当前范围没有记录</td></tr></tbody></table></div></section>
        <section v-if="ledger === 'agent'" class="panel"><div class="section-title"><h2>Role Top 10</h2></div><div class="table-wrap"><table><thead><tr><th>#</th><th>Role</th><th>Turns</th><th>Tokens</th></tr></thead><tbody><tr v-for="(row, index) in current.top_roles ?? []" :key="row.role_id || row.name"><td>{{ index + 1 }}</td><td class="name">{{ row.name }}</td><td>{{ row.turns }}</td><td>{{ formatCompact(row.total_tokens) }}</td></tr><tr v-if="!current.top_roles?.length"><td colspan="4" class="empty">当前范围没有记录</td></tr></tbody></table></div></section>
        <section v-if="ledger === 'agent'" class="panel"><div class="section-title"><h2>Tool Top 10</h2></div><div class="table-wrap"><table><thead><tr><th>#</th><th>Tool</th><th>Calls</th><th /></tr></thead><tbody><tr v-for="(row, index) in current.top_tools ?? []" :key="row.name"><td>{{ index + 1 }}</td><td class="name">{{ row.name }}</td><td>{{ formatCompact(row.calls) }}</td><td /></tr><tr v-if="!current.top_tools?.length"><td colspan="4" class="empty">当前范围没有记录</td></tr></tbody></table></div></section>
        <section v-else class="panel"><div class="section-title"><h2>账本边界</h2></div><p class="note">这里只统计 Viewer 的路由、标题、Summary、语音及 HTTP facade 等自身调用。Agent 内部上下文、工具循环和 Token 不会重复进入这套账。</p></section>
      </div>
      <div v-if="ledger === 'agent'" class="footnote">Cached input 与 reasoning output 是子集，不重复加到 Total。ACP context usage 不计为 Token 消耗。</div>
    </div>
    <div v-else-if="loading" class="empty">正在汇总真实账本…</div>
  </section>
</template>

<style scoped>
.metrics-pane { background: var(--color-canvas); color: var(--color-text); display: flex; flex-direction: column; height: 100%; min-height: 0; overflow: hidden; }
.toolbar { align-items: center; border-bottom: 1px solid var(--color-border); display: flex; flex: 0 0 auto; justify-content: space-between; padding: 8px 14px; }
.tabs { display: flex; gap: 4px; }
button, select, input { background: var(--color-canvas); border: 1px solid var(--color-border); border-radius: var(--radius-sm); color: var(--color-text); font: inherit; padding: 4px 8px; }
button { cursor: pointer; }
button:hover { background: var(--color-surface-hover); }
button.active { background: var(--color-surface-selected); border-color: var(--color-accent); color: var(--color-accent); }
button:disabled { cursor: default; opacity: .5; }
.icon-button { padding: 3px 7px; }
.filters { align-items: center; display: flex; flex: 0 0 auto; flex-wrap: wrap; gap: 7px; padding: 9px 14px; }
.filters label { align-items: center; color: var(--color-text-muted); display: flex; gap: 5px; }
.presets { display: flex; gap: 3px; }
.filters select { max-width: 210px; }
.content { display: flex; flex: 1; flex-direction: column; gap: 10px; min-height: 0; overflow: auto; padding: 0 14px 18px; }
.summary-grid { display: grid; gap: 1px; grid-template-columns: repeat(auto-fit, minmax(108px, 1fr)); }
.summary-grid > div { background: var(--color-surface-raised); display: flex; flex-direction: column; min-height: 65px; padding: 9px 10px; }
.summary-grid span { color: var(--color-text-muted); font-size: var(--font-size-ui-small); }
.summary-grid strong { font-size: calc(var(--font-size-ui) * 1.35); font-weight: 600; margin-top: 4px; }
.summary-grid small { color: var(--color-text-subtle); margin-top: auto; }
.summary-grid .accent { background: var(--color-surface-selected); }
.panel { border: 1px solid var(--color-border); min-width: 0; padding: 10px 12px; }
.section-title { align-items: baseline; display: flex; justify-content: space-between; margin-bottom: 6px; }
h2 { font-size: var(--font-size-ui); font-weight: 600; margin: 0; }
.section-title span, .footnote { color: var(--color-text-subtle); font-size: var(--font-size-ui-small); }
.rankings, .breakdowns { display: grid; gap: 10px; grid-template-columns: repeat(auto-fit, minmax(300px, 1fr)); }
.table-wrap { overflow-x: auto; }
table { border-collapse: collapse; font-size: var(--font-size-ui-small); width: 100%; }
th { color: var(--color-text-subtle); font-weight: 400; text-align: left; }
th, td { border-bottom: 1px solid var(--color-border); padding: 5px 6px; white-space: nowrap; }
th:first-child, td:first-child { color: var(--color-text-subtle); width: 22px; }
th:last-child, td:last-child { text-align: right; }
td.name { max-width: 200px; overflow: hidden; text-overflow: ellipsis; }
td.name span, td.name small { display: block; overflow: hidden; text-overflow: ellipsis; }
td.name small { color: var(--color-text-subtle); }
tbody tr { cursor: default; }
.rankings section:first-child tbody tr, .rankings section:nth-child(2) tbody tr { cursor: pointer; }
tbody tr:hover { background: var(--color-surface-hover); }
.breakdown-row { align-items: center; border-bottom: 1px solid var(--color-border); display: grid; font-size: var(--font-size-ui-small); gap: 8px; grid-template-columns: minmax(90px, 1fr) auto auto; padding: 6px 0; }
.breakdown-row > span:nth-child(2) { color: var(--color-text-subtle); }
.note { color: var(--color-text-muted); line-height: 1.7; margin: 0; }
.error { color: var(--color-danger); margin: 0 14px 8px; }
.empty { color: var(--color-text-muted); padding: 30px; text-align: center; }
.spinning { display: inline-block; animation: spin 1s linear infinite; }
.metrics-pane { container-type: inline-size; }
.visualizations { display: grid; grid-template-columns: minmax(0, 1fr); gap: 18px; }
@container (min-width: 1000px) { .visualizations { grid-template-columns: minmax(0, 1.6fr) minmax(0, 1fr); align-items: start; } }
.toolbar { padding: 20px 22px 16px; gap: 16px; align-items: flex-start; border-bottom: 0; }
.page-heading h1 { margin: 4px 0; font-size: calc(var(--font-size-ui) * 1.7); font-weight: 600; letter-spacing: -.03em; }
.eyebrow { color: var(--color-accent); font-size: 9px; letter-spacing: .16em; font-weight: 600; }
.page-heading p { color: var(--color-text-muted); margin: 5px 0 0; font-size: var(--font-size-ui-small); }
.toolbar-actions { display: flex; align-items: center; justify-content: flex-end; gap: 8px; flex-wrap: wrap; }
.updated { color: var(--color-text-subtle); font-size: var(--font-size-ui-small); }
.tabs { padding: 3px; border-radius: 8px; background: var(--color-surface-hover); }.tabs button { border-color: transparent; background: transparent; }.tabs button.active { background: var(--color-canvas); box-shadow: 0 1px 4px #0001; }
.filters { margin: 0 22px 16px; border: 1px solid var(--color-border); background: var(--color-surface-raised); border-radius: 10px; padding: 12px; gap: 9px; }
input, select { min-height: 30px; }.filter-status { display: flex; justify-content: space-between; align-items: center; gap: 8px; padding: 0 22px 12px; color: var(--color-text-muted); }
.content { padding: 0 22px 24px; gap: 18px; }
.summary-grid { gap: 10px; grid-template-columns: repeat(auto-fit, minmax(135px, 1fr)); }.summary-grid > div { border: 1px solid var(--color-border); border-radius: 10px; min-height: 95px; padding: 14px; }.summary-grid strong { font-size: calc(var(--font-size-ui) * 1.85); letter-spacing: -.035em; font-variant-numeric: tabular-nums; margin: 6px 0 10px; }.summary-grid .accent { border-color: color-mix(in srgb, var(--color-accent) 45%, var(--color-border)); }.summary-grid .accent strong { color: var(--color-accent); }
.panel { border-radius: 12px; background: var(--color-surface-raised); padding: 18px; box-shadow: 0 2px 5px #00000003; }.section-title { gap: 12px; margin-bottom: 14px; flex-wrap: wrap; }h2 { font-size: calc(var(--font-size-ui) * 1.1); }.section-title .note { margin-top: 5px; }
.rankings, .breakdowns { gap: 18px; grid-template-columns: repeat(auto-fit, minmax(min(100%, 340px), 1fr)); }
th, td { padding: 10px 8px; border-bottom-color: color-mix(in srgb, var(--color-border) 65%, transparent); }th { font-size: 10px; }tbody tr:last-child td { border-bottom: 0; }td { font-variant-numeric: tabular-nums; }td.name small { display: block; margin-top: 4px; font-size: 10px; }.sources-panel th:first-child, .sources-panel td:first-child { width: auto; color: var(--color-text); }.source-note { font-size: var(--font-size-ui-small); border-top: 1px solid var(--color-border); padding-top: 12px; margin-top: 8px; }.usage-status { color: var(--color-accent); white-space: nowrap; }.usage-status.missing { color: var(--color-text-subtle); }
button:focus-visible, input:focus-visible, select:focus-visible { outline: 2px solid var(--color-accent); outline-offset: 2px; }
@container (max-width: 680px) { .toolbar { flex-direction: column; padding: 16px; }.toolbar-actions { justify-content: flex-start; }.filters { margin: 0 16px 14px; }.content { padding: 0 16px 20px; }.summary-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }.panel { padding: 14px; }.updated { display: none; } }
@keyframes spin { to { transform: rotate(360deg); } }
@media (max-width: 720px) { .filters { align-items: stretch; }.filters label, .filters select { max-width: none; }.rankings, .breakdowns { grid-template-columns: 1fr; }.summary-grid { grid-template-columns: repeat(2, 1fr); } }
</style>

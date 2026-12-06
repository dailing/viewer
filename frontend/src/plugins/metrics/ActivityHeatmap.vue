<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { formatCompact } from "./metricsFormat";

interface Day { date: string; total_tokens: number; input_tokens: number; output_tokens: number; prompts?: number; turns?: number; tool_calls?: number; calls?: number; attempts?: number }
const props = defineProps<{ days: Day[]; ledger: string }>();
const emit = defineEmits<{ select: [date: string] }>();
const metric = ref("total_tokens");
const hovered = ref<Day | null>(null);
const position = ref({ left: "0px", top: "0px" });
const options = computed(() => props.ledger === "agent"
  ? [{ key: "total_tokens", label: "Tokens" }, { key: "turns", label: "Turns" }, { key: "prompts", label: "Prompts" }, { key: "tool_calls", label: "工具调用" }]
  : [{ key: "total_tokens", label: "Tokens" }, { key: "calls", label: "Calls" }, { key: "attempts", label: "Attempts" }]);
watch(() => props.ledger, () => { metric.value = "total_tokens"; hovered.value = null; });
watch(() => props.days, () => { hovered.value = null; });
const cells = computed(() => {
  if (!props.days.length) return [];
  const weekday = (new Date(`${props.days[0]!.date}T12:00:00`).getDay() + 6) % 7;
  return [...Array.from({ length: weekday }, () => null), ...props.days];
});
const months = computed(() => cells.value.flatMap((day, index) => {
  if (!day || (index > 0 && day.date.slice(0, 7) === cells.value[index - 1]?.date.slice(0, 7))) return [];
  return [{ label: `${Number(day.date.slice(5, 7))}月`, column: Math.floor(index / 7) + 1 }];
}).filter((month, index, values) => index === 0 || month.label !== values[index - 1]?.label));
function value(day: Day): number { return Number(day[metric.value as keyof Day] ?? 0); }
const maximum = computed(() => Math.max(1, ...props.days.map(value)));
const total = computed(() => props.days.reduce((sum, day) => sum + value(day), 0));
const activeDays = computed(() => props.days.filter(day => value(day) > 0).length);
function level(day: Day): number { return value(day) === 0 ? 0 : Math.max(1, Math.ceil(Math.sqrt(value(day) / maximum.value) * 4)); }
function show(day: Day, event: Event): void {
  const box = (event.currentTarget as HTMLElement).getBoundingClientRect();
  position.value = { left: `${Math.max(8, Math.min(box.left - 100, window.innerWidth - 252))}px`, top: `${box.top > 230 ? box.top - 210 : box.bottom + 8}px` };
  hovered.value = day;
}
function dismiss(): void { hovered.value = null; }
onMounted(() => window.addEventListener("scroll", dismiss, true));
onUnmounted(() => window.removeEventListener("scroll", dismiss, true));
function title(day: Day): string {
  return `${day.date} · ${day.total_tokens.toLocaleString()} Tokens · 点击筛选当天`;
}
</script>

<template>
  <div class="activity-map">
    <div class="map-controls"><span>{{ activeDays }} 个活跃日 <b>·</b> {{ formatCompact(total) }} {{ options.find(option => option.key === metric)?.label }}</span><div class="metric-switch" aria-label="热力图指标"><button v-for="option in options" :key="option.key" :class="{ active: metric === option.key }" :aria-pressed="metric === option.key" @click="metric = option.key">{{ option.label }}</button></div></div>
    <div class="calendar-scroll" @scroll="hovered = null">
      <div class="calendar">
        <div class="months"><span v-for="month in months" :key="month.column" :style="{ gridColumn: month.column }">{{ month.label }}</span></div>
        <div class="weekdays"><span v-for="(label, index) in ['一', '', '三', '', '五', '', '日']" :key="index">{{ label }}</span></div>
        <div class="cells" @mouseleave="hovered = null">
          <template v-for="(day, index) in cells" :key="day?.date ?? index"><button v-if="day" class="cell" :class="`level-${level(day)}`" :aria-label="title(day)" @mouseenter="show(day, $event)" @focus="show(day, $event)" @blur="hovered = null" @keydown.esc="hovered = null" @click="hovered = null; emit('select', day.date)" /><span v-else class="cell blank" /></template>
        </div>
      </div>
    </div>
    <footer><span>悬停查看详情 · 点击筛选当天</span><div class="scale"><span>少</span><i v-for="index in 5" :key="index" :class="`level-${index - 1}`" /><span>多</span></div></footer>
    <Teleport to=".app-shell"><div v-if="hovered" class="metrics-day-tooltip" role="tooltip" :style="position"><strong>{{ hovered.date }}</strong><dl><dt>Tokens</dt><dd>{{ hovered.total_tokens.toLocaleString() }}</dd><dt>Input / Output</dt><dd>{{ hovered.input_tokens.toLocaleString() }} / {{ hovered.output_tokens.toLocaleString() }}</dd><template v-if="ledger === 'agent'"><dt>Prompts / Turns</dt><dd>{{ hovered.prompts ?? 0 }} / {{ hovered.turns ?? 0 }}</dd><dt>工具调用</dt><dd>{{ hovered.tool_calls ?? 0 }}</dd></template><template v-else><dt>Calls / Attempts</dt><dd>{{ hovered.calls ?? 0 }} / {{ hovered.attempts ?? 0 }}</dd></template></dl><small>点击查看当天统计</small></div></Teleport>
  </div>
</template>

<style scoped>
.map-controls, footer, .scale, .metric-switch { display: flex; align-items: center; gap: 6px; }
.map-controls { justify-content: space-between; gap: 12px; flex-wrap: wrap; margin: 8px 0 18px; }
.map-controls > span, footer { color: var(--color-text-muted); font-size: var(--font-size-ui-small); }
b { font-weight: 400; margin: 0 5px; opacity: .4; }
.metric-switch { border: 1px solid var(--color-border); border-radius: 7px; padding: 3px; background: var(--color-canvas); }
.metric-switch button { background: transparent; border: 0; color: var(--color-text-muted); font: inherit; font-size: var(--font-size-ui-small); padding: 4px 9px; border-radius: 4px; cursor: pointer; }
.metric-switch button.active { background: var(--color-surface-selected); color: var(--color-accent); }
.calendar-scroll { overflow-x: auto; padding-bottom: 12px; }
.calendar { display: grid; grid-template-columns: 20px max-content; grid-template-rows: 20px auto; gap: 4px 8px; width: max-content; margin-inline: auto; }
.months { grid-column: 2; display: grid; grid-auto-columns: 17px; font-size: 10px; color: var(--color-text-muted); }
.months span { white-space: nowrap; }
.weekdays { grid-row: 2; display: grid; grid-template-rows: repeat(7, 13px); gap: 4px; color: var(--color-text-subtle); font-size: 10px; line-height: 13px; }
.cells { display: grid; grid-auto-flow: column; grid-auto-columns: 13px; grid-template-rows: repeat(7, 13px); gap: 4px; }
.cell, .scale i { display: block; border: 1px solid color-mix(in srgb, var(--color-text) 7%, transparent); border-radius: 3px; width: 13px; height: 13px; background: var(--color-surface-hover); padding: 0; }
.cell { cursor: pointer; transition: transform .12s; }.cell:hover, .cell:focus-visible { outline: 2px solid var(--color-accent); outline-offset: 2px; transform: scale(1.15); }.blank { visibility: hidden; }
.level-1 { background: color-mix(in srgb, var(--color-accent) 25%, var(--color-canvas)) !important; }.level-2 { background: color-mix(in srgb, var(--color-accent) 45%, var(--color-canvas)) !important; }.level-3 { background: color-mix(in srgb, var(--color-accent) 70%, var(--color-canvas)) !important; }.level-4 { background: var(--color-accent) !important; }
footer { justify-content: space-between; flex-wrap: wrap; margin-top: 4px; }.scale i { width: 10px; height: 10px; }
</style>
<style>
.metrics-day-tooltip { position: fixed; width: 240px; box-sizing: border-box; z-index: 10000; pointer-events: none; border: 1px solid var(--color-border, #888); border-radius: 10px; background: var(--color-surface-raised, #24272c); color: var(--color-text, #eee); box-shadow: 0 8px 30px #0003; padding: 14px; font-size: 12px; font-variant-numeric: tabular-nums; }
.metrics-day-tooltip dl { display: grid; grid-template-columns: auto auto; gap: 8px; margin: 14px 0; }.metrics-day-tooltip dt { font-weight: 400; opacity: .65; }.metrics-day-tooltip dd { text-align: right; margin: 0; }.metrics-day-tooltip small { opacity: .6; }
</style>

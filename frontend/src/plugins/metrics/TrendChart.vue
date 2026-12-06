<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { formatCompact } from "./metricsFormat";
export interface TrendSeries { name: string; color: string; values: number[] }
const props = defineProps<{ labels: string[]; series: TrendSeries[]; height?: number }>();
const width = 760, left = 56, right = 22, top = 22, bottom = 34;
const height = computed(() => props.height ?? 230);
const hidden = ref<string[]>([]);
const hovered = ref<number | null>(null);
const visible = computed(() => props.series.filter(item => !hidden.value.includes(item.name)));
const maximum = computed(() => Math.max(1, ...visible.value.flatMap(item => item.values)));
const plotWidth = width - left - right;
const plotHeight = computed(() => height.value - top - bottom);
watch(() => props.labels, () => { hovered.value = null; });
function toggle(name: string): void { hidden.value = hidden.value.includes(name) ? hidden.value.filter(item => item !== name) : [...hidden.value, name]; }
function x(index: number): number { return left + (props.labels.length <= 1 ? plotWidth / 2 : index * plotWidth / (props.labels.length - 1)); }
function y(value: number): number { return top + plotHeight.value * (1 - value / maximum.value); }
function path(values: number[]): string { return values.map((value, index) => `${index === 0 ? 'M' : 'L'}${x(index).toFixed(2)},${y(value).toFixed(2)}`).join(' '); }
function inspect(event: PointerEvent): void {
  const bounds = (event.currentTarget as SVGElement).getBoundingClientRect();
  const offset = (event.clientX - bounds.left) / bounds.width * width;
  hovered.value = props.labels.length ? Math.max(0, Math.min(props.labels.length - 1, Math.round((offset - left) / plotWidth * (props.labels.length - 1)))) : null;
}
function step(direction: number): void { if (props.labels.length) hovered.value = Math.max(0, Math.min(props.labels.length - 1, (hovered.value ?? -1) + direction)); }
const tickIndexes = computed(() => props.labels.length <= 5 ? props.labels.map((_, index) => index) : [...new Set([0, .25, .5, .75, 1].map(fraction => Math.round((props.labels.length - 1) * fraction)))]);
const activeLabel = computed(() => hovered.value === null ? '悬停查看数值 · 点击图例切换曲线' : props.labels[hovered.value]);
</script>

<template>
  <div class="trend">
    <div class="chart-head"><span>{{ activeLabel }}</span><div class="legend"><button v-for="item in series" :key="item.name" :aria-pressed="!hidden.includes(item.name)" :class="{ muted: hidden.includes(item.name) }" @click="toggle(item.name)"><i :style="{ background: item.color }" />{{ item.name }}<b v-if="hovered !== null">{{ (item.values[hovered] ?? 0).toLocaleString() }}</b></button></div></div>
    <svg :viewBox="`0 0 ${width} ${height}`" role="img" aria-label="Token 趋势；左右方向键查看每个时间段，Escape 关闭详情" tabindex="0" @pointermove="inspect" @pointerleave="hovered = null" @keydown.right.prevent="step(1)" @keydown.left.prevent="step(-1)" @keydown.esc="hovered = null" @blur="hovered = null">
      <template v-for="tick in 5" :key="tick"><line :x1="left" :x2="width - right" :y1="top + plotHeight * (tick - 1) / 4" :y2="top + plotHeight * (tick - 1) / 4" class="grid" /><text :x="left - 10" :y="top + plotHeight * (tick - 1) / 4 + 3" text-anchor="end" class="axis">{{ formatCompact(maximum * (5 - tick) / 4) }}</text></template>
      <path v-for="item in visible" :key="`${item.name}-fill`" :d="item.values.length ? `${path(item.values)} L${x(item.values.length - 1)},${y(0)} L${x(0)},${y(0)} Z` : ''" :fill="item.color" opacity=".045" />
      <path v-for="item in visible" :key="item.name" :d="path(item.values)" :stroke="item.color" class="line" />
      <line v-if="hovered !== null" :x1="x(hovered)" :x2="x(hovered)" :y1="top" :y2="height - bottom" class="crosshair" />
      <template v-for="item in visible" :key="`${item.name}-point`"><circle v-if="hovered !== null || labels.length === 1" :cx="x(hovered ?? 0)" :cy="y(item.values[hovered ?? 0] ?? 0)" r="4" :fill="item.color" class="dot" /></template>
      <text v-for="index in tickIndexes" :key="`date-${index}`" :x="x(index)" :y="height - 9" text-anchor="middle" class="axis">{{ labels[index]?.length === 7 ? labels[index] : labels[index]?.slice(5) }}</text>
    </svg>
    <div v-if="!labels.length" class="empty">当前范围没有记录</div>
  </div>
</template>

<style scoped>
.trend { min-width: 0; position: relative; font-variant-numeric: tabular-nums; }
.chart-head, .legend { display: flex; align-items: center; flex-wrap: wrap; gap: 10px; }.chart-head { justify-content: space-between; min-height: 30px; }.chart-head > span { color: var(--color-text-subtle); font-size: var(--font-size-ui-small); }
.legend { gap: 5px; }.legend button { display: inline-flex; align-items: center; gap: 6px; background: transparent; border: 0; border-radius: 5px; padding: 4px 7px; cursor: pointer; font: inherit; font-size: var(--font-size-ui-small); color: var(--color-text-muted); }.legend button:hover { background: var(--color-surface-hover); }.legend button.muted { opacity: .35; text-decoration: line-through; }.legend i { border-radius: 2px; width: 14px; height: 3px; }.legend b { font-weight: 500; color: var(--color-text); }
svg { display: block; width: 100%; height: auto; max-width: 1100px; overflow: visible; touch-action: pan-y; }.grid { stroke: var(--color-border); stroke-opacity: .6; stroke-dasharray: 3 5; }.axis { fill: var(--color-text-subtle); font-size: 10px; }.line { fill: none; stroke-linecap: round; stroke-linejoin: round; stroke-width: 2.4; vector-effect: non-scaling-stroke; }.crosshair { stroke: var(--color-text-subtle); stroke-dasharray: 4 4; }.dot { stroke: var(--color-canvas); stroke-width: 2; }.empty { position: absolute; inset: 50% 0 auto; text-align: center; color: var(--color-text-muted); }
</style>

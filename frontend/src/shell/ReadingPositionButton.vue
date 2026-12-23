<script setup lang="ts">
defineProps<{ loading?: boolean }>();
const emit = defineEmits<{ restore: []; dismiss: [] }>();
</script>

<template>
  <div class="reading-position-return">
    <button
      type="button"
      class="reading-position-restore"
      :disabled="loading"
      title="回到上次阅读位置"
      @click="emit('restore')"
    >
      <i class="bi" :class="loading ? 'bi-arrow-repeat spin' : 'bi-arrow-counterclockwise'" aria-hidden="true" />
      <span>{{ loading ? "正在返回…" : "回到上次位置" }}</span>
    </button>
    <button
      type="button"
      class="reading-position-dismiss"
      :disabled="loading"
      title="本次不再提示"
      aria-label="本次不再提示"
      @click="emit('dismiss')"
    >
      <i class="bi bi-x-lg" aria-hidden="true" />
    </button>
  </div>
</template>

<style scoped>
.reading-position-return {
  align-items: center;
  backdrop-filter: blur(6px);
  background: color-mix(in srgb, var(--color-surface-raised) 88%, transparent);
  border: 1px solid color-mix(in srgb, var(--color-border) 80%, transparent);
  border-radius: 999px;
  box-shadow: 0 2px 10px rgb(0 0 0 / 8%);
  color: var(--color-text-muted);
  display: inline-flex;
  left: 50%;
  max-width: calc(100% - 96px);
  padding: 2px 4px 2px 2px;
  position: absolute;
  top: 8px;
  transform: translateX(-50%);
  z-index: 18;
}
.reading-position-return button {
  align-items: center;
  background: transparent;
  border: 0;
  color: inherit;
  display: inline-flex;
  font-size: var(--font-size-ui-small);
  line-height: 1;
  min-height: 26px;
  padding: 0 7px;
  white-space: nowrap;
}
.reading-position-return button:hover:not(:disabled) { color: var(--color-text); }
.reading-position-return button:disabled { cursor: wait; opacity: .65; }
.reading-position-restore { gap: 5px; }
.reading-position-dismiss { border-left: 1px solid var(--color-border) !important; border-radius: 0; padding: 0 4px 0 8px !important; }
.spin { animation: spin 1s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }
</style>

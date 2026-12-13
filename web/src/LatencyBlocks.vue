<script setup lang="ts">
import { computed } from "vue";
const props = defineProps<{ samples: number[][]; status: string }>();
const columns = computed(() => {
  const points = props.samples.slice(-12);
  const values = points.map(([, ms]) => ms).filter((ms) => ms >= 0);
  const floor = values.length ? Math.min(...values) : 0;
  // Scale to this route, with a minimum span so 1 ms noise isn't a full spike.
  const span = Math.max(4, Math.max(0, ...values) - floor);
  return points.map(([time, ms]) => ({
    time,
    height: ms < 0 ? 0 : 1 + Math.round((4 * (ms - floor)) / span),
    label:
      new Date(time * 1000).toLocaleTimeString() +
      " · " +
      (ms < 0 ? "连接失败" : ms + " ms"),
  }));
});
</script>
<template>
  <div class="latency">
    <span>TCP · {{ status }}</span>
    <span
      v-if="columns.length"
      class="blocks"
      role="img"
      :aria-label="
        '入口到落地，最近 12 次 TCP 延迟，越高越慢，右侧最新。' + status
      "
    >
      <span
        v-for="column in columns"
        :key="column.time"
        class="stack"
        :title="column.label"
      >
        <i v-for="level in column.height" :key="level" />
        <b v-if="!column.height">×</b>
      </span>
    </span>
  </div>
</template>
<style scoped>
.latency {
  display: flex;
  align-items: center;
  gap: 8px;
  line-height: 16px;
  min-height: 24px;
  margin-top: 3px;
  white-space: nowrap;
  color: #667387;
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}
.blocks {
  display: inline-flex;
  color: #119477;
  align-items: flex-end;
}
.stack {
  display: flex;
  flex-direction: column-reverse;
  align-items: center;
  gap: 1px;
  width: 6px;
  height: 24px;
}
i {
  width: 4px;
  height: 4px;
  background: currentColor;
  border-radius: 0.5px;
}
b {
  font: bold 11px/10px monospace;
}
.stack:hover {
  background: #11947718;
  outline: 1px solid #11947745;
}
</style>

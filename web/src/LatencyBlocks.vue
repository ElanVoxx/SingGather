<script setup lang="ts">
import { computed } from "vue";
const props = defineProps<{ samples: number[][]; status: string }>();
const cells = computed(() => {
  const points = props.samples.slice(-12);
  return Array.from({ length: 12 }, (_, i) => {
    const point = points[i - 12 + points.length];
    if (!point) return { tone: "empty", label: "暂无采样" };
    const [time, ms] = point;
    const tone =
      ms < 0
        ? "fail"
        : ms <= 50
          ? "fast"
          : ms <= 100
            ? "good"
            : ms <= 200
              ? "medium"
              : "slow";
    return {
      tone,
      label:
        new Date(time * 1000).toLocaleTimeString() +
        " · " +
        (ms < 0 ? "连接失败" : ms + " ms"),
    };
  });
});
</script>
<template>
  <div class="latency">
    <span>TCP · {{ status }}</span
    ><span
      class="blocks"
      role="img"
      :aria-label="'入口到落地，最近 12 次 TCP 采样，右侧最新。' + status"
      ><i
        v-for="(cell, i) in cells"
        :key="i"
        :class="cell.tone"
        :title="cell.label"
    /></span>
  </div>
</template>
<style scoped>
.latency {
  display: flex;
  align-items: center;
  gap: 8px;
  line-height: 16px;
  height: 16px;
  margin-top: 3px;
  white-space: nowrap;
  color: #667387;
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}
.blocks {
  display: inline-grid;
  grid-template-columns: repeat(12, 6px);
  gap: 2px;
  align-items: center;
  height: 10px;
}
i {
  height: 8px;
  border-radius: 1px;
  background: #e3e8ef;
}
i.fast {
  background: #119477;
}
i.good {
  background: #52b993;
}
i.medium {
  background: #dfaa32;
}
i.slow {
  background: #e27c30;
}
i.fail {
  background: #d04a50;
}
i:hover {
  outline: 1px solid #25374b;
  outline-offset: 1px;
}
</style>

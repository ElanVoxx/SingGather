<script setup lang="ts">
import { computed } from "vue";
type Dict = Record<string, any>;
const props = defineProps<{
  panel: Dict;
  hw: Dict;
  nodes: Dict[];
  servers: Dict[];
  go: (page: string) => void;
}>();
const stats = computed(() => [
  ["服务器", props.servers.length, "servers"],
  [
    "在线服务器",
    props.servers.filter((a) => props.panel.states[a.id] !== "离线").length,
    "servers",
  ],
  [
    "直连 / 中转",
    props.nodes.filter((n) => (n.role === "relay" && !n.bound) || n.direct_url)
      .length,
    "nodes",
  ],
  [
    "落地节点",
    props.nodes.filter((n) => (n.role === "exit" || n.bound) && !n.direct_url)
      .length,
    "nodes",
  ],
]);
function pct(a: number, b: number) {
  return b ? Math.round((a * 100) / b) : 0;
}
const meters = computed(() => [
  ["CPU", props.hw.cpu || 0],
  ["内存", pct(props.hw.memory, props.hw.ram)],
  ["数据盘", pct(props.hw.used, props.hw.disk)],
  ["交换空间", pct(props.hw.swap_used, props.hw.swap)],
]);
// Rate samples are [rx, tx, unixSeconds]. Leave downtime as a gap, not a line.
const historyPaths = computed(() => {
  const points: number[][] = props.hw.history || [];
  const max = Math.max(1, ...points.map(([rx, tx]) => Math.max(rx, tx)));
  const end = points.at(-1)?.[2];
  const span = end == null ? 1 : Math.max(1, end - points[0][2]);
  return [0, 1].map((col) =>
    points
      .map((point, i) => {
        const x =
          end == null
            ? (100 * i) / Math.max(1, points.length - 1)
            : 100 - ((end - point[2]) * 100) / span;
        const cmd = !i || point[2] - points[i - 1][2] > 7 ? "M" : "L";
        return `${cmd}${x} ${95 - (90 * point[col]) / max}`;
      })
      .join(" "),
  );
});
</script>
<template>
  <div class="stats">
    <a
      v-for="v in stats"
      :key="v[0]"
      class="card"
      href="#"
      @click.prevent="go(String(v[2]))"
      ><small>{{ v[0] }}</small
      ><b>{{ v[1] }}</b></a
    >
  </div>
  <section>
    <div class="panelHead row">
      <h2>本机资源</h2>
      <small>已运行 {{ Math.floor((hw.uptime || 0) / 3600) }} 小时</small>
    </div>
    <div class="meters">
      <div class="meter" v-for="v in meters" :key="v[0]">
        <small>{{ v[0] }}</small
        ><b>{{ v[1] }}%</b>
        <div class="bar">
          <i :style="{ width: v[1] + '%', background: '#285ce7' }"></i>
        </div>
      </div>
    </div>
  </section>
  <div class="dashgrid">
    <section class="pad">
      <h2>网络速率</h2>
      <p class="netinfo">
        <span
          >↓ 接收
          {{ hw.rx == null ? "—" : (hw.rx / 1024).toFixed(1) + " KB/s" }}</span
        ><span
          >↑ 发送
          {{ hw.tx == null ? "—" : (hw.tx / 1024).toFixed(1) + " KB/s" }}</span
        >
      </p>
      <div v-if="(hw.history?.length || 0) < 2" class="sampling">
        正在采集网络速率，稍后自动显示曲线…
      </div>
      <svg
        v-else
        viewBox="0 0 100 100"
        width="100%"
        height="145"
        preserveAspectRatio="none"
      >
        <path
          v-for="y in [5, 35, 65, 95]"
          :key="y"
          :d="`M0 ${y}H100`"
          stroke="#e2e8f0"
          vector-effect="non-scaling-stroke"
        />
        <path
          v-for="i in [0, 1]"
          :key="i"
          :d="historyPaths[i]"
          :stroke="i ? '#13a17b' : '#245cf0'"
          fill="none"
          stroke-width="2"
          vector-effect="non-scaling-stroke"
        />
      </svg>
    </section>
    <section class="pad">
      <h2>主机信息</h2>
      <dl>
        <div
          v-for="(v, k) in {
            处理器: hw.model,
            架构: hw.arch,
            逻辑核心: hw.cores,
            系统内核: hw.system,
            负载: hw.load?.join(' / '),
          }"
          :key="k"
        >
          <dt>{{ k }}</dt>
          <dd>{{ v }}</dd>
        </div>
      </dl>
    </section>
  </div>
</template>

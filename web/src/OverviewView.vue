<script setup lang="ts">
import { computed } from "vue";
import LatencyBlocks from "./LatencyBlocks.vue";
type Dict = Record<string, any>;
const props = defineProps<{
  panel: Dict;
  hw: Dict;
  nodes: Dict[];
  servers: Dict[];
  go: (page: string, host?: string) => void;
  samples: (n: Dict) => number[][];
  delay: (n: Dict) => string;
  coreLabel: (id: string) => string;
}>();
const routes = computed(() => {
  const byId = new Map(props.nodes.map((n) => [n.id, n]));
  const groups = new Map<string, { node: Dict; exit: string }[]>();
  for (const n of props.nodes) {
    if (!n.target) continue;
    if (!groups.has(n.agent)) groups.set(n.agent, []);
    groups.get(n.agent)!.push({ node: n, exit: byId.get(n.target)?.name });
  }
  return props.servers.flatMap((a) =>
    (groups.get(a.id) || []).map((r) => ({ ...r, host: a.name })),
  );
});
function age(seconds?: number) {
  if (seconds == null) return "暂无心跳";
  if (seconds < 60) return `${seconds} 秒前`;
  if (seconds < 3600) return `${Math.floor(seconds / 60)} 分钟前`;
  if (seconds < 86400) return `${Math.floor(seconds / 3600)} 小时前`;
  return `${Math.floor(seconds / 86400)} 天前`;
}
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

  <div class="dashgrid monitors">
    <section>
      <div class="panelHead row">
        <h2>中转延迟</h2>
        <small>入口 → 落地 · 最近 12 次</small>
      </div>
      <div class="monitorList" v-if="routes.length">
        <button
          v-for="r in routes"
          :key="r.node.id"
          class="monitorRow"
          @click="go('nodes', r.node.agent)"
        >
          <span class="monitorName"
            ><strong>{{ r.host }} → {{ r.exit }}</strong
            ><small>{{ r.node.name }} · 入口端口 {{ r.node.port }}</small></span
          >
          <LatencyBlocks :samples="samples(r.node)" :status="delay(r.node)" />
        </button>
      </div>
      <p class="empty" v-else>暂无中转线路</p>
    </section>
    <section>
      <div class="panelHead row">
        <h2>服务器心跳</h2>
        <small>Agent 状态 · 上次上报</small>
      </div>
      <div class="monitorList" v-if="servers.length">
        <button
          class="monitorRow"
          v-for="a in servers"
          :key="a.id"
          @click="go('servers')"
        >
          <span class="monitorName"
            ><strong>{{ a.name }}</strong
            ><small
              >sing-box · {{ coreLabel(a.id)
              }}{{
                panel.states[a.id] === "应用失败" ? " · 应用失败" : ""
              }}</small
            ></span
          >
          <span class="pulse"
            ><span
              class="badge"
              :class="{
                gray: panel.seen[a.id] == null,
                down: panel.seen[a.id] != null && panel.states[a.id] === '离线',
              }"
              >●
              {{
                panel.seen[a.id] == null
                  ? "未上报"
                  : panel.states[a.id] === "离线"
                    ? "离线"
                    : "在线"
              }}</span
            ><small>{{ age(panel.seen[a.id]) }}</small></span
          >
        </button>
      </div>
      <p v-else class="empty">暂无服务器</p>
    </section>
  </div>
</template>
<style scoped>
.monitors {
  margin-top: 16px;
}
.monitorList {
  max-height: 320px;
  overflow: auto;
}
.monitorRow {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  width: 100%;
  background: white;
  color: inherit;
  padding: 12px 18px;
  text-align: left;
  font-weight: 400;
  border-radius: 0;
}
.monitorRow + .monitorRow {
  border-top: 1px solid var(--line);
}
.monitorRow:hover {
  filter: none;
  background: #f7f9fc;
}
.monitorName {
  display: grid;
  flex: 1 1 120px;
  min-width: 0;
  gap: 4px;
  overflow-wrap: anywhere;
}
.monitorName strong {
  font-weight: 550;
}
.pulse {
  display: grid;
  justify-items: end;
  gap: 4px;
  font-variant-numeric: tabular-nums;
}
.down {
  background: #fff0ef;
  color: #b93540;
}
</style>

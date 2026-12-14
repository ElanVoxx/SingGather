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
const overview = computed(() => {
  let direct = 0,
    exit = 0;
  for (const n of props.nodes) {
    if (n.target) continue;
    if (n.direct_url || (n.role === "relay" && !n.bound)) direct++;
    else exit++;
  }
  return {
    online: props.servers.filter(
      (a) =>
        props.panel.seen[a.id] != null && props.panel.states[a.id] !== "离线",
    ).length,
    direct,
    relay: routes.value.length,
    exit,
  };
});
function age(seconds?: number) {
  if (seconds == null) return "暂无心跳";
  if (seconds < 60) return `${seconds} 秒前`;
  if (seconds < 3600) return `${Math.floor(seconds / 60)} 分钟前`;
  if (seconds < 86400) return `${Math.floor(seconds / 3600)} 小时前`;
  return `${Math.floor(seconds / 86400)} 天前`;
}
function size(bytes: number) {
  if (!Number.isFinite(bytes)) return "—";
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let i = 0;
  while (bytes >= 1024 && i < units.length - 1) {
    bytes /= 1024;
    i++;
  }
  return `${Number(bytes.toFixed(1))} ${units[i]}`;
}
const uptime = computed(() => {
  const seconds = props.hw.uptime;
  if (seconds == null) return "—";
  const days = Math.floor(seconds / 86400);
  return (
    (days ? days + " 天 " : "") +
    Math.floor((seconds % 86400) / 3600) +
    " 小时 " +
    Math.floor((seconds % 3600) / 60) +
    " 分钟"
  );
});
const meters = computed(() => {
  const h = props.hw;
  const usage = (name: string, used: number, total: number) => ({
    name,
    value: total
      ? Math.min(100, Math.max(0, Math.round((100 * used) / total)))
      : null,
    info: total ? size(used) + " / " + size(total) : "未启用",
  });
  return [
    {
      name: "CPU",
      value: h.cpu ?? null,
      info: h.cores ? h.cores + " 核 · " + h.arch : "—",
    },
    usage("内存", h.memory, h.ram),
    usage("数据盘", h.used, h.disk),
    ...(h.swap ? [usage("交换空间", h.swap_used, h.swap)] : []),
  ];
});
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
  <div class="dashboard">
    <section class="stats">
      <div>
        <small>在线服务器</small
        ><b
          >{{ overview.online }} <em>/ {{ servers.length }}</em></b
        >
      </div>
      <div>
        <small>直连节点</small><b>{{ overview.direct }}</b>
      </div>
      <div>
        <small>中转线路</small><b>{{ overview.relay }}</b>
      </div>
      <div>
        <small>落地节点</small><b>{{ overview.exit }}</b>
      </div>
    </section>
    <div class="resources">
      <section class="pad">
        <div class="row">
          <h2>本机资源</h2>
          <small>已运行 {{ uptime }}</small>
        </div>
        <div class="meter" v-for="m in meters" :key="m.name">
          <div class="row">
            <span
              >{{ m.name }}
              <b>{{ m.value == null ? "—" : m.value + "%" }}</b></span
            ><small>{{ m.info }}</small>
          </div>
          <div class="track">
            <i :style="{ width: (m.value || 0) + '%' }" />
          </div>
        </div>
        <details>
          <summary>主机信息</summary>
          <small
            >{{ hw.model }} · {{ hw.system }} · 负载
            {{ hw.load?.join(" / ") || "—" }}</small
          >
        </details>
      </section>
      <section class="pad">
        <div class="row">
          <h2>网络速率</h2>
          <small>本机 · 近 3 分钟</small>
        </div>
        <div class="rates">
          <span>↓ 接收 {{ size(hw.rx) }}/s</span
          ><span>↑ 发送 {{ size(hw.tx) }}/s</span>
        </div>
        <div class="empty" v-if="(hw.history?.length || 0) < 2">
          等待网络采样…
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
              ><small
                >{{ r.node.name }} · 入口端口 {{ r.node.port }}</small
              ></span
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
                  down:
                    panel.seen[a.id] != null && panel.states[a.id] === '离线',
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
  </div>
</template>
<style scoped>
.dashboard,
.resources {
  display: grid;
  gap: 16px;
  grid-template-columns: minmax(0, 1fr);
  font-variant-numeric: tabular-nums;
}
.dashboard section {
  margin: 0;
  min-width: 0;
}
.stats {
  display: grid;
  grid-template-columns: repeat(4, 1fr);
  padding: 15px 0;
}
.stats div {
  padding: 0 20px;
  border-right: 1px solid var(--line);
}
.stats div:last-child {
  border: 0;
}
.stats b {
  display: block;
  font-weight: 600;
  font-size: 25px;
  margin-top: 3px;
  line-height: 1.25;
}
em {
  font: 400 14px system-ui;
  color: var(--sub);
}
.monitorList {
  max-height: 310px;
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
  min-height: 62px;
  padding: 6px 18px;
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
.resources {
  grid-template-columns: repeat(2, minmax(0, 1fr));
}
.meter {
  margin-top: 13px;
  font-size: 13px;
}
.meter b {
  margin-left: 5px;
  font-weight: 550;
}
.track {
  height: 5px;
  background: #ebeff6;
  margin-top: 6px;
  border-radius: 4px;
  overflow: hidden;
}
.track i {
  display: block;
  height: 100%;
  background: #366ae6;
}
details {
  margin-top: 14px;
  overflow-wrap: anywhere;
  color: var(--sub);
  font-size: 12px;
}
summary {
  cursor: pointer;
}
.rates {
  display: flex;
  flex-wrap: wrap;
  gap: 16px;
  font-size: 13px;
  margin: 16px 0 8px;
  color: #245cf0;
}
.rates span + span {
  color: #118564;
}
@media (max-width: 850px) {
  .resources {
    grid-template-columns: 1fr;
  }
  .stats div {
    padding: 0 10px;
  }
}
@media (max-width: 540px) {
  .stats {
    grid-template-columns: 1fr 1fr;
    row-gap: 16px;
  }
  .stats div {
    padding: 0 16px;
  }
  .stats div:nth-child(2) {
    border: 0;
  }
  .stats b {
    font-size: 22px;
  }
  .panelHead {
    padding: 10px 12px;
  }
  .panelHead h2 {
    font-size: 14px;
  }
  .monitorRow {
    padding: 10px 12px;
  }
}
</style>

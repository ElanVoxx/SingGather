<script setup lang="ts">
import { computed, ref } from "vue";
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
const onlyIssues = ref(false);
const overview = computed(() => {
  const byID = new Map(props.nodes.map((n) => [n.id, n]));
  const routes = new Map<
    string,
    { node: Dict; exit: string; status: string }[]
  >();
  let direct = 0,
    relay = 0,
    exit = 0;
  for (const n of props.nodes) {
    if (n.target) {
      relay++;
      if (!routes.has(n.agent)) routes.set(n.agent, []);
      routes
        .get(n.agent)!
        .push({
          node: n,
          exit: byID.get(n.target)?.name || "—",
          status: props.delay(n),
        });
    } else if (n.direct_url || (n.role === "relay" && !n.bound)) direct++;
    else exit++;
  }
  let online = 0,
    issues = 0;
  const hosts = props.servers.map((a) => {
    const state = props.panel.states[a.id];
    const seen = props.panel.seen[a.id];
    const connected = seen != null && state !== "离线";
    if (connected) online++;
    const lines = routes.get(a.id) || [];
    const issue =
      !connected ||
      state === "应用失败" ||
      props.panel.cores[a.id]?.state === "failed" ||
      lines.some((r) => ["连接失败", "数据过期"].includes(r.status));
    if (issue) issues++;
    return { id: a.id, name: a.name, lines, state, seen, connected, issue };
  });
  return { hosts, online, issues, direct, relay, exit };
});
const shown = computed(() =>
  onlyIssues.value
    ? overview.value.hosts.filter((h) => h.issue)
    : overview.value.hosts,
);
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
    <section>
      <div class="row panelHead">
        <h2>服务器与线路</h2>
        <div class="toggle">
          <button :aria-pressed="!onlyIssues" @click="onlyIssues = false">
            全部 {{ servers.length }}</button
          ><button
            :class="{ warn: overview.issues }"
            :aria-pressed="onlyIssues"
            @click="onlyIssues = true"
          >
            需关注 {{ overview.issues }}
          </button>
        </div>
      </div>
      <div class="fleet">
        <div class="host headings">
          <span>服务器 · 心跳</span><span>sing-box</span
          ><span>中转入口 → 落地</span><span>TCP 延迟 · 最近 12 次</span>
        </div>
        <div class="host" v-for="h in shown" :key="h.id">
          <button class="hostName" @click="go('servers')">
            <strong>{{ h.name }}</strong
            ><small
              ><i
                :class="h.connected ? 'up' : h.seen == null ? '' : 'down'"
              />{{ h.connected ? "在线" : h.seen == null ? "未上报" : "离线"
              }}<template v-if="h.seen != null">
                · {{ age(h.seen) }}</template
              ></small
            >
          </button>
          <div class="core">
            <span
              :class="{
                warn:
                  h.state === '应用失败' ||
                  panel.cores[h.id]?.state === 'failed',
              }"
              >{{ coreLabel(h.id) }}</span
            ><small v-if="h.connected">{{ h.state }}</small>
          </div>
          <div class="lines">
            <button
              v-for="r in h.lines"
              :key="r.node.id"
              @click="go('nodes', h.id)"
              :title="r.node.name + ' · ' + r.node.port + ' → ' + r.exit"
            >
              <span class="path"
                ><span>{{ r.node.name }}</span
                ><template v-if="!r.node.name.endsWith(' → ' + r.exit)"
                  ><em>→</em><span>{{ r.exit }}</span></template
                ></span
              ><LatencyBlocks :samples="samples(r.node)" :status="r.status" />
            </button>
            <button
              v-if="!h.lines.length"
              class="noRoute"
              @click="go('nodes', h.id)"
            >
              无中转线路
            </button>
          </div>
        </div>
        <p v-if="!shown.length" class="empty">
          {{
            onlyIssues
              ? "暂无需要关注的服务器"
              : "添加服务器或启用本机后，在这里查看心跳和中转延迟。"
          }}
        </p>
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
.toggle {
  background: #f1f3f7;
  display: flex;
  padding: 3px;
  border-radius: 6px;
  gap: 2px;
}
.dashboard button {
  background: none;
  color: inherit;
  font: inherit;
  text-align: left;
  padding: 0;
  min-width: 0;
}
.toggle button {
  padding: 4px 10px;
  font-size: 12px;
  color: #687181;
}
.toggle [aria-pressed="true"] {
  background: white;
  color: var(--main);
  box-shadow: 0 1px 3px #14265414;
}
.dashboard .warn {
  color: #ba443b;
}
.fleet {
  max-height: 410px;
  overflow: auto;
  font-size: 13px;
}
.host {
  display: grid;
  grid-template-columns: minmax(110px, 1fr) minmax(88px, 0.7fr) minmax(0, 2.6fr);
  align-items: center;
  padding: 0 18px;
  gap: 14px;
  min-height: 62px;
}
.host + .host {
  border-top: 1px solid #edf0f4;
}
.headings {
  position: sticky;
  top: 0;
  z-index: 1;
  background: #f8f9fb;
  color: #637084;
  min-height: 34px;
  font-size: 12px;
}
.headings span:nth-child(3),
.headings span:last-child {
  grid-column: 3;
  grid-row: 1;
}
.headings span:last-child {
  justify-self: end;
}
.hostName,
.core {
  display: grid;
  gap: 2px;
  overflow-wrap: anywhere;
}
.hostName strong {
  font-weight: 600;
}
.hostName i {
  display: inline-block;
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: #9da6b4;
  margin-right: 5px;
}
.hostName i.up {
  background: #159a79;
}
.hostName i.down {
  background: #d84c50;
}
.lines {
  min-width: 0;
}
.lines button {
  display: flex;
  gap: 10px;
  align-items: center;
  justify-content: space-between;
  width: 100%;
  min-height: 42px;
}
.lines button + button {
  border-top: 1px dashed var(--line);
}
.lines .noRoute {
  color: var(--sub);
  font-size: 12px;
}
.path {
  display: flex;
  min-width: 0;
  align-items: center;
  gap: 8px;
}
.path span {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.host button:hover {
  color: #285be0;
}
.resources {
  grid-template-columns: 1fr 1fr;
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
  .host {
    grid-template-columns: 1fr auto;
    gap: 6px;
    padding: 12px 14px;
  }
  .headings {
    display: none;
  }
  .core {
    text-align: right;
  }
  .lines {
    grid-column: 1/-1;
  }
  .lines button {
    min-height: 32px;
  }
  .lines .noRoute {
    display: none;
  }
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
  .lines button {
    flex-wrap: wrap;
    gap: 3px;
  }
  .path {
    max-width: 100%;
  }
  .panelHead {
    padding: 10px 12px;
  }
  .panelHead h2 {
    font-size: 14px;
  }
  .toggle button {
    padding: 4px 7px;
  }
}
</style>

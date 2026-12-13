<script setup lang="ts">
import { ref, computed, onMounted, onBeforeUnmount, nextTick } from "vue";
type Dict = Record<string, any>;
const origin = location.origin;
const pages: Record<string, string> = {
  overview: "概览",
  servers: "服务器",
  nodes: "节点",
  rules: "自定义规则集",
  logs: "面板日志",
  settings: "面板设置",
};
const strategy: Record<string, string> = {
  ipv4_only: "仅 IPv4",
  prefer_ipv4: "优先 IPv4",
  prefer_ipv6: "优先 IPv6",
  ipv6_only: "仅 IPv6",
};
const presets = [
  "ts4.tc.mm.bing.net",
  "ts1.tc.mm.bing.net",
  "icloud.cdn-apple.com",
  "www.tesla.com",
  "addons.mozilla.org",
];
const methods = [
  "2022-blake3-aes-128-gcm",
  "2022-blake3-aes-256-gcm",
  "2022-blake3-chacha20-poly1305",
];
const session = ref<Dict>({}),
  page = ref("overview"),
  tab = ref("url"),
  query = ref(""),
  logHost = ref(""),
  level = ref(""),
  error = ref(""),
  notice = ref(""),
  pwd = ref(""),
  busy = ref(false);
const panel = ref<Dict>({
    nodes: [],
    states: {},
    cores: {},
    addresses: {},
    seen: {},
    events: [],
    rules: [],
    prefs: {},
  }),
  hw = ref<Dict>({}),
  prefs = ref<Dict>({});
const modal = ref<HTMLDialogElement>(),
  title = ref(""),
  form = ref<Dict>({}),
  mode = ref(""),
  text = ref(""),
  cfg = ref<Dict>({}),
  selected = ref("target");
const all = computed<Dict[]>(() => panel.value.nodes || []),
  servers = computed(() => all.value.filter((n) => n.role === "agent")),
  nodes = computed(() => all.value.filter((n) => n.role !== "agent"));
const find = (id: string) => all.value.find((n) => n.id === id);
const visible = computed(() =>
  (page.value === "servers"
    ? servers.value
    : nodes.value.filter((n) => (n.agent || "url") === tab.value)
  ).filter((n) =>
    [n.name, n.note, n.ip, n.kind, n.port, find(n.target)?.name]
      .join(" ")
      .toLowerCase()
      .includes(query.value.toLowerCase()),
  ),
);
const exits = computed(() =>
  nodes.value
    .filter((n) => n.role === "exit" && n.agent !== form.value.agent)
    .sort((a, b) => Number(!a.agent) - Number(!b.agent)),
);
const logs = computed(() =>
  panel.value.events.filter(
    (e: Dict) =>
      (!logHost.value || e.server === logHost.value) &&
      (!level.value || e.level === level.value),
  ),
);
const stats = computed(() => [
  ["服务器", servers.value.length, "servers"],
  [
    "在线服务器",
    servers.value.filter((a) => panel.value.states[a.id] !== "离线").length,
    "servers",
  ],
  [
    "直连 / 中转",
    nodes.value.filter((n) => n.role === "relay").length,
    "nodes",
  ],
  ["落地节点", nodes.value.filter((n) => n.role === "exit").length, "nodes"],
]);
function pct(a: number, b: number) {
  return b ? Math.round((a * 100) / b) : 0;
}
const meters = computed(() => [
  ["CPU", hw.value.cpu || 0],
  ["内存", pct(hw.value.memory, hw.value.ram)],
  ["数据盘", pct(hw.value.used, hw.value.disk)],
  ["交换空间", pct(hw.value.swap_used, hw.value.swap)],
]);
const ip = (host: string, fam: number) =>
  panel.value.addresses[host]?.["ipv" + fam] || "";
const core = (id: string) => panel.value.cores[id] || {};
const count = (host: string) =>
  nodes.value.filter((n) => (n.agent || "url") === host).length;
const samples = (n: Dict): number[][] =>
  panel.value.latency?.[n.agent]?.[n.key] || [];
function delay(n: Dict) {
  const a = samples(n).at(-1);
  return panel.value.states[n.agent] === "离线"
    ? "离线"
    : !a
      ? "等待采样"
      : Date.now() / 1000 - a[0] > 720
        ? "数据过期"
        : a[1] < 0
          ? "连接失败"
          : a[1] + " ms";
}
function plot(series: number[][], col: number) {
  const vals = series.map((p) => p[col]);
  const maxV = Math.max(1, ...vals),
    minV = Math.min(...vals, 0);
  return vals
    .map(
      (v, i) =>
        `${(100 * i) / Math.max(1, vals.length - 1)},${95 - (90 * (v - minV)) / (maxV - minV)}`,
    )
    .join(" ");
}
function decodePage() {
  const u = new URL(location.href);
  const key = u.searchParams.get("page") || "overview";
  page.value = Object.hasOwn(pages, key) ? key : "overview";
  tab.value = u.hash.slice(1) || "url";
  logHost.value = u.searchParams.get("server") || "";
  query.value = "";
  level.value = "";
  modal.value?.close();
}
function go(key: string, host = "", server = "") {
  history.pushState(
    {},
    "",
    `/?page=${key}${server ? "&server=" + encodeURIComponent(server) : ""}${host ? "#" + host : ""}`,
  );
  decodePage();
  refresh(!panel.value.prefs.hours);
}
async function api(path: string, data?: Dict) {
  const body = new URLSearchParams();
  if (data) {
    body.set("csrf", session.value.csrf || "");
    for (const [k, v] of Object.entries(data)) {
      if (Array.isArray(v)) {
        for (const x of v) body.append(k, String(x));
      } else if (v === true) body.set(k, "on");
      else if (v !== false && v != null && typeof v !== "object")
        body.set(k, String(v));
    }
  }
  const r = await fetch("/api/" + path, data ? { method: "POST", body } : {});
  let d: Dict;
  try {
    d = await r.json();
  } catch {
    throw Error("请求失败，请检查面板连接");
  }
  if (r.status === 401) {
    modal.value?.close();
    session.value = await api("session");
  }
  if (!r.ok) throw Error(d.error || "请求失败");
  return d;
}
let sequence = 0,
  timer = 0,
  toastTimer = 0;
function toast(v: string) {
  notice.value = v;
  clearTimeout(toastTimer);
  toastTimer = window.setTimeout(() => (notice.value = ""), 3500);
}
async function refresh(full = false) {
  if (!session.value.admin || document.hidden) return;
  if (!full && !panel.value.prefs.hours) full = true;
  const seq = ++sequence;
  try {
    const d = await api(
      full ? "panel" : page.value === "logs" ? "logs" : "status",
    );
    if (seq !== sequence) return;
    Object.assign(panel.value, d);
    if (full) prefs.value = { ...d.prefs };
    if (page.value === "overview") hw.value = await api("hardware");
  } catch (e: any) {
    error.value = e.message;
  }
}
async function login() {
  try {
    session.value = await api("login", { password: pwd.value });
    pwd.value = "";
    error.value = "";
    await refresh(true);
  } catch (e: any) {
    error.value = e.message;
  }
}
async function logout() {
  await api("logout", {});
  location.replace("/");
}
function back() {
  decodePage();
  refresh(!panel.value.prefs.hours);
}
onMounted(async () => {
  decodePage();
  session.value = await api("session");
  await refresh(true);
  timer = window.setInterval(() => {
    if (
      !busy.value &&
      !modal.value?.open &&
      !["settings", "rules"].includes(page.value)
    )
      refresh();
  }, 5000);
  window.addEventListener("popstate", back);
});
onBeforeUnmount(() => {
  clearInterval(timer);
  window.removeEventListener("popstate", back);
});
async function open(kind: string, heading: string, values: Dict = {}) {
  mode.value = kind;
  title.value = heading;
  form.value = { ...values };
  error.value = "";
  await nextTick();
  modal.value?.showModal();
}
function close() {
  modal.value?.close();
  error.value = "";
  form.value = {};
  text.value = "";
  cfg.value = {};
}
async function copy(value: string) {
  try {
    await navigator.clipboard.writeText(value);
    toast("已复制");
  } catch {
    prompt("请手动复制", value);
  }
}
function show(heading: string, value: string) {
  text.value = value;
  open("text", heading);
}
async function send(data: Dict, path = "change") {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    const r = await api(path, data);
    close();
    await refresh(true);
    if (r.command) show("在目标 VPS 执行一次 · 10 分钟有效", r.command);
    else toast("已保存");
  } catch (e: any) {
    error.value = e.message;
  } finally {
    busy.value = false;
  }
}
function save() {
  const f = form.value;
  if (
    mode.value === "line" &&
    Number(f.family) !== (f.ip.includes(":") ? 6 : 4)
  ) {
    error.value = "请核对节点 IP 与监听地址族";
    return;
  }
  send(f, mode.value === "rule" ? "rulesets" : "change");
}
function remove(n: Dict) {
  if (
    confirm(
      `确认${n.id === "local" ? "停用" : "删除"}「${n.name}」？${n.role === "agent" && n.id !== "local" ? "请先在 VPS 卸载 Agent。" : ""}`,
    )
  )
    send({ op: "delete", id: n.id });
}
function control(n: Dict, cmd: string) {
  if (confirm(`确认操作「${n.name}」的 sing-box？`))
    send({ id: n.id, op: "control", cmd });
}
async function inspect(id: string) {
  try {
    cfg.value = await api("config/" + id);
    selected.value = cfg.value.current ? "current" : "target";
    open("config", "配置 · " + cfg.value.name);
  } catch (e: any) {
    error.value = e.message;
  }
}
async function check(n: Dict) {
  try {
    const r = await api("check-core", {});
    toast(`当前 ${core(n.id).version} · 官方稳定版 ${r.version}`);
  } catch (e: any) {
    error.value = e.message;
  }
}
function agent(n?: Dict) {
  open("agent", n ? "重新生成接入命令" : "添加服务器", {
    op: n ? "reissue" : "agent",
    id: n?.id,
    name: n?.name || "",
    panel: n?.panel || location.origin,
  });
}
function defaultName(id: string) {
  const base = find(id)?.name || "";
  const used = new Set(nodes.value.map((n) => n.name));
  if (!used.has(base)) return base;
  for (let i = 2; ; i++) {
    const suffix = ` · ${i}`;
    const candidate =
      Array.from(base)
        .slice(0, 60 - suffix.length)
        .join("") + suffix;
    if (!used.has(candidate)) return candidate;
  }
}
function switchServer() {
  const f = form.value;
  if (!f.manualName || !f.name) f.name = defaultName(f.agent);
  f.ip = ip(f.agent, f.family);
}
function line(n?: Dict, serverId = tab.value) {
  const a = n?.agent || serverId;
  open("line", n ? "编辑节点" : "新建节点", {
    op: n ? "edit" : "line",
    id: n?.id,
    name: n?.name ?? defaultName(a),
    agent: a,
    role: n?.dual ? "dual" : n?.role || "relay",
    kind: n?.kind || "vless",
    ip: n?.ip || ip(a, 4),
    family: n?.ip?.includes(":") ? 6 : 4,
    port: n?.port || 443,
    method: n?.method || methods[1],
    sni: n?.sni ?? "",
    note: n?.note || "",
  });
}
function protocol() {
  const f = form.value;
  if (f.id && f.role !== "relay" && f.kind === "shadowsocks") return;
  if (f.role !== "relay") f.kind = "shadowsocks";
  f.family =
    f.role === "dual" || (f.role === "relay" && f.kind === "shadowsocks")
      ? 6
      : 4;
  f.ip = ip(f.agent, f.family);
  f.method = f.role === "relay" ? methods[1] : methods[0];
}
function imported(n?: Dict) {
  open("url", n ? "编辑 URL 落地" : "导入 URL 落地", {
    id: n?.id,
    op: n ? "edit_url" : "url",
    name: n?.name || "",
    note: n?.note || "",
    url: "",
  });
}
function route(n: Dict, clone = false) {
  open("route", clone ? "新增中转 · 保留直连" : "设置出口", {
    id: n.id,
    op: "route",
    mode: clone ? "clone" : "replace",
    agent: n.agent,
    target: n.target || "",
    clone_ip: n.ip,
    clone_name: n.name + " · 中转",
    inherit: true,
  });
  fillExit(n);
}
function fillExit(original?: Dict) {
  const f = form.value,
    d = find(f.target);
  f.exit_host = original?.via?.server || d?.server;
  f.exit_port = original?.via?.server_port || d?.port;
  f.source = d?.agent
    ? original?.source || ip(f.agent, d.server.includes(":") ? 6 : 4)
    : "";
  if (f.mode === "clone" && d)
    f.clone_name = (find(f.id)?.name + " → " + d.name).slice(0, 60);
}
function rule(item?: Dict) {
  open("rule", item ? "编辑规则集" : "新增规则集", {
    slug: item?.name || "",
    revision: item?.revision || "",
    public: item?.public || false,
    domains: item?.domains.join("\n") || "",
  });
}
const tokens = computed(() =>
  Array.from(
    new Set<string>(
      (form.value.domains || "").split(/[\s,，]+/).filter(Boolean),
    ),
  ),
);
function eraseRule(item: Dict) {
  if (confirm("删除规则集并停止分享？"))
    send({ slug: item.name, revision: item.revision, delete: "1" }, "rulesets");
}
let dragged = "";
function drop(id: string, group: string) {
  const ids = (group === "servers" ? servers.value : visible.value).map(
    (n) => n.id,
  );
  const from = ids.indexOf(dragged),
    to = ids.indexOf(id);
  if (from < 0 || to < 0 || from === to) return;
  ids.splice(from, 1);
  ids.splice(to, 0, dragged);
  dragged = "";
  send({ group, id: ids }, "order");
}
</script>
<template>
  <section v-if="!session.admin" class="login">
    <div class="brand"><img src="/icon.svg" width="32" />SingGather</div>
    <p class="error" v-if="error">{{ error }}</p>
    <form @submit.prevent="login">
      <label
        >管理员密码<input
          type="password"
          v-model="pwd"
          required
          autocomplete="current-password" /></label
      ><button>登录控制台</button>
    </form>
  </section>
  <template v-else>
    <aside>
      <div class="brand"><img src="/icon.svg" width="30" />SingGather</div>
      <a
        v-for="(label, k) in pages"
        :key="k"
        :href="'/?page=' + k"
        :class="{ active: page === k }"
        @click.prevent="go(k)"
        >{{ label }}</a
      >
      <form @submit.prevent="logout">
        <button>退出登录</button><small>v1.0.1</small>
      </form>
    </aside>
    <main>
      <header>
        <div>
          <small>管理控制台　/　{{ pages[page] }}</small>
          <h1>{{ pages[page] }}</h1>
        </div>
        <div class="row">
          <template v-if="['overview', 'servers'].includes(page)"
            ><button class="soft" @click="refresh(true)">刷新</button
            ><button
              v-if="!find('local')"
              class="soft"
              @click="send({ op: 'local' })"
            >
              启用本机</button
            ><button @click="agent()">＋ 添加服务器</button></template
          ><button
            v-if="page === 'nodes'"
            @click="tab === 'url' ? imported() : line()"
          >
            ＋ {{ tab === "url" ? "导入 URL" : "新建节点" }}</button
          ><button v-if="page === 'rules'" @click="rule()">
            ＋ 新增规则集
          </button>
        </div>
      </header>
      <p v-if="error && !modal?.open" class="error">{{ error }}</p>
      <div v-if="notice" id="sortNotice">{{ notice }}</div>
      <template v-if="page === 'overview'"
        ><div class="stats">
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
              ↓ 接收 {{ Math.round((hw.rx || 0) / 1024) }} KB/s　↑ 发送
              {{ Math.round((hw.tx || 0) / 1024) }} KB/s
            </p>
            <svg
              viewBox="0 0 100 100"
              width="100%"
              height="145"
              preserveAspectRatio="none"
            >
              <polyline
                v-for="i in [0, 1]"
                :key="i"
                :points="plot(hw.history || [], i)"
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
        </div></template
      >
      <template v-if="['servers', 'nodes'].includes(page)">
        <nav class="tabs" v-if="page === 'nodes'">
          <button
            :class="{ active: tab === 'url' }"
            @click="go('nodes', 'url')"
          >
            URL 节点 <em>{{ count("url") }}</em></button
          ><button
            v-for="a in servers"
            :key="a.id"
            draggable="true"
            @dragstart="dragged = a.id"
            @dragover.prevent
            @drop.prevent="drop(a.id, 'servers')"
            :class="{ active: tab === a.id }"
            @click="go('nodes', a.id)"
          >
            ⠿ {{ a.name }} <em>{{ count(a.id) }}</em>
          </button>
        </nav>
        <section>
          <div class="pad row">
            <h2>
              {{ pages[page] }}　<small>{{ visible.length }} 条</small>
            </h2>
            <input class="search" placeholder="搜索" v-model="query" />
          </div>
          <div class="scroll">
            <table>
              <thead>
                <tr>
                  <th
                    v-for="col in page === 'servers'
                      ? [
                          '服务器',
                          '同步状态',
                          'sing-box',
                          '最近心跳',
                          '节点',
                          '操作',
                        ]
                      : ['节点', '角色', '协议', '地址', '出口', '操作']"
                    :key="col"
                  >
                    {{ col }}
                  </th>
                </tr>
              </thead>
              <tbody>
                <tr
                  v-for="n in visible"
                  :key="n.id"
                  draggable="true"
                  @dragstart="dragged = n.id"
                  @dragover.prevent
                  @drop.prevent="drop(n.id, page)"
                >
                  <td>
                    <div class="identity">
                      <span>⠿</span>
                      <div>
                        <b>{{ n.name }}</b
                        ><small>{{
                          page === "servers"
                            ? (core(n.id).runtime || "等待接入") +
                              " " +
                              (core(n.id).agent_version || "")
                            : n.note
                        }}</small>
                      </div>
                    </div>
                  </td>
                  <template v-if="page === 'servers'"
                    ><td>
                      <button class="badge" @click="go('logs', '', n.id)">
                        {{ panel.states[n.id] }}
                      </button>
                    </td>
                    <td class="coreOps">
                      <span class="badge">{{ core(n.id).state || "未知" }}</span
                      >{{ core(n.id).version }}
                      <div>
                        <button @click="check(n)">检测更新</button
                        ><button
                          @click="
                            control(
                              n,
                              core(n.id).state === 'paused'
                                ? 'resume'
                                : 'pause',
                            )
                          "
                        >
                          {{
                            core(n.id).state === "paused" ? "启动" : "暂停"
                          }}</button
                        ><button @click="control(n, 'restart')">重启</button>
                      </div>
                      <button
                        @click="
                          open('strategy', '出口解析', {
                            op: 'strategy',
                            id: n.id,
                            strategy: n.strategy || 'ipv4_only',
                          })
                        "
                      >
                        出口解析 · {{ strategy[n.strategy || "ipv4_only"] }}
                      </button>
                    </td>
                    <td>{{ panel.seen[n.id] ?? "—" }} 秒前</td>
                    <td>
                      <button class="link" @click="go('nodes', n.id)">
                        {{ count(n.id) }}
                      </button>
                    </td>
                    <td>
                      <button class="link" @click="line(undefined, n.id)">
                        新增节点
                      </button>
                      <button class="link" @click="inspect(n.id)">
                        查看配置</button
                      ><button
                        class="link"
                        @click="send({ id: n.id }, 'retry/' + n.id)"
                      >
                        重新下发</button
                      ><button
                        class="link"
                        @click="
                          open('rename', '修改名称', {
                            op: 'rename',
                            id: n.id,
                            name: n.name,
                          })
                        "
                      >
                        改名</button
                      ><button
                        class="link"
                        v-if="n.id !== 'local'"
                        @click="agent(n)"
                      >
                        接入命令</button
                      ><button class="danger" @click="remove(n)">
                        {{ n.id === "local" ? "停用" : "删除" }}
                      </button>
                    </td></template
                  >
                  <template v-else
                    ><td>
                      <span class="badge">{{
                        n.role === "exit"
                          ? n.dual
                            ? "落地（可直连）"
                            : "落地"
                          : n.target
                            ? "中转"
                            : "直连"
                      }}</span
                      ><small v-if="n.bound"> 已绑定 · 仅出口</small>
                    </td>
                    <td>
                      {{
                        n.kind === "shadowsocks"
                          ? "SS2022"
                          : n.kind === "vless"
                            ? "VLESS · REALITY"
                            : "SOCKS5"
                      }}
                    </td>
                    <td>
                      {{ n.ip.includes(":") ? "[" + n.ip + "]" : n.ip }}:{{
                        n.port
                      }}
                    </td>
                    <td>
                      {{
                        n.target
                          ? find(n.target)?.name
                          : n.role === "relay"
                            ? "本机直出"
                            : "—"
                      }}
                      <div v-if="n.target" class="latency">
                        TCP · {{ delay(n)
                        }}<svg
                          width="90"
                          height="20"
                          viewBox="0 0 100 100"
                          preserveAspectRatio="none"
                        >
                          <polyline
                            :points="plot(samples(n), 1)"
                            fill="none"
                            stroke="#169b85"
                            vector-effect="non-scaling-stroke"
                          />
                        </svg>
                      </div>
                    </td>
                    <td>
                      <template v-if="n.role === 'relay'"
                        ><button
                          class="link"
                          v-if="!n.target"
                          @click="route(n, true)"
                        >
                          新增中转</button
                        ><button class="link" @click="route(n)">
                          {{ n.target ? "调整出口" : "设置出口" }}
                        </button></template
                      ><button
                        class="link"
                        @click="n.agent ? line(n) : imported(n)"
                      >
                        编辑</button
                      ><button
                        class="link"
                        v-if="n.link"
                        @click="show(n.name, n.link)"
                      >
                        配置</button
                      ><button class="danger" @click="remove(n)">删除</button>
                    </td></template
                  >
                </tr>
              </tbody>
            </table>
          </div>
          <div class="empty" v-if="!visible.length">暂无记录</div>
        </section></template
      >
      <template v-if="page === 'logs'"
        ><section class="pad">
          <div class="logTools">
            <select v-model="logHost">
              <option value="">全部服务器</option>
              <option v-for="n in servers" :value="n.id">
                {{ n.name }}
              </option></select
            ><select v-model="level">
              <option value="">全部级别</option>
              <option value="error">错误</option>
              <option value="info">信息</option></select
            ><button
              v-if="logHost"
              @click="send({ id: logHost }, 'retry/' + logHost)"
            >
              重新下发</button
            ><button v-if="logHost" @click="inspect(logHost)">查看配置</button>
          </div>
          <table>
            <tbody>
              <tr v-for="e in logs">
                <td>{{ new Date(e.at * 1000).toLocaleString() }}</td>
                <td>{{ e.name }}</td>
                <td>{{ e.level }}</td>
                <td>{{ e.message }}</td>
              </tr>
            </tbody>
          </table>
        </section></template
      >
      <section class="pad" v-if="page === 'rules'">
        <h2>域名、IP 与 CIDR</h2>
        <div class="scroll">
          <table>
            <tbody>
              <tr v-for="r in panel.rules" :key="r.name">
                <td>{{ r.name }}</td>
                <td>{{ r.domains.length }} 条</td>
                <td>{{ r.public && prefs.sharing ? "公开" : "私有" }}</td>
                <td>
                  <template v-if="r.public && prefs.sharing"
                    ><a
                      class="link"
                      download
                      :href="'/share/' + r.name + '.srs'"
                      >下载</a
                    ><button
                      class="link"
                      @click="copy(origin + '/share/' + r.name + '.srs')"
                    >
                      复制链接
                    </button></template
                  ><button class="link" @click="rule(r)">编辑</button
                  ><button class="danger" @click="eraseRule(r)">删除</button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <p class="empty" v-if="!panel.rules.length">还没有规则集</p>
      </section>
      <section v-if="page === 'settings'" class="pad preferences">
        <form @submit.prevent="send(prefs, 'preferences')">
          <h2>登录与安全</h2>
          <label
            >登录有效期<select v-model="prefs.hours">
              <option v-for="v in [1, 4, 8, 24]" :value="v">
                {{ v }} 小时
              </option>
            </select></label
          ><label
            >每分钟登录尝试上限<select v-model="prefs.attempts">
              <option v-for="v in [5, 10, 20]" :value="v">{{ v }} 次</option>
            </select></label
          ><label class="check"
            ><input type="checkbox" v-model="prefs.secure" />仅 HTTPS
            Cookie（请先确认 HTTPS 正常）</label
          >
          <h2>Agent 心跳</h2>
          <select v-model="prefs.idle">
            <option v-for="v in [5, 15, 30, 45]" :value="v">{{ v }} 秒</option>
          </select>
          <h2>公开下载</h2>
          <label class="check"
            ><input type="checkbox" v-model="prefs.sharing" />允许下载已公开的
            SRS</label
          ><button>保存设置</button>
        </form>
      </section>
    </main>
    <dialog ref="modal" @cancel="close">
      <button class="close" @click="close">×</button>
      <h2>{{ title }}</h2>
      <p class="error" v-if="error">{{ error }}</p>
      <template v-if="mode === 'text'">
        <textarea readonly :value="text"></textarea
        ><button @click="copy(text)">复制</button></template
      >
      <template v-else-if="mode === 'config'"
        ><p>{{ cfg.reason }}</p>
        <div class="row">
          <button v-if="cfg.current" @click="selected = 'current'">
            上次确认</button
          ><button @click="selected = 'target'">面板目标</button>
        </div>
        <textarea
          rows="18"
          readonly
          :value="JSON.stringify(cfg[selected], null, 2)"
        ></textarea
        ><button @click="copy(JSON.stringify(cfg[selected], null, 2))">
          复制脱敏配置
        </button></template
      >
      <form v-else @submit.prevent="save">
        <label
          v-if="
            ['rename', 'url', 'line'].includes(mode) ||
            (mode === 'agent' && !form.id)
          "
          >名称<input
            v-model="form.name"
            @input="form.manualName = true"
            maxlength="60"
            :required="mode !== 'url'"
        /></label>
        <label v-if="mode === 'agent'"
          >面板地址<input type="url" required v-model="form.panel"
        /></label>
        <label v-if="mode === 'strategy'"
          >解析策略<select v-model="form.strategy">
            <option v-for="(v, k) in strategy" :value="k">{{ v }}</option>
          </select></label
        >
        <label v-if="mode === 'url'"
          >URL 落地<input
            v-model="form.url"
            :required="!form.id"
            placeholder="ss:// 或 socks5://，编辑留空则保留原配置"
        /></label>
        <template v-if="mode === 'line'"
          ><label
            >服务器<select
              v-model="form.agent"
              :disabled="!!form.id"
              @change="switchServer"
            >
              <option v-for="n in servers" :value="n.id">{{ n.name }}</option>
            </select></label
          >
          <div class="fields">
            <label
              >角色<select v-model="form.role" @change="protocol">
                <option
                  value="relay"
                  :disabled="form.id && form.role !== 'relay'"
                >
                  直连
                </option>
                <option
                  value="exit"
                  :disabled="form.id && form.role === 'relay'"
                >
                  落地
                </option>
                <option
                  value="dual"
                  :disabled="form.id && form.role === 'relay'"
                >
                  落地（可直连）
                </option>
              </select></label
            ><label
              >协议<select v-model="form.kind" @change="protocol">
                <option value="vless" v-if="form.role === 'relay'">
                  VLESS-REALITY
                </option>
                <option value="shadowsocks">SS2022</option>
              </select></label
            >
          </div>
          <select v-if="form.kind === 'shadowsocks'" v-model="form.method">
            <option v-for="m in methods">{{ m }}</option></select
          ><label
            >监听地址族<select
              v-model="form.family"
              @change="form.ip = ip(form.agent, form.family)"
            >
              <option
                :value="4"
                :disabled="form.role === 'relay' && form.kind === 'shadowsocks'"
              >
                IPv4 · 0.0.0.0
              </option>
              <option :value="6">IPv6 · ::</option>
            </select></label
          >
          <div class="row">
            节点 IP<button
              type="button"
              class="link"
              @click="form.ip = ip(form.agent, form.family)"
            >
              重新获取
            </button>
          </div>
          <input required v-model="form.ip" /><label
            >端口<input
              type="number"
              min="1"
              max="65535"
              required
              v-model="form.port" /></label
          ><template v-if="form.kind === 'vless'">
            <label for="sni">REALITY 握手域名</label>
            <div class="sniControls">
              <input
                id="sni"
                v-model.trim="form.sni"
                required
                autocomplete="off"
                placeholder="选择预置域名或手动输入"
              />
              <select
                aria-label="预置域名"
                :value="presets.includes(form.sni) ? form.sni : ''"
                @change="form.sni = ($event.target as HTMLSelectElement).value"
              >
                <option value="">预置域名</option>
                <option v-for="h in presets" :key="h" :value="h">
                  {{ h }}
                </option>
              </select>
            </div>
          </template>
          <details v-if="form.id">
            <summary>高级 · 修改密钥</summary>
            <label class="check"
              ><input
                type="checkbox"
                v-model="form.rotate"
              />重新生成全部凭证</label
            ><input
              v-if="form.kind === 'shadowsocks'"
              v-model="form.ss_key"
              type="password"
              placeholder="SS2022 密钥"
            /><template v-else
              ><input v-model="form.user_uuid" placeholder="UUID" /><input
                v-model="form.short_id"
                placeholder="Short ID" /><input
                type="password"
                v-model="form.private_key"
                placeholder="私钥"
            /></template></details
        ></template>
        <label v-if="mode === 'line' || mode === 'url'"
          >备注<input maxlength="200" v-model="form.note"
        /></label>
        <template v-if="mode === 'route'"
          ><template v-if="form.mode === 'clone'"
            ><label
              >新入口监听端口<input
                type="number"
                required
                min="1"
                max="65535"
                v-model="form.clone_port" /></label
            ><label
              >新节点名称<input
                required
                maxlength="60"
                v-model="form.clone_name" /></label
            ><label
              >新节点分享 IP<input required v-model="form.clone_ip" /></label
            ><label class="check"
              ><input
                type="checkbox"
                v-model="form.inherit"
              />复制原节点认证信息</label
            ></template
          ><label
            >落地节点<select
              v-model="form.target"
              :required="form.mode === 'clone'"
              @change="fillExit()"
            >
              <option value="">
                {{ form.mode === "clone" ? "请选择落地节点" : "本机直出" }}
              </option>
              <option v-for="x in exits" :value="x.id">
                {{ x.name }} · {{ find(x.agent)?.name || "URL" }}
              </option>
            </select></label
          ><template v-if="form.target"
            ><div class="fields">
              <label>落地地址<input required v-model="form.exit_host" /></label
              ><label
                >落地连接端口<input
                  type="number"
                  v-model="form.exit_port"
                  min="1"
                  max="65535"
                  required
              /></label>
            </div>
            <label v-if="find(form.target)?.agent"
              >入口实际出口 IP<input
                required
                v-model="form.source" /></label></template
        ></template>
        <template v-if="mode === 'rule'"
          ><label
            >规则集名称<input
              v-model="form.slug"
              :readonly="!!form.revision"
              required
              maxlength="48"
              placeholder="sample" /></label
          ><label
            >域名、IP 或 CIDR · 每行一条<textarea
              v-model="form.domains"
              required
              maxlength="10000"
            ></textarea>
          </label>
          <div id="rulePreview">
            <button
              v-for="v in tokens"
              type="button"
              class="soft"
              @click="form.domains = tokens.filter((x) => x !== v).join('\n')"
            >
              {{ v }} ×
            </button>
          </div>
          <label class="check"
            ><input type="checkbox" v-model="form.public" />公开下载 ·
            无需登录</label
          ><small v-if="form.public"
            >{{ origin }}/share/{{ form.slug }}.srs</small
          ></template
        >
        <button :disabled="busy">
          {{ mode === "rule" ? "编译并保存" : "保存" }}
        </button>
      </form>
    </dialog>
  </template>
</template>

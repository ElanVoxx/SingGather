<script setup lang="ts">
import { ref, computed, onMounted, onBeforeUnmount, nextTick } from "vue";
import OverviewView from "./OverviewView.vue";
import LogsView from "./LogsView.vue";
import RulesView from "./RulesView.vue";
import BackupPanel from "./BackupPanel.vue";
import LatencyBlocks from "./LatencyBlocks.vue";
import ExitPicker from "./ExitPicker.vue";
import DomainInput from "./DomainInput.vue";
import { vSort, vTabSort } from "./sort";
type Dict = Record<string, any>;
const origin = location.origin;
const locationPath = location.pathname;
function randomEntry() {
  prefs.value.entry = Array.from(
    crypto.getRandomValues(new Uint8Array(16)),
    (b) => b.toString(16).padStart(2, "0"),
  ).join("");
  settingsResult.value = undefined;
}
const entryURL = computed(
  () => origin + "/" + (prefs.value.entry ? prefs.value.entry + "/" : ""),
);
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
    enrollment: {},
    events: [],
    eventLimit: 300,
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
const byId = computed(() => new Map(all.value.map((n) => [n.id, n])));
const find = (id: string) => byId.value.get(id);
const tabRows = computed(() => {
  const ids = servers.value.map((n) => n.id as string);
  const layout = panel.value.prefs.tabs;
  ids.splice(layout?.url ?? 0, 0, "url");
  const rows: string[][] = [];
  let pos = 0;
  for (const count of layout?.rows ?? []) {
    rows.push(ids.slice(pos, pos + count));
    pos += count;
  }
  rows.push(ids.slice(pos));
  return rows;
});
const firstTab = () => tabRows.value.find((row) => row.length)?.[0] || "url";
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
// Mirror server tab order and the row order within each tab; URL exits always come last.
const exitGroups = computed(() => {
  const byServer = new Map<string, Dict[]>();
  for (const n of nodes.value) {
    if (
      (n.role !== "exit" && !n.allow_exit) ||
      n.direct_url ||
      n.agent === form.value.agent
    )
      continue;
    const host = n.agent || "url";
    if (!byServer.has(host)) byServer.set(host, []);
    byServer.get(host)!.push(n);
  }
  return [...servers.value, { id: "url", name: "URL 节点" }]
    .filter((a) => byServer.has(a.id))
    .map((a) => ({ id: a.id, name: a.name, items: byServer.get(a.id)! }));
});
const routeEntry = computed(() => find(form.value.id));
const routeExit = computed(() => find(form.value.target));
const usedPorts = computed(() =>
  nodes.value
    .filter((n) => n.agent === form.value.agent)
    .map((n) => Number(n.port))
    .sort((a, b) => a - b),
);
const portConflict = computed(
  () =>
    mode.value === "route" &&
    form.value.mode === "clone" &&
    usedPorts.value.includes(Number(form.value.clone_port)),
);
const logs = computed(() =>
  panel.value.events.filter(
    (e: Dict) =>
      (!logHost.value || e.server === logHost.value) &&
      (!level.value || e.level === level.value),
  ),
);
const ip = (host: string, fam: number) =>
  panel.value.addresses[host]?.["ipv" + fam] || "";
const enrollmentOpen = () => mode.value === "enroll" && modal.value?.open;
const enrollmentPhase = computed(() => {
  const t = panel.value.enrollment?.[form.value.id];
  return t && t.ref === form.value.ref ? t.phase : "invalid";
});
const offline = (id: string) =>
  !panel.value.states[id] || panel.value.states[id] === "离线";
const core = (id: string) => (offline(id) ? {} : panel.value.cores[id] || {});
function coreLabel(id: string) {
  if (offline(id)) return panel.value.seen[id] == null ? "未接入" : "未知";
  const labels: Record<string, string> = {
    running: "运行中",
    paused: "已暂停",
    starting: "启动中",
    failed: "启动失败",
  };
  return labels[core(id).state] || "未知";
}
const counts = computed(() => {
  const totals = new Map<string, number>();
  for (const n of nodes.value) {
    const id = n.agent || "url";
    totals.set(id, (totals.get(id) || 0) + 1);
  }
  return totals;
});
const count = (host: string) => counts.value.get(host) ?? 0;
const samples = (n: Dict): number[][] =>
  panel.value.latency?.[n.agent]?.[n.key] || [];
function delay(n: Dict) {
  if (core(n.agent).state === "paused") return "已暂停";
  if (core(n.agent).state === "failed") return "核心异常";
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
function decodePage() {
  settingsResult.value = undefined;
  const u = new URL(location.href);
  const key = u.searchParams.get("page") || "overview";
  page.value = Object.hasOwn(pages, key) ? key : "overview";
  tab.value = u.hash.slice(1) || firstTab();
  logHost.value = u.searchParams.get("server") || "";
  query.value = "";
  level.value = "";
  modal.value?.close();
}
function go(key: string, host = "", server = "") {
  history.pushState(
    {},
    "",
    `./?page=${key}${server ? "&server=" + encodeURIComponent(server) : ""}${host ? "#" + host : ""}`,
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
  const r = await fetch("./api/" + path, data ? { method: "POST", body } : {});
  let d: Dict;
  try {
    d = await r.json();
  } catch {
    throw Error("请求失败，请检查面板连接");
  }
  if (
    r.status === 401 ||
    (r.status === 403 && path !== "session" && d.error === "请刷新页面重新登录")
  ) {
    resetCopy();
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
  if (!session.value.admin || (!full && document.hidden)) return;
  if (!full && !panel.value.prefs.hours) full = true;
  const seq = ++sequence;
  try {
    let d = await api(
      full
        ? "panel"
        : page.value === "logs"
          ? "logs"
          : ["rules", "settings"].includes(page.value)
            ? "revision"
            : "status",
    );
    if (!full && d.revision !== panel.value.revision) {
      if (
        seq !== sequence ||
        busy.value ||
        (modal.value?.open && !enrollmentOpen())
      )
        return;
      d = await api("panel");
      full = true;
    }
    if (seq !== sequence || (!full && savingOrder)) return;
    const changedPrefs =
      full &&
      page.value === "settings" &&
      !!panel.value.prefs.hours &&
      JSON.stringify(prefs.value) !== JSON.stringify(panel.value.prefs);
    Object.assign(panel.value, d);
    if (full) {
      if (!changedPrefs) prefs.value = { ...d.prefs };
      if (
        page.value === "nodes" &&
        (!location.hash ||
          (tab.value !== "url" && find(tab.value)?.role !== "agent"))
      )
        tab.value = firstTab();
    }
    if (page.value === "overview") {
      const hardware = await api("hardware");
      if (seq === sequence) hw.value = hardware;
    }
  } catch (e: any) {
    if (seq === sequence) error.value = e.message;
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
  location.replace("./");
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
      (enrollmentOpen() || !document.querySelector("dialog[open],.sort-chosen"))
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
  resetCopy();
  mode.value = kind;
  title.value = heading;
  form.value = { ...values };
  error.value = "";
  await nextTick();
  modal.value?.showModal();
}
const confirmCopy = ref(false),
  confirmPwd = ref(""),
  copyMsg = ref("");
const jsonText = computed(() =>
  JSON.stringify(cfg.value[selected.value]?.config, null, 2),
);
function resetCopy() {
  confirmCopy.value = false;
  confirmPwd.value = "";
  copyMsg.value = "";
}
function selectConfig(view: string) {
  resetCopy();
  selected.value = view;
  error.value = "";
}
async function copyConfig(full = false) {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  copyMsg.value = "";
  try {
    if (!navigator.clipboard?.writeText)
      throw Error("请通过 HTTPS 访问并允许剪贴板写入");
    if (full) {
      const id = cfg.value.id,
        view = selected.value,
        rev = cfg.value[view].rev;
      const request = api("config/" + id, {
        view,
        rev,
        password: confirmPwd.value,
      });
      const content = request.then((data) => {
        if (
          cfg.value.id !== id ||
          selected.value !== view ||
          !modal.value?.open
        )
          throw Error("已取消复制");
        return JSON.stringify(data, null, 2);
      });
      if (typeof ClipboardItem !== "undefined" && navigator.clipboard.write) {
        const data = content.then(
          (value) => new Blob([value], { type: "text/plain" }),
        );
        await navigator.clipboard
          .write([new ClipboardItem({ "text/plain": data })])
          .catch(async (err) => {
            await content;
            throw err;
          });
      } else await navigator.clipboard.writeText(await content);
    } else {
      await navigator.clipboard.writeText(jsonText.value);
    }
    resetCopy();
    copyMsg.value = full
      ? "完整配置已复制，请注意剪贴板中的密钥。"
      : "已复制脱敏配置";
  } catch (e: any) {
    error.value =
      e.name === "NotAllowedError" ? "浏览器未允许写入剪贴板" : e.message;
  } finally {
    confirmPwd.value = "";
    busy.value = false;
  }
}
function close() {
  resetCopy();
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
const settingsResult = ref<{ ok: boolean; message: string }>();
async function saveSettings() {
  if (busy.value) return;
  const changingEntry = prefs.value.entry !== panel.value.prefs.entry;
  if (
    changingEntry &&
    !confirm(
      `新面板地址：${entryURL.value}\n请先保存新地址。所有登录会话将失效，确认更改？`,
    )
  )
    return;
  busy.value = true;
  error.value = "";
  settingsResult.value = undefined;
  try {
    const result = await api("preferences", prefs.value);
    if (!result.saved || !result.prefs) throw Error("未收到保存确认");
    if (changingEntry) {
      location.replace(entryURL.value);
      return;
    }
    panel.value.prefs = result.prefs;
    prefs.value = { ...result.prefs };
    settingsResult.value = { ok: true, message: "设置已保存" };
  } catch (e: any) {
    const message =
      "保存失败：" +
      (e instanceof TypeError ? "无法连接面板，请检查网络后重试" : e.message);
    if (session.value.admin) settingsResult.value = { ok: false, message };
    else error.value = message;
  } finally {
    busy.value = false;
  }
}
async function send(data: Dict, path = "change") {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    const r = await api(path, data);
    close();
    if (r.command) {
      panel.value.enrollment[r.server_id] = { ref: r.ref, phase: "issued" };
      text.value = r.command;
      await open("enroll", `接入命令 · ${r.server_name}`, {
        id: r.server_id,
        ref: r.ref,
      });
    } else toast("已保存");
    await refresh(true);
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
  if (mode.value === "agent" && f.id && !offline(f.id)) {
    if (
      !confirm(
        `「${f.name}」仍在线。新 Agent 首次心跳后将替换原绑定。添加另一台 VPS 请取消并使用「添加服务器」。确认替换？`,
      )
    )
      return;
    f.replace_online = true;
  }
  if (portConflict.value) return;
  if (mode.value === "line" && f.id) {
    const old = find(f.id);
    if (!old) {
      error.value = "节点已删除，请刷新";
      return;
    }
    const keys =
      f.kind === "vless"
        ? f.private_key || f.short_id || f.user_uuid
        : f.ss_key;
    if (
      (old.kind !== f.kind ||
        (f.kind === "shadowsocks" && old.method !== f.method) ||
        f.rotate ||
        keys) &&
      !confirm("修改协议、加密方式或认证信息可能使原链接失效，是否继续？")
    )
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
    resetCopy();
    cfg.value = { ...(await api("config/" + id)), id };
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
  f.manualIps = {};
  f.ip = ip(f.agent, f.family);
}
function line(n?: Dict, serverId = tab.value) {
  const a = n?.agent || serverId;
  open("line", n ? "编辑节点" : "新建节点", {
    op: n ? "edit" : "line",
    id: n?.id,
    name: n?.name ?? defaultName(a),
    agent: a,
    role: n?.role || "relay",
    allow_exit: !!n?.allow_exit,
    bound: !!n?.bound,
    target: n?.target || "",
    kind: n?.kind || "vless",
    ip: n?.ip || ip(a, 4),
    manualIps: n ? { [n.ip.includes(":") ? 6 : 4]: n.ip } : {},
    family: n?.ip?.includes(":") ? 6 : 4,
    port: n?.port || 443,
    method: n?.method || methods[1],
    sni: n?.sni ?? "",
    note: n?.note || "",
  });
}
function fillAddress(force = false) {
  const f = form.value;
  if (force) delete f.manualIps[f.family];
  f.ip = f.manualIps[f.family] ?? ip(f.agent, f.family);
}
function rememberAddress(event: Event) {
  const f = form.value;
  const v = (event.target as HTMLInputElement).value.trim();
  if (v) f.manualIps[f.family] = v;
  else delete f.manualIps[f.family];
}
function protocol() {
  const f = form.value;
  if (f.role !== "relay" || f.kind !== "shadowsocks") f.allow_exit = false;
  if (f.role !== "relay") f.kind = "shadowsocks";
  f.family = f.role === "relay" && f.kind === "shadowsocks" ? 6 : 4;
  fillAddress();
  f.method = f.role === "relay" ? methods[1] : methods[0];
}
function imported(n?: Dict) {
  open("url", n ? "编辑 URL 节点" : "导入 URL 节点", {
    id: n?.id,
    op: n ? "edit_url" : "url",
    name: n?.name || "",
    note: n?.note || "",
    url: "",
    direct_url: n?.direct_url ?? false,
    bound: !!n?.bound,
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
  if (f.mode === "clone" && d && !f.customCloneName)
    f.clone_name = (find(f.id)?.name + " → " + d.name).slice(0, 60);
}
function rule(item?: Dict) {
  open("rule", item ? "编辑规则集" : "新增规则集", {
    slug: item?.name || "",
    revision: item?.revision || "",
    public: item?.public ?? true,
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
let savingOrder = false;
async function reorder(ids: string[], group: string, rows?: string[][]) {
  if (savingOrder || busy.value) return;
  const old = panel.value.nodes as Dict[];
  const indexed = new Map(old.map((n) => [n.id, n]));
  const set = new Set(ids);
  let i = 0;
  if (set.size !== ids.length || !ids.every((id) => indexed.has(id))) return;
  const oldLayout = panel.value.prefs.tabs;
  if (rows) {
    const tabs = {
      url: rows.flat().indexOf("url"),
      rows: rows.slice(0, -1).map((row) => row.length),
    };
    panel.value.prefs.tabs = tabs;
    prefs.value.tabs = tabs;
    if (!location.hash)
      history.replaceState(
        {},
        "",
        location.pathname + location.search + "#" + tab.value,
      );
  }
  sequence++;
  savingOrder = true;
  busy.value = true;
  panel.value.nodes = old.map((n) =>
    set.has(n.id) ? indexed.get(ids[i++]) : n,
  );
  try {
    await api(
      "order",
      rows ? { group, rows: JSON.stringify(rows) } : { group, id: ids },
    );
  } catch (e: any) {
    panel.value.nodes = old;
    if (rows) {
      panel.value.prefs.tabs = oldLayout;
      prefs.value.tabs = oldLayout;
    }
    error.value = e.message;
  } finally {
    savingOrder = false;
    busy.value = false;
  }
}
function saveTabs(rows: string[][]) {
  return reorder(
    rows.flat().filter((id) => id !== "url"),
    "tabs",
    rows,
  );
}

function addRow() {
  saveTabs([...tabRows.value, []]);
}
function mergeRow(index: number) {
  const rows = tabRows.value.map((r) => [...r]);
  rows[index - 1].push(...rows[index]);
  rows.splice(index, 1);
  saveTabs(rows);
}
function sortRows(ids: string[]) {
  reorder(ids, page.value);
}
</script>
<template>
  <section v-if="!session.admin" class="login">
    <div class="brand">
      <img :src="locationPath + 'icon.svg'" width="32" />SingGather
    </div>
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
      <div class="brand">
        <img :src="locationPath + 'icon.svg'" width="30" />SingGather
      </div>
      <a
        v-for="(label, k) in pages"
        :key="k"
        :href="locationPath + '?page=' + k"
        :class="{ active: page === k }"
        @click.prevent="go(k)"
        >{{ label }}</a
      >
      <form @submit.prevent="logout">
        <button>退出登录</button><small>v{{ session.version }}</small>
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
      <OverviewView
        v-if="page === 'overview'"
        :panel="panel"
        :hw="hw"
        :nodes="nodes"
        :servers="servers"
        :samples="samples"
        :delay="delay"
        :core-label="coreLabel"
        :go="go"
      />
      <template v-if="['servers', 'nodes'].includes(page)">
        <div v-if="page === 'nodes'" class="tabRows">
          <div class="tabLine" v-for="(row, index) in tabRows" :key="index">
            <nav
              class="tabs"
              v-tab-sort="saveTabs"
              :aria-label="`节点分组第 ${index + 1} 行`"
              :class="{ emptyRow: !row.length }"
            >
              <button
                v-for="id in row"
                :key="id"
                :data-sort-id="id"
                :class="{ active: tab === id }"
                @click="go('nodes', id)"
              >
                <span
                  class="grip"
                  title="拖动排序或移到其他行"
                  @click.stop
                ></span
                >{{ id === "url" ? "URL 节点" : find(id)?.name
                }}<em>{{ count(id) }}</em>
              </button>
            </nav>
            <button
              v-if="index === 0"
              class="rowAction"
              title="添加一行"
              aria-label="添加一行"
              :disabled="
                busy || tabRows.length >= 64 || tabRows.some((r) => !r.length)
              "
              @click="addRow"
            >
              ＋
            </button>
            <button
              v-else
              class="rowAction"
              title="合并到上一行"
              aria-label="合并到上一行"
              :disabled="busy"
              @click="mergeRow(index)"
            >
              −
            </button>
          </div>
        </div>
        <section>
          <div class="pad row">
            <h2>
              {{ pages[page] }}　<small>{{ visible.length }} 条</small>
            </h2>
            <input class="search" placeholder="搜索" v-model="query" />
          </div>
          <div class="scroll">
            <table :class="{ serverTable: page === 'servers' }">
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
              <tbody v-sort="sortRows" :key="page + tab">
                <tr v-for="n in visible" :key="n.id" :data-sort-id="n.id">
                  <td>
                    <div class="identity">
                      <span class="grip" title="拖动排序"></span>
                      <div>
                        <b>{{ n.name }}</b
                        ><small>{{
                          page === "servers"
                            ? (core(n.id).runtime ||
                                (panel.enrollment?.[n.id]?.phase === "waiting"
                                  ? "已兑换，待心跳"
                                  : panel.seen[n.id] != null
                                    ? "心跳超时"
                                    : "等待接入")) +
                              " " +
                              (core(n.id).agent_version || "")
                            : n.note
                        }}</small>
                      </div>
                    </div>
                  </td>
                  <template v-if="page === 'servers'"
                    ><td>
                      <button
                        class="badge"
                        :class="{
                          gray: offline(n.id),
                          failed: panel.states[n.id] === '应用失败',
                        }"
                        @click="go('logs', '', n.id)"
                      >
                        {{ panel.states[n.id] }}
                      </button>
                    </td>
                    <td class="coreOps">
                      <span
                        class="badge"
                        :class="{
                          gray: offline(n.id),
                          warn: core(n.id).state === 'paused',
                          failed: core(n.id).state === 'failed',
                        }"
                        >{{ coreLabel(n.id) }}</span
                      >{{ core(n.id).version }}
                      <div>
                        <button @click="check(n)">检测更新</button
                        ><button
                          :disabled="offline(n.id)"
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
                        ><button
                          :disabled="offline(n.id)"
                          @click="control(n, 'restart')"
                        >
                          重启
                        </button>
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
                    <td>
                      {{
                        panel.seen[n.id] == null
                          ? "—"
                          : panel.seen[n.id] + " 秒前"
                      }}
                    </td>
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
                        :disabled="n.id === 'local'"
                        :title="
                          n.id === 'local'
                            ? '内置 Agent 无需接入命令'
                            : undefined
                        "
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
                        n.direct_url
                          ? "直连 URL"
                          : n.role === "exit" || n.bound
                            ? "落地"
                            : n.target
                              ? "中转"
                              : "直连"
                      }}</span
                      ><small v-if="n.bound"> 已绑定 · 仅出口</small
                      ><small v-else-if="n.allow_exit"> 可作出口</small>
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
                          : n.role === "relay" && !n.bound
                            ? "本机直出"
                            : "—"
                      }}
                      <LatencyBlocks
                        v-if="n.target"
                        :samples="samples(n)"
                        :status="delay(n)"
                      />
                    </td>
                    <td>
                      <template v-if="n.role === 'relay' && !n.bound"
                        ><button
                          class="link"
                          v-if="
                            !n.target && (!n.allow_exit || n.ip.includes(':'))
                          "
                          @click="route(n, true)"
                        >
                          新增中转</button
                        ><button
                          v-if="!n.allow_exit"
                          class="link"
                          @click="route(n)"
                        >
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
      <LogsView
        v-if="page === 'logs'"
        v-model:host="logHost"
        v-model:level="level"
        :panel="panel"
        :servers="servers"
        :logs="logs"
        :inspect="inspect"
        @retry="send({ id: logHost }, 'retry/' + logHost)"
      />
      <RulesView
        v-if="page === 'rules'"
        :panel="panel"
        :copy="copy"
        :rule="rule"
        :eraseRule="eraseRule"
      />
      <section v-if="page === 'settings'" class="pad preferences">
        <form
          @submit.prevent="saveSettings"
          @input="settingsResult = undefined"
          @change="settingsResult = undefined"
        >
          <fieldset class="settingsFields" :disabled="busy">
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
            <h2>安全入口</h2>
            <label for="entryKey">入口密钥</label>
            <div class="entryEdit">
              <input
                id="entryKey"
                v-model.trim="prefs.entry"
                placeholder="留空关闭安全入口"
                autocomplete="off"
                spellcheck="false"
                pattern="[A-Za-z0-9_\-]+"
                title="仅允许英文字母、数字、短横线和下划线"
              /><button type="button" class="soft" @click="randomEntry">
                随机生成
              </button>
            </div>
            <div class="entryEdit">
              <small>{{ entryURL }}</small
              ><button type="button" class="link" @click="copy(entryURL)">
                复制地址
              </button>
            </div>
            <small
              >只填路径名，不带斜杠。留空恢复根地址。修改后需重新登录，入口不能替代密码。</small
            >
            <h2>远程 Agent 空闲心跳</h2>
            <small
              >登录或操作后约 2 分钟内按 5 秒上报，空闲时使用下方间隔。</small
            >
            <select v-model="prefs.idle">
              <option v-for="v in [5, 15, 30, 45]" :value="v">
                {{ v }} 秒
              </option>
            </select>
            <h2>公开下载</h2>
            <label class="check"
              ><input type="checkbox" v-model="prefs.sharing" />允许下载已公开的
              SRS</label
            >
            <div class="settingsSave">
              <button :disabled="busy">
                {{ busy ? "保存中…" : "保存设置" }}</button
              ><span
                v-if="settingsResult"
                :role="settingsResult.ok ? 'status' : 'alert'"
                :class="settingsResult.ok ? 'saved' : 'notSaved'"
                >{{ settingsResult.message }}</span
              >
            </div>
          </fieldset>
        </form>
      </section>
      <BackupPanel v-if="page === 'settings'" :csrf="session.csrf" />
    </main>
    <dialog
      ref="modal"
      :id="mode === 'config' ? 'configBox' : undefined"
      @cancel="close"
    >
      <button class="close" @click="close">×</button>
      <h2>{{ title }}</h2>
      <p class="error" v-if="error">{{ error }}</p>
      <template v-if="mode === 'enroll'">
        <small>服务器 ID：{{ form.id }} · 接入编号：{{ form.ref }}</small>
        <p role="status" class="notice" v-if="enrollmentPhase === 'issued'">
          等待执行 · 命令 10 分钟有效，仅可兑换一次。请核对目标 VPS。
        </p>
        <p
          role="status"
          class="notice"
          v-else-if="enrollmentPhase === 'waiting'"
        >
          已兑换，等待新 Agent 首次心跳。若长时间未上报，请检查 sg-agent 服务和
          WSS 连接。
        </p>
        <p
          role="status"
          class="notice"
          v-else-if="enrollmentPhase === 'connected'"
        >
          已收到新 Agent 心跳 · {{ panel.states[form.id] }}
        </p>
        <p role="status" class="notice" v-else>
          命令已过期或被替换，请查看服务器状态。
        </p>
        <template v-if="enrollmentPhase === 'issued'">
          <textarea readonly :value="text" rows="6"></textarea
          ><button @click="copy(text)">复制接入命令</button></template
        >
        <button v-else @click="close">关闭</button>
      </template>
      <template v-else-if="mode === 'text'">
        <textarea readonly :value="text"></textarea
        ><button @click="copy(text)">复制</button></template
      >
      <template v-else-if="mode === 'config'">
        <div class="cfgBar">
          <div class="cfgGroup">
            <button
              :disabled="!cfg.current || busy"
              :class="{ chosen: selected === 'current' }"
              @click="selectConfig('current')"
            >
              上次确认</button
            ><button
              :disabled="busy"
              :class="{ chosen: selected === 'target' }"
              @click="selectConfig('target')"
            >
              面板目标
            </button>
          </div>
          <div class="cfgGroup">
            <button :disabled="busy" @click="copyConfig()">复制脱敏配置</button
            ><button
              :disabled="busy"
              class="primary"
              @click="
                confirmCopy = !confirmCopy;
                confirmPwd = '';
                copyMsg = '';
              "
            >
              复制完整配置
            </button>
          </div>
        </div>
        <div class="cfgMeta">
          <span
            >{{ cfg.state || "未上报" }} ·
            {{ cfg[selected]?.rev.slice(0, 10) }}</span
          ><span>预览已脱敏</span>
        </div>
        <small>{{ cfg.reason }}</small>
        <form
          v-if="confirmCopy"
          class="copyConfirm"
          @submit.prevent="copyConfig(true)"
        >
          <small>完整配置含私钥和密码，请勿公开分享。</small>
          <div>
            <input
              type="password"
              v-model="confirmPwd"
              required
              autocomplete="current-password"
              aria-label="管理员密码"
              placeholder="输入管理员密码确认"
            /><button :disabled="busy">确认复制</button>
          </div>
        </form>
        <p role="status" v-if="copyMsg" class="cfgMsg">{{ copyMsg }}</p>
        <pre id="configJSON">{{ jsonText }}</pre>
      </template>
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
        <p class="notice" v-if="mode === 'agent' && form.id">
          重装后在新系统执行命令，将同步「{{ form.name }}」的
          {{ count(form.id) }} 个原有节点。新 Agent 首次心跳后旧凭证失效。若公网
          IP 变化，请核对分享地址和中转设置。
        </p>
        <label v-if="mode === 'agent'"
          >面板地址<input type="url" required v-model="form.panel"
        /></label>
        <label v-if="mode === 'strategy'"
          >解析策略<select v-model="form.strategy">
            <option v-for="(v, k) in strategy" :value="k">{{ v }}</option>
          </select></label
        >
        <label v-if="mode === 'url'"
          >节点链接<input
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
              </select></label
            ><label
              >协议<select
                v-model="form.kind"
                :disabled="form.bound"
                @change="protocol"
              >
                <option value="vless" v-if="form.role === 'relay'">
                  VLESS-REALITY
                </option>
                <option value="shadowsocks">SS2022</option>
              </select></label
            >
          </div>
          <select v-if="form.kind === 'shadowsocks'" v-model="form.method">
            <option v-for="m in methods">{{ m }}</option></select
          ><template
            v-if="
              form.role === 'relay' &&
              form.kind === 'shadowsocks' &&
              !form.target
            "
          >
            <label class="check"
              ><input
                type="checkbox"
                v-model="form.allow_exit"
                :disabled="form.bound"
              />允许作为中转出口</label
            >
            <small v-if="form.bound"
              >已作为出口，暂停直连。解除全部绑定后可取消勾选。</small
            >
            <small v-else-if="form.allow_exit"
              >其他服务器可选此节点作为落地。绑定期间暂停直连，全部解绑后恢复。</small
            > </template
          ><label
            >监听地址族<select
              v-model="form.family"
              :disabled="form.bound"
              @change="fillAddress()"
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
              @click="fillAddress(true)"
            >
              重新获取
            </button>
          </div>
          <input
            required
            v-model.trim="form.ip"
            @input="rememberAddress" /><label
            >端口<input
              type="number"
              min="1"
              max="65535"
              required
              v-model="form.port" /></label
          ><template v-if="form.kind === 'vless'">
            <label for="sni">REALITY 握手域名</label>
            <DomainInput v-model="form.sni" :items="presets" />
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
        <template v-if="mode === 'url'">
          <label class="check"
            ><input
              v-model="form.direct_url"
              type="checkbox"
              :disabled="form.bound"
            />可直连 URL 节点</label
          >
          <small>{{
            form.bound
              ? "已作为出口使用，请先解除绑定。"
              : "勾选后可查看和复制配置，不再出现在中转出口列表中。"
          }}</small>
        </template>
        <template v-if="mode === 'route'"
          ><div class="routePlan" aria-live="polite">
            <div v-if="form.mode === 'clone'">
              <small>保留直连</small
              ><span
                >{{ routeEntry?.name }} :{{ routeEntry?.port }} → 本机直出</span
              >
            </div>
            <div>
              <small>{{
                form.mode === "clone" ? "新增中转" : "当前选择"
              }}</small
              ><span
                >{{ find(form.agent)?.name }} :{{
                  form.mode === "clone"
                    ? form.clone_port || "新端口"
                    : routeEntry?.port
                }}
                →
                {{
                  routeExit?.name ||
                  (form.mode === "clone" ? "待选落地" : "本机直出")
                }}</span
              >
            </div>
          </div>
          <template v-if="form.mode === 'clone'"
            ><div class="usedPorts">
              <small>{{ find(form.agent)?.name }} · sing-box 已配置端口</small
              ><span
                v-for="port in usedPorts"
                :key="port"
                :class="{ taken: port === Number(form.clone_port) }"
                >{{ port }}</span
              >
            </div>
            <div class="fields">
              <label
                >新入口监听端口<input
                  :aria-invalid="portConflict"
                  type="number"
                  required
                  min="1"
                  max="65535"
                  v-model="form.clone_port"
              /></label>
              <label
                >新节点名称<input
                  required
                  maxlength="60"
                  v-model="form.clone_name"
                  @input="form.customCloneName = true"
              /></label>
            </div>
            <small class="error" v-if="portConflict" role="alert"
              >端口
              {{ form.clone_port }}
              已被该服务器的节点使用，请换一个端口。</small
            > </template
          ><ExitPicker
            :groups="exitGroups"
            :clone="form.mode === 'clone'"
            :model-value="form.target"
            @update:model-value="
              form.target = $event;
              fillExit();
            " />
          <template v-if="form.mode === 'clone'"
            ><label
              >新节点分享 IP<input required v-model="form.clone_ip" /></label
            ><label class="check"
              ><input
                type="checkbox"
                v-model="form.inherit"
              />复制原节点认证信息</label
            ></template
          >
          <p class="notice" v-if="!exitGroups.length">
            暂无可用落地。请在其他服务器创建落地节点，或导入非直连 URL。
          </p>
          <small v-else-if="routeExit?.allow_exit && !routeExit.bound"
            >绑定后，该落地将暂停直连，解除全部绑定后恢复。</small
          >
          <template v-if="form.target"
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
              placeholder="example.org&#10;192.0.2.8&#10;198.51.100.0/24&#10;2001:db8::/48"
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
        <button
          :disabled="
            busy ||
            portConflict ||
            (mode === 'route' && form.mode === 'clone' && !form.target)
          "
        >
          {{
            mode === "rule"
              ? "编译并保存"
              : mode === "route" && form.mode === "clone"
                ? "创建中转并保留直连"
                : mode === "agent" && form.id
                  ? "生成接入命令"
                  : "保存"
          }}
        </button>
      </form>
    </dialog>
  </template>
</template>

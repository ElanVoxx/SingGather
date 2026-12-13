const byId = id => document.getElementById(id);
let selected = '',
  ips = JSON.parse(byId('ipData').textContent),
  pending;
const lineFields = () => byId('lineForm')?.elements;

function setupLine(host, editing) {
  const form = byId('lineForm');
  form.reset();
  byId('legacyExit').hidden = true;
  byId('keyEdit').hidden = !editing;
  byId('keyEdit').open = false;
  const f = lineFields();
  f.op.value = editing ? 'edit' : 'line';
  f.id.value = '';
  byId('lineTitle').textContent = editing ? '编辑节点' : '新建节点';
  byId('editHint').hidden = !editing;
  for (const select of [f.agent, f.role])
    for (const o of select.options) o.disabled = false;
  f.role.value = 'relay';
  if (host && host !== 'url') f.agent.value = host;
  form.action = '/?page=nodes#' + f.agent.value;
  return f;
}

function showBox(id, host) {
  if (id === 'lineBox' && lineFields()) {
    setupLine(host || selected, false);
    setProtocols('vless');
    updateLine();
  } else if (id === 'urlBox') {
    const form = byId('urlForm');
    form.reset();
    form.elements.url.required = true;
    form.elements.url.placeholder = 'ss://、socks:// 或 socks5://';
    form.elements.op.value = 'url';
    form.elements.id.value = '';
    byId('urlTitle').textContent = '导入 URL 节点';
  }
  byId(id).showModal()
}

function editNode(btn) {
  const row = btn.closest('tr'),
    {
      host,
      sort
    } = row.dataset,
    d = btn.dataset,
    share = d;
  if (host === 'url') {
    showBox('urlBox');
    byId('urlTitle').textContent = '编辑 URL 节点';
    const f = byId('urlForm').elements;
    f.op.value = 'edit_url';
    f.id.value = sort;
    f.namedItem('name').value = share.name;
    f.url.value = '';
    f.note.value = d.note;
    f.url.required = false;
    f.url.placeholder = '留空保留原链接，仅在替换时粘贴新链接';
    return;
  }
  const f = setupLine(host, true);
  f.id.value = sort;
  f.namedItem('name').value = share.name;
  f.note.value = d.note;
  f.role.value = d.dual === '1' ? 'dual' : d.role;
  setProtocols(d.type);
  if (d.method) f.method.value = d.method;
  f.port.value = d.port;
  f.sni.value = d.sni;
  for (const o of f.agent.options) o.disabled = !o.selected;
  for (const o of f.role.options) o.disabled = (o.value === 'relay') !== (d.role === 'relay');
  updateLine(false);
  f.family.value = d.ip.includes(':') ? '6' : '4';
  f.ip.value = d.ip;
  f.ip.dataset.manual = '1';
  validateIP();
  byId('ipHint').textContent = '当前节点地址，可手动修改。';
  byId('legacyExit').hidden = !(d.role === 'exit' && d.type === 'vless');
  byId('lineBox').showModal();
}
async function checkCore(btn) {
  const box = btn.closest('[data-core]'),
    version = box.querySelector('small').textContent;
  const result = byId('versionResult'),
    guide = byId('versionGuide');
  guide.textContent = '在' + (box.dataset.core === 'local' ? '面板主机选择「1 面板」' : '这台远程 VPS 选择「2 Agent」') +
    ' →「5 仅更新 sing-box」。';
  result.textContent = '正在查询官方稳定版…';
  showBox('versionBox');
  try {
    const r = await fetch('/api/check-core', {
      method: 'POST',
      body: new URLSearchParams({
        csrf: document.querySelector('[name=csrf]').value
      })
    });
    if (!r.ok) throw Error();
    const latest = (await r.json()).version;
    const current = version.replace(/^v/, '');
    const cmp = current.split('.').map((v, i) => Number(v) - Number(latest.split('.')[i])).find(n => n !== 0);
    const message = !/^\d+\.\d+\.\d+$/.test(current) ? '无法比对' : cmp < 0 ? '有可用更新' : cmp > 0 ? '当前版本较新' :
      '已是最新稳定版';
    result.textContent = `当前 ${version||'未知'} · 官方 ${latest} · ${message}`;
  } catch {
    result.textContent = '检测失败，请检查面板服务器到 GitHub 的网络或稍后重试。'
  }
}

function editStrategy(btn) {
  const f=byId('strategyForm').elements;
  f.id.value=btn.dataset.id;
  f.strategy.value=btn.dataset.strategy;
  byId('strategyTitle').textContent=btn.dataset.name+' · 出口解析';
  showBox('strategyBox');
}

function renameServer(id, name) {
  const f = byId('renameForm').elements;
  f.id.value = id;
  f.namedItem('name').value = name;
  showBox('renameBox')
}

function shareNode(btn) {
  byId('shareTitle').textContent = btn.dataset.name + ' · 节点链接';
  const text = byId('shareText');
  text.value = btn.dataset.url;
  byId('shareBox').querySelector('button:not(.close)').textContent = '复制链接';
  showBox('shareBox');
  text.style.height = 'auto';
  text.style.height = (text.scrollHeight + 4) + 'px';
  text.scrollTop = 0;
}

function paintCores(states, cores) {
  for (const el of document.querySelectorAll('[data-core]')) {
    const id = el.dataset.core,
      info = cores[id],
      offline = states[id] === '离线' || !states[id];
    const legacy = el.querySelector('[data-legacy]');
    if (legacy) legacy.hidden = !(info?.legacy_resolver || info?.legacy_listen);
    const badge = el.querySelector('span'),
      state = info?.state;
    badge.textContent = offline ? '未知' : ({
      running: '运行中',
      starting: '启动中',
      paused: '已暂停',
      failed: '异常'
    } [state] || '需更新 Agent');
    badge.className = 'badge ' + (offline ? 'gray' : state === 'running' ? '' : 'warn');
    el.querySelector('small').textContent = info?.version || '';
    const runtime=el.closest('tr').querySelector('[data-runtime]');
    if(runtime)runtime.textContent=(info?.runtime || '等待接入') + (info?.agent_version ? ` · v${info.agent_version}` : '');
    for (const b of el.querySelectorAll('form button')) {
      b.disabled = offline || !info;
      if (b.value !== 'restart') {
        b.value = state === 'paused' ? 'resume' : 'pause';
        b.textContent = state === 'paused' ? '启动' : '暂停'
      }
    }
  }
}
paintCores(...JSON.parse(byId('coreData').textContent));

function routeNode(id, host, target, {source, name, ip, port, via, viaPort}, clone = false) {
  const form = byId(clone ? 'cloneForm' : 'routeForm');
  form.reset();
  const f = form.elements, error = form.querySelector('[role=alert]');
  error.hidden = true;
  f.id.value = id;
  for (const o of f.target.options) o.hidden = o.disabled = !!o.value && o.dataset.host === host;
  f.target.value = target;
  form.action = '/?page=nodes#' + host;
  let edited = false;
  const suggestName = () => {
    if (!clone || edited) return;
    const label = f.target.selectedOptions[0]?.dataset.name || '中转';
    f.clone_name.value = name.slice(0,24) + ' → ' + label.slice(0,24) + (f.clone_port.value ? ' · ' + f.clone_port.value : '');
  };
  if (clone) {
    form.querySelector('[data-original]').textContent = `原直连：${name} · ${port}，保留不变`;
    f.clone_ip.value = ip;
    f.clone_name.oninput = () => {edited = true};
    f.clone_port.setCustomValidity('');
    f.clone_port.oninput = () => {
      f.clone_port.setCustomValidity(Number(f.clone_port.value) === Number(port) ? '不能与原直连端口相同' : '');
      suggestName();
    };
  }
  const fillSource = () => {
    const opt = f.target.selectedOptions[0], managed = !!opt?.dataset.host;
    form.querySelector('[data-exit-fields]').hidden = f.exit_host.disabled = f.exit_port.disabled = !f.target.value;
    f.exit_host.value = (f.target.value === target && via) || opt?.dataset.address || '';
    f.exit_port.value = (f.target.value === target && viaPort) || opt?.dataset.port || '';
    suggestName();
    form.querySelector('[data-source-field]').hidden = f.source.disabled = !managed;
    f.source.value = managed ? ((f.target.value === target && source) || ips[host]?.[opt.dataset.family] || '') : '';
  };
  f.target.onchange = fillSource;
  fillSource();
  form.querySelector('[data-route-hint]').textContent = [...f.target.options].some(o => o.value && !o.disabled) ? '' :
    '请先在其他服务器上创建落地，或导入 URL。';
  form.onsubmit = async event => {
    event.preventDefault();
    const button = form.querySelector('button');
    if (button.disabled) return;
    button.disabled = true;
    try {
      const r = await fetch(form.action, {method:'POST',body:new URLSearchParams(new FormData(form)),headers:{Accept:'application/json'}});
      if (r.status === 403 || r.redirected) throw Error('登录已过期，请刷新后重试');
      const result = await r.json();
      if (result.error) throw Error(result.error);
      if (!result.saved) throw Error('保存失败，请刷新后核对节点');
      await navigateTo(form.action, false);
    } catch (err) {
      error.textContent = err.message;
      error.hidden = false;
    } finally {button.disabled = false;}
  };
  showBox(clone ? 'cloneBox' : 'routeBox');
}

function server(id = '', url = '') {
  const f = byId('serverForm').elements;
  f.id.value = id;
  f.op.value = id ? 'reissue' : 'agent';
  f.namedItem('name').disabled = byId('serverName').hidden = !!id;
  const current = location.protocol === 'https:' ? location.origin : '';
  f.panel.value = url || current || f.panel.defaultValue;
  byId('serverTitle').textContent = id ? '重新生成安装命令' : '添加服务器';
  showBox('serverBox')
}

function fillIP() {
  const {agent,role,kind,ip}=lineFields();
  const addr = ips[agent.value] || {};
  const prefer6 = lineFields().family.value === '6';
  const family = prefer6 ? 'IPv6' : 'IPv4';
  ip.value = prefer6 ? (addr.ipv6 || '') : (addr.ipv4 || '');
  ip.dataset.manual = '';
  ip.placeholder = '手动填写 ' + family;
  byId('ipHint').textContent = (ip.value ? '已填入 Agent 上报的地址，可手动修改。' : '未获取到 ' + family + '，请检查 Agent 版本或手动填写。') +
    (role.value === 'relay' && kind.value === 'shadowsocks' ? ' 直连 SS2022 仅支持 IPv6。' : '');
  validateIP();
}

function validateIP() {
  const {ip} = lineFields();
  ip.setCustomValidity(ip.value && ip.value.includes(':') !== (lineFields().family.value === '6') ? '节点 IP 与监听地址族不一致' : '')
}

function setProtocols(preferred) {
  const { role, kind, method } = lineFields();
  const direct = role.value === 'relay';
  kind.dataset.direct = String(direct);
  kind.replaceChildren();
  if (direct) kind.add(new Option('VLESS · REALITY', 'vless'));
  kind.add(new Option('SS2022', 'shadowsocks'));
  kind.value = direct ? preferred : 'shadowsocks';
  method.value = direct ? '2022-blake3-aes-256-gcm' : '2022-blake3-aes-128-gcm';
}

function updateLine(refreshAddress = true) {
  const { role, kind, sni, method } = lineFields();
  const reality = role.value === 'relay' && kind.value === 'vless';
  byId('ipUsage').textContent = {relay:'用于生成分享链接。', exit:'入口服务器通过此 IP 连接落地。', dual:'用于分享链接和中转连接。'}[role.value];
  byId('dualHint').hidden = role.value === 'relay';
  byId('ssFields').hidden = byId('ssFields').disabled = reality;
  byId('realityFields').hidden = byId('realityFields').disabled = !reality;
  byId('methodField').hidden = method.disabled = reality;
  byId('sniField').hidden = byId('sniPreset').disabled = sni.disabled = !reality;
  sni.required = reality;
  const f = lineFields();
  const only6 = role.value === 'relay' && kind.value === 'shadowsocks';
  f.family.options[0].disabled = only6;
  if (refreshAddress || only6) f.family.value = only6 || role.value === 'dual' ||
    (role.value === 'exit' && !ips[f.agent.value]?.ipv4 && ips[f.agent.value]?.ipv6) ? '6' : '4';
  if (refreshAddress) fillIP();
}

document.addEventListener('change', e => {
  const field = e.target;
  // The hidden input named "id" shadows HTMLFormElement.id.
  if (!field.form || field.form !== byId('lineForm')) return;
  const f = lineFields();
  if (field === f.family) {fillIP(); return;}
  if (field === byId('sniPreset')) {
    if (field.value) f.sni.value = field.value;
    field.value = '';
    return;
  }
  if (field === f.role) {
    // Switching between exit roles must not discard an edited address or cipher.
    const sameFamily = (f.role.value === 'relay') === (f.kind.dataset.direct === 'true');
    if (!sameFamily) setProtocols('vless');
    updateLine(!sameFamily || !f.ip.dataset.manual);
  } else if (field === f.agent || field === f.kind) {
    field.form.action = '/?page=nodes#' + f.agent.value;
    updateLine();
  }
});
document.addEventListener('input', e => {
  if (e.target.name === 'ip') {e.target.dataset.manual = e.target.value ? '1' : ''; validateIP()}
});

function filterRows(el) {
  const section = el.closest('section'),
    rows = section.querySelectorAll('tbody tr');
  if (!rows.length) return;
  const query = el.value.trim().toLowerCase();
  let count = 0;
  for (const row of rows) {
    const text = [...row.cells].slice(0, -1).map(c => c.textContent).join(' ').toLowerCase();
    row.hidden = !!(selected && row.dataset.host !== selected) || !text.includes(query);
    if (!row.hidden) count++;
  }
  section.querySelector('h2 small').textContent = count + ' 条';
  const empty = section.querySelector('p.empty');
  empty.hidden = count > 0;
  empty.textContent = query || !selected ? '没有符合条件的记录' : emptyHint();
}

function emptyHint() {
  return selected === 'url' ? '暂无 URL 节点，导入 SS2022 或 SOCKS5 链接作为出口。' : '这台服务器还没有节点。'
}

function selectTab(host) {
  const buttons = [...document.querySelectorAll('.tabs button')];
  selected = buttons.some(b => b.dataset.filter === host) ? host : buttons.length ? 'url' : '';
  if (buttons.length) {
    const url = selected === 'url';
    byId('addUrl').hidden = !url;
    byId('addNode').hidden = url;
    const empty = document.querySelector('[data-empty=nodes]');
    if (empty) empty.textContent = emptyHint();
  }
  for (const b of buttons) b.classList.toggle('active', b.dataset.filter === selected);
  const search = document.querySelector('main .search');
  if (search) filterRows(search)
}
async function navigateTo(url, push = true) {
  pending?.abort();
  pending = new AbortController();
  try {
    const r = await fetch(url, {
      signal: pending.signal,
      cache: 'no-store'
    });
    if (!r.ok) throw Error();
    const doc = new DOMParser().parseFromString(await r.text(), 'text/html'),
      main = doc.querySelector('main');
    if (!main) {
      location.assign('/');
      return
    }
    document.querySelector('main').replaceWith(main);
    paintCores(...JSON.parse(byId('coreData').textContent));
    initHardware();
    ips = JSON.parse(byId('ipData').textContent);
    for (const a of document.querySelectorAll('aside a')) a.classList.toggle('active', doc.querySelector(
      'aside a.active').getAttribute('href') === a.getAttribute('href'));
    if (push) history.pushState({}, '', url);
    initLogs();
    selectTab(location.hash.slice(1));
    window.scrollTo(0, 0);
  } catch (err) {
    if (err.name !== 'AbortError') byId('navMessage').textContent = '加载失败，请重试'
  }
}
document.addEventListener('click', e => {
  if (e.button || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
  if (e.target.closest('.grip')) return;
  const tab = e.target.closest('.tabs button');
  if (tab) {
    selectTab(tab.dataset.filter);
    history.replaceState({}, '', location.pathname + location.search + (selected ? '#' + selected : ''));
    return
  }
  const link = e.target.closest('a[href^="/?page="]');
  if (!link) return;
  e.preventDefault();
  navigateTo(link.getAttribute('href'))
});
window.addEventListener('popstate', () => navigateTo(location.href, false));
selectTab(location.hash.slice(1));
let drag = null,
  saving = false,
  noticeTimer;

function notice(text) {
  const el = byId('sortNotice');
  el.hidden = false;
  el.textContent = text;
  clearTimeout(noticeTimer);
  noticeTimer = setTimeout(() => el.hidden = true, 2300)
}
document.addEventListener('pointerdown', e => {
  const handle = e.target.closest('.grip');
  if (!handle || saving || drag || e.button !== 0) return;
  e.preventDefault();
  handle.setPointerCapture(e.pointerId);
  const item = handle.closest('[data-sort]'),
    parent = item.parentElement;
  drag = {
    item,
    parent,
    pointer: e.pointerId,
    group: item.dataset.group || 'servers'
  };
  item.classList.add('moving');
});
document.addEventListener('pointermove', e => {
  if (!drag || drag.pointer !== e.pointerId) return;
  const {
    parent,
    item
  } = drag, horizontal = parent.matches('.tabs');
  const scroller = horizontal ? parent : document.scrollingElement,
    box = parent.getBoundingClientRect();
  if (horizontal) {
    if (e.clientX < box.left + 20) scroller.scrollLeft -= 14;
    else if (e.clientX > box.right - 20) scroller.scrollLeft += 14
  } else if (e.clientY < 40) scroller.scrollTop -= 16;
  else if (e.clientY > innerHeight - 40) scroller.scrollTop += 16;
  const over = document.elementFromPoint(e.clientX, e.clientY)?.closest('[data-sort]');
  drag.over?.classList.remove('dropBefore', 'dropAfter');
  drag.over = null;
  if (!over || over === item || over.parentElement !== parent) return;
  drag.over = over;
  drag.after = !!(item.compareDocumentPosition(over) & Node.DOCUMENT_POSITION_FOLLOWING);
  over.classList.add(drag.after ? 'dropAfter' : 'dropBefore');
});
async function finishDrag(e) {
  if (!drag || drag.pointer !== e.pointerId) return;
  const {
    item,
    parent,
    over,
    group
  } = drag;
  drag = null;
  item.classList.remove('moving');
  over?.classList.remove('dropAfter', 'dropBefore');
  if (!over || e.type !== 'pointerup' || !parent.isConnected) return;
  const all = [...parent.children],
    visible = all.filter(el => el.dataset.sort && !el.hidden);
  const dest = visible.indexOf(over);
  if (dest < 0 || !visible.includes(item)) return;
  visible.splice(visible.indexOf(item), 1);
  visible.splice(dest, 0, item);
  const form = new URLSearchParams({
    group,
    csrf: document.querySelector('[name=csrf]').value
  });
  for (const el of visible) form.append('id', el.dataset.sort);
  let i = 0;
  for (const el of all) parent.append(el.dataset.sort && !el.hidden ? visible[i++] : el);
  saving = true;
  try {
    const r = await fetch('/api/order', {
      method: 'POST',
      body: form
    });
    if (!r.ok) throw Error();
    if (parent.matches('.tabs')) {
      const select = lineFields()?.agent;
      if (select)
        for (const el of visible) select.append(select.querySelector(`option[value="${el.dataset.sort}"]`));
    }
    if (group === 'nodes') for (const select of document.querySelectorAll('form[data-route] select[name=target]')) {
      const opts = new Map([...select.options].map(o => [o.value, o]));
      const ordered = [...parent.children].map(row => opts.get(row.dataset.sort)).filter(Boolean);
      for (const o of ordered.sort((a,b) => Number(!a.dataset.host) - Number(!b.dataset.host))) select.append(o);
    }
    notice('排序已保存');
  } catch {
    parent.append(...all);
    notice('保存失败，已恢复原排序，请刷新后重试')
  } finally {
    saving = false
  }
}
for (const type of ['pointerup', 'pointercancel', 'lostpointercapture']) document.addEventListener(type,
  finishDrag);
async function copyText(btn, id) {
  const el = byId(id);
  el.select();
  try {
    await navigator.clipboard.writeText(el.value);
    btn.textContent = '已复制'
  } catch {
    btn.textContent = '已选中，请手动复制'
  }
}
async function refreshStatus() {
  const label = byId('refreshState');
  if (document.hidden) return;
  try {
    const r = await fetch(document.querySelector('.latency') ? '/api/status?latency=1' : '/api/status', {
      cache: 'no-store',
      signal: AbortSignal.timeout(4500)
    });
    if (r.status === 403) {
      if (label) label.textContent = '登录已过期，请重新登录';
      return
    }
    if (!r.ok) throw Error();
    const {
      states,
      seen,
      addresses,
      latency,
      cores
    } = await r.json();
    if (label !== byId('refreshState')) return;
    ips = addresses;
    paintLatency(latency, cores, states);
    paintCores(states, cores);
    if (!label) return;
    for (const el of document.querySelectorAll('[data-state]')) {
      const state = states[el.dataset.state] || '已移除';
      el.textContent = '● ' + state;
      el.className = 'badge ' + (state === '已同步' ? '' : state === '离线' ? 'gray' : state === '应用失败' ? 'failed' : 'warn');
    }
    for (const el of document.querySelectorAll('[data-seen]')) {
      const age = seen[el.dataset.seen];
      el.textContent = age === undefined ? '暂无心跳' : age + ' 秒前';
    }
    const card = byId('card-pulse'),
      all = Object.values(states),
      off = all.filter(s => s === '离线').length;
    if (card) {
      card.querySelector('b').textContent = all.length - off;
      card.querySelector('small').textContent = off + ' 台离线';
      byId('card-servers').querySelector('b').textContent = all.length
    }
    label.textContent = '心跳更新于 ' + new Date().toLocaleTimeString() + ' · 每 5 秒刷新';
  } catch {
    if (label) label.textContent = '心跳刷新失败，当前显示上次状态'
  }
}

function bytes(n) {
  if (n == null) return '—';
  let i = 0;
  while (n >= 1024 && i < 4) {
    n /= 1024;
    i++
  }
  return `${n.toFixed(i?1:0)} ${['B','KiB','MiB','GiB','TiB'][i]}`
}

function drawHardware(m) {
  if (!byId('metrics')) return;
  const text = (id, value) => byId(id).textContent = value ?? '—';
  for (const k of ['model', 'arch', 'cores', 'system', 'load']) text('host-' + k, k === 'load' ? m.load?.join(
    ' / ') : m[k]);

  function meter(key, pct, caption) {
    text(key + 'Pct', pct == null ? '—' : pct.toFixed(1) + '%');
    byId(key + 'Bar').style.width = (pct || 0) + '%';
    text(key + 'Caption', caption)
  }
  meter('cpu', m.cpu, `${m.cores||'—'} 个逻辑核心`);
  for (const [key, used, total] of [
      ['memory', m.memory, m.ram],
      ['disk', m.used, m.disk],
      ['swap', m.swap_used, m.swap]
    ]) {
    meter(key, total ? 100 * used / total : null, total ? bytes(used) + ' / ' + bytes(total) : total === 0 ?
      '未启用' : '暂无数据');
  }
  if (m.uptime != null) text('uptime',
    `已运行 ${Math.floor(m.uptime/86400)} 天 ${Math.floor(m.uptime/3600)%24} 小时 ${Math.floor(m.uptime/60)%60} 分钟`);
  const max = Math.max(1, ...m.history.flat());
  if (m.history.length) {
    text('peak', bytes(max) + '/s');
    text('plotHint', `已采样 ${m.history.length} 次`)
  }
  for (const [i, k] of ['rx', 'tx'].entries()) {
    text(k + 'Rate', m[k] == null ? '—' : bytes(m[k]) + '/s');
    byId(k + 'Line').setAttribute('points', m.history.map((pt, j) =>
      `${590-10*(m.history.length-j-1)},${136-132*pt[i]/max}`).join(' '))
  }
}

function initHardware() {
  if (byId('metrics')) drawHardware(JSON.parse(byId('metrics').textContent))
}
initHardware();
async function refreshHardware() {
  if (!byId('metrics') || document.hidden) return;
  try {
    const r = await fetch('/api/hardware', {
      cache: 'no-store',
      signal: AbortSignal.timeout(4500)
    });
    if (r.ok) drawHardware(await r.json())
  } catch {}
}



function refreshView() {
  if (byId('rulesData') || document.querySelector('.preferences')) return;
  if (byId('logRows')) return refreshLogs();
  refreshStatus();
  refreshHardware()
}
setInterval(refreshView, 5000);
document.addEventListener('visibilitychange', () => {
  if (!document.hidden) refreshView()
});

function initLogs() {
  const select = byId('logServer');
  if (!select) return;
  const id = new URLSearchParams(location.search).get('server');
  if (id && [...select.options].some(o => o.value === id)) select.value = id;
  refreshLogs();
}

async function refreshLogs() {
  const table = byId('logRows');
  if (!table || document.hidden) return;
  const id = byId('logServer').value, level = byId('logLevel').value;
  byId('logRetry').hidden = byId('logConfig').hidden = !id;
  try {
    const r = await fetch('/api/logs', {cache:'no-store', signal:AbortSignal.timeout(4500)});
    if (!r.ok) throw Error();
    const {events} = await r.json();
    if (table !== byId('logRows') || id !== byId('logServer').value || level !== byId('logLevel').value) return;
    const rows = document.createDocumentFragment();
    for (const item of events) {
      if ((id && id !== item.server) || (level && level !== item.level)) continue;
      const tr = document.createElement('tr');
      if (item.level === 'error') tr.className = 'logError';
      for (const value of [new Date(item.at * 1000).toLocaleString(),item.name,item.level==='error'?'错误':'信息',item.message]) {
        const td = document.createElement('td');
        td.textContent = value;
        tr.append(td);
      }
      rows.append(tr);
    }
    table.replaceChildren(rows);
    byId('logEmpty').hidden = !!table.children.length;
    byId('logEmpty').textContent = '暂无匹配的日志。可选择服务器后重新下发配置。';
    byId('logTime').textContent = '更新于 '+new Date().toLocaleTimeString()+' · 每 5 秒刷新';
  } catch {
    if (table === byId('logRows')) byId('logTime').textContent = '日志读取失败，请检查网络或重新登录';
  }
}

async function retryConfig(id,btn) {
  if (!id || !confirm('重新下发这台服务器的目标配置？运行中的核心可能短暂断流，已暂停的核心将保持暂停。')) return;
  btn.disabled = true;
  try {
    const r = await fetch('/api/retry/'+encodeURIComponent(id), {
      method:'POST',body:new URLSearchParams({csrf:document.querySelector('[name=csrf]').value})
    });
    if (!r.ok) throw Error();
    notice('已排队，等待 Agent 下次心跳');
    refreshView();
  } catch {notice('重新下发失败，请刷新页面后再试')}
  finally {btn.disabled=false}
}

let configSnapshot;
async function viewConfig(id) {
  const box = byId('configBox');
  configSnapshot = null;
  byId('configTitle').textContent='sing-box 配置';
  byId('configSummary').textContent='正在读取…';
  byId('configJSON').textContent='';
  byId('copyConfig').disabled=true;
  box.dataset.server=id;
  box.showModal();
  try {
    const r=await fetch('/api/config/'+encodeURIComponent(id),{cache:'no-store',signal:AbortSignal.timeout(8000)});
    if (!r.ok) throw Error();
    const data=await r.json();
    if (box!==byId('configBox') || box.dataset.server!==id || !box.open) return;
    configSnapshot=data;
    byId('configTitle').textContent=data.name+' · sing-box 配置';
    renderConfig('current');
  } catch {
    if (box===byId('configBox')) byId('configSummary').textContent='获取配置失败，请刷新页面后重试。';
  }
}
function renderConfig(which) {
  const d=configSnapshot;
  if (!d) return;
  const entry=d[which], current=which==='current';
  byId('currentConfig').className=current?'':'soft';
  byId('targetConfig').className=current?'soft':'';
  byId('copyConfig').disabled=!entry;
  const note=current ? (!entry?'没有匹配的已确认快照。请等待心跳，或查看面板目标配置。':
    d.state==='离线'?'离线，仅展示最后确认的历史配置。':d.core==='paused'?'核心已暂停，此配置已保存但未运行。':
    d.core!=='running'?'进程状态未确认，此处为上次确认记录。':d.current.rev===d.target.rev?'上报版本与目标一致。':'当前上报的配置与目标不一致。'):
    '面板生成的目标配置，不代表已成功应用。';
  byId('configSummary').textContent=[d.state,entry?.rev.slice(0,10),note,d.legacy?'旧版 Agent 尚未应用出口解析策略。':''].filter(Boolean).join(' · ');
  const pre=byId('configJSON');
  pre.textContent=entry?JSON.stringify(entry.config,null,2):'';
  pre.scrollTop=0;
  byId('copyConfig').textContent='复制脱敏 JSON';
}
async function copyConfigText(){
  try {await navigator.clipboard.writeText(byId('configJSON').textContent);byId('copyConfig').textContent='已复制'}
  catch {window.getSelection().selectAllChildren(byId('configJSON'));byId('copyConfig').textContent='已选中，请手动复制'}
}
initLogs();

function paintLatency(history, cores, states) {
  for (const el of document.querySelectorAll('.latency')) {
    const {entry, exit} = el.dataset;
    const core = cores[entry];
    const points = history?.[entry]?.[exit] || [];
    const [stamp, ms] = points.at(-1) || [];
    const state = states[entry] === '离线' ? '离线' : core?.state === 'paused' ? '已暂停' :
      core && !core.probe ? '需更新 Agent' : states[entry] !== '已同步' ? '待同步' :
      !stamp ? '等待采样' : Date.now()/1000 - stamp > 720 ? '数据过期' : ms < 0 ? '连接失败' : `${ms} ms`;
    const key = `${stamp}/${state}/${points.length}`;
    if (el.dataset.key === key) continue;
    el.dataset.key = key;
    el.textContent = `TCP · ${state}`;
    el.title = '入口 → 落地 TCP 建连耗时，约每 5 分钟一次，不含代理握手。';
    if (!stamp) continue;
    const valid = points.map(p=>p[1]).filter(v=>v>=0);
    const low = Math.min(...valid), high = Math.max(...valid);
    el.title += `\n最近采样 ${new Date(stamp*1000).toLocaleTimeString()} · ${points.length} 次` +
      (valid.length ? ` · ${low}–${high} ms` : '') + ` · 失败 ${points.length-valid.length} 次`;
    const canvas = document.createElement('canvas');
    canvas.width = 192; canvas.height = 40;
    const ctx = canvas.getContext('2d');
    ctx.scale(2,2); ctx.lineWidth = 1.4; ctx.strokeStyle = '#169b85';
    let prev;
    for (const [i,[ts,v]] of points.entries()) {
      const x = 94 - (points.length-1-i)*4;
      const y = v < 0 ? 17 : 10 - 7*(2*v-low-high)/Math.max(10,high-low);
      if (prev && v >= 0 && ts-prev.ts < 720) {
        ctx.beginPath();ctx.moveTo(prev.x,prev.y);ctx.lineTo(x,y);ctx.stroke();
      }
      ctx.fillStyle = v < 0 ? '#d15a4a' : '#169b85';
      ctx.beginPath();ctx.arc(x,y,1.6,0,Math.PI*2);ctx.fill();
      prev = v < 0 ? null : {x,y,ts};
    }
    canvas.setAttribute('aria-label',el.title);
    el.append(canvas);
  }
}

function ruleAt(index) { return JSON.parse(byId('rulesData').textContent)[index]; }
function editRule(index) {
  const row=ruleAt(index), form=byId('ruleForm'), f=form.elements;
  byId('ruleTitle').textContent=row?'编辑规则集':'新增规则集';
  f.slug.value=row?.name||''; f.slug.readOnly=!!row;
  f.slug.oninput=previewRules;
  f.revision.value=row?.revision||'';
  f.domains.value=row?.domains.join('\n')||'';
  f.public.checked=!!row?.public;
  form.querySelector('.error').textContent='';
  previewRules();showBox('ruleBox');
}
function previewRules(){
  const f=byId('ruleForm').elements, box=byId('rulePreview');
  const list=[...new Set(f.domains.value.toLowerCase().split(/[\s,，]+/).filter(Boolean))];
  box.replaceChildren();
  for(const value of list.slice(0,500)){
    const btn=document.createElement('button');btn.type='button';btn.className='soft';const type=value.includes('/')?'CIDR':value.includes(':')?'IPv6':/^[0-9.]+$/.test(value)?'IPv4':'域名';
    btn.textContent=type+' · '+value+' ×';
    btn.onclick=()=>{f.domains.value=list.filter(v=>v!==value).join('\n');previewRules()};box.append(btn);
  }
  byId('ruleURL').textContent=f.public.checked ? `${location.origin}/share/${f.slug.value||'名称'}.srs` : '私有 · 不提供公开下载';
}
async function copyRule(btn){
  const url=btn.previousElementSibling.href;
  try{await navigator.clipboard.writeText(url);btn.textContent='已复制'}catch{prompt('复制下载链接',url)}
}
async function submitRule(data,btn){
  btn.disabled=true;
  try {
    const r=await fetch('/api/rulesets',{method:'POST',body:new URLSearchParams(data)});
    if(r.status===403)throw Error('登录已过期，请重新登录');
    if(r.status===413)throw Error('内容过长，请减少规则数量');
    const result=await r.json();if(!result.saved)throw Error(result.error||'保存失败');
    await navigateTo('/?page=rules',false);
  }finally{btn.disabled=false}
}
async function saveRule(e){
  e.preventDefault();const form=e.target;
  try{await submitRule(new FormData(form),form.querySelector('button:not([type])'))}catch(err){form.querySelector('.error').textContent=err.message}
}
async function deleteRule(index,btn){
  const item=ruleAt(index);if(!confirm(`删除 ${item.name}？公开链接将失效。`))return;
  try{await submitRule({slug:item.name,revision:item.revision,delete:'1',csrf:byId('ruleForm').elements.csrf.value},btn)}catch(err){notice(err.message)}
}

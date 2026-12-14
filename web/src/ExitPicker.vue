<script setup lang="ts">
import { computed, ref } from "vue";
type NodeItem = Record<string, any>;
const props = defineProps<{
  groups: { id: string; name: string; items: NodeItem[] }[];
  clone: boolean;
  modelValue: string;
}>();
const emit = defineEmits<{ "update:modelValue": [id: string] }>();
const picker = ref<HTMLDialogElement>(),
  list = ref<HTMLElement>();
function family(host: string) {
  return host.includes(":")
    ? "V6"
    : /^\d{1,3}(?:\.\d{1,3}){3}$/.test(host)
      ? "V4"
      : "域名";
}
const rows = computed(() =>
  props.groups.flatMap((g) =>
    g.items.map((n) => ({
      id: n.id,
      name: n.name,
      server: g.name,
      tag: family(n.server),
      protocol: n.kind === "socks" ? "SOCKS5" : "SS2022",
      note: n.note || "",
      address: n.server,
    })),
  ),
);
const selected = computed(() =>
  rows.value.find((x) => x.id === props.modelValue),
);
function open() {
  picker.value?.showModal();
  if (list.value) list.value.scrollTop = 0;
  list.value
    ?.querySelector("[aria-pressed=true]")
    ?.scrollIntoView({ block: "nearest" });
}
function choose(id: string) {
  if (id !== props.modelValue) emit("update:modelValue", id);
  picker.value?.close();
}
function move(step: number) {
  const opts = Array.from(
    list.value!.querySelectorAll<HTMLButtonElement>(".choice"),
  );
  if (!opts.length) return;
  const i = opts.findIndex((x) => x === document.activeElement);
  opts[
    i < 0
      ? step > 0
        ? 0
        : opts.length - 1
      : (i + step + opts.length) % opts.length
  ].focus();
}
</script>
<template>
  <div class="picker">
    <label for="exitTrigger">落地节点</label>
    <button
      type="button"
      id="exitTrigger"
      aria-haspopup="dialog"
      class="trigger"
      @click="open"
    >
      <span>{{
        selected?.name || (clone ? "请选择落地节点" : "本机直出")
      }}</span
      ><i v-if="selected" :class="selected.tag">{{ selected.tag }}</i
      ><b>⌄</b>
    </button>
    <dialog
      ref="picker"
      aria-label="选择落地节点"
      @keydown.down.prevent="move(1)"
      @keydown.up.prevent="move(-1)"
      @cancel.stop
    >
      <div class="head row">
        <h2>
          选择落地节点 <small>{{ rows.length }} 个</small>
        </h2>
        <button type="button" class="link" @click="picker?.close()">
          取消
        </button>
      </div>
      <button
        v-if="!clone"
        type="button"
        class="direct"
        :aria-pressed="!modelValue"
        @click="choose('')"
      >
        本机直出 · 不使用落地
      </button>
      <div class="columns">
        <span>服务器</span><span>落地节点</span><span>备注</span
        ><span>协议</span><span>地址</span>
      </div>
      <div ref="list" class="options">
        <button
          v-for="r in rows"
          type="button"
          :key="r.id"
          class="choice"
          :title="
            [r.server, r.name, r.address, r.note].filter(Boolean).join(' · ')
          "
          :aria-pressed="r.id === modelValue"
          @click="choose(r.id)"
        >
          <small>{{ r.server }}</small
          ><span>{{ r.name }}</span
          ><small class="memo">{{ r.note || "—" }}</small
          ><small>{{ r.protocol }}</small
          ><i :class="r.tag">{{ r.tag }}</i>
        </button>
        <p v-if="!rows.length" class="empty">暂无可用落地节点</p>
      </div>
    </dialog>
  </div>
</template>
<style scoped>
.picker {
  margin-bottom: 14px;
}
dialog {
  width: min(560px, 94vw);
  padding: 0;
  overflow: hidden;
}
dialog[open] {
  display: flex;
  flex-direction: column;
  max-height: 88dvh;
}
.head {
  padding: 10px 18px;
}
.head h2 {
  margin: 0;
}
.head small {
  margin-left: 5px;
  font-weight: 400;
}
.trigger,
.choice,
.direct {
  background: white;
  color: inherit;
  font: inherit;
  text-align: left;
}
.trigger {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 9px 12px;
  width: 100%;
  border: 1px solid #d8e0ec;
  margin-top: 5px;
}
.trigger span {
  flex: 1;
}
.trigger b {
  color: var(--sub);
}
.columns,
.choice {
  display: grid;
  align-items: center;
  grid-template-columns:
    minmax(0, 1fr) minmax(0, 1.35fr) minmax(0, 1fr)
    64px 36px;
  gap: 12px;
  padding: 0 18px;
}
.choice,
.direct {
  border-radius: 0;
  min-height: 36px;
  width: 100%;
  font-size: 13px;
  border-top: 1px solid #f0f2f6;
}
.direct {
  padding: 6px 18px;
}
.columns {
  background: #f7f8fa;
  color: #657185;
  font-size: 12px;
  min-height: 30px;
}
.options {
  overflow-y: auto;
  overscroll-behavior: contain;
  max-height: min(48dvh, 288px);
}
button span,
button small {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.choice small {
  font-size: 12px;
  color: #647184;
}
button:hover,
button[aria-pressed="true"],
button:focus-visible {
  background: #eef4ff;
  color: #235fc6;
  filter: none;
}
@media (max-width: 540px) {
  .choice,
  .columns {
    grid-template-columns: minmax(0, 1fr) minmax(0, 1.35fr) 49px 33px;
    gap: 7px;
    padding: 0 10px;
  }
  .memo,
  .columns span:nth-child(3) {
    display: none;
  }
  .choice {
    min-height: 40px;
  }
}
.picker i {
  border: 1px solid #d5dce6;
  background: #f8fafc;
  color: #5a677a;
  font: 600 11px/18px system-ui;
  min-width: 32px;
  padding: 0 5px;
  text-align: center;
  border-radius: 4px;
}
i.V4 {
  background: #eff6ff;
  border-color: #bbd6ff;
  color: #235fc6;
}
i.V6 {
  background: #f6f2ff;
  border-color: #dccbff;
  color: #7140bd;
}
</style>

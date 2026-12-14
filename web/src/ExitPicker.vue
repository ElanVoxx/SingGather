<script setup lang="ts">
import { computed, ref, nextTick } from "vue";
type NodeItem = Record<string, any>;
const props = defineProps<{
  groups: { id: string; name: string; items: NodeItem[] }[];
  clone: boolean;
  modelValue: string;
}>();
const emit = defineEmits<{ "update:modelValue": [id: string] }>();
const picker = ref<HTMLElement>(),
  trigger = ref<HTMLButtonElement>(),
  list = ref<HTMLElement>(),
  expanded = ref(false);
function family(host: string) {
  return host.includes(":")
    ? "V6"
    : /^\d{1,3}(?:\.\d{1,3}){3}$/.test(host)
      ? "V4"
      : "域名";
}
const selected = computed(() => {
  for (const g of props.groups) {
    const n = g.items.find((x) => x.id === props.modelValue);
    if (n) return n;
  }
});
async function toggle() {
  expanded.value = !expanded.value;
  if (!expanded.value) return;
  await nextTick();
  list.value?.scrollIntoView({ block: "nearest" });
  list.value
    ?.querySelector("[aria-pressed=true]")
    ?.scrollIntoView({ block: "nearest" });
}
function choose(id: string) {
  if (id !== props.modelValue) emit("update:modelValue", id);
  close();
}
function close() {
  expanded.value = false;
  trigger.value?.focus({ preventScroll: true });
}
function blur(e: FocusEvent) {
  if (!picker.value?.contains(e.relatedTarget as Node)) expanded.value = false;
}
function escape(e: KeyboardEvent) {
  if (expanded.value) {
    e.preventDefault();
    e.stopPropagation();
    close();
  }
}
async function move(step: number) {
  if (!expanded.value) await toggle();
  if (!list.value) return;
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
  <div
    ref="picker"
    class="picker"
    @focusout="blur"
    @keydown.esc="escape"
    @keydown.down.prevent="move(1)"
    @keydown.up.prevent="move(-1)"
  >
    <label for="exitTrigger">落地节点</label>
    <button
      ref="trigger"
      type="button"
      id="exitTrigger"
      :aria-expanded="expanded"
      aria-controls="exitList"
      class="trigger"
      @click="toggle"
    >
      <span>{{
        selected?.name || (clone ? "请选择落地节点" : "本机直出")
      }}</span
      ><i v-if="selected" :class="family(selected.server)">{{
        family(selected.server)
      }}</i
      ><svg width="14" height="14" viewBox="0 0 16 16" aria-hidden="true">
        <path
          d="M3 6l5 5 5-5"
          stroke="currentColor"
          fill="none"
          stroke-width="1.5"
        />
      </svg>
    </button>
    <div
      ref="list"
      id="exitList"
      v-show="expanded"
      class="options"
      @mousedown.prevent
    >
      <button
        type="button"
        v-if="!clone"
        class="choice direct"
        :aria-pressed="!modelValue"
        @click="choose('')"
      >
        本机直出 · 不使用落地
      </button>
      <div v-for="g in groups" :key="g.id" role="group" :aria-label="g.name">
        <div class="groupTitle">{{ g.name }}</div>
        <button
          type="button"
          v-for="x in g.items"
          :key="x.id"
          class="choice"
          :title="[x.name, x.note, x.server].filter(Boolean).join(' · ')"
          :aria-pressed="x.id === modelValue"
          @click="choose(x.id)"
        >
          <span>{{ x.name }}</span
          ><small>{{ x.note }}</small
          ><small>{{ x.kind === "socks" ? "SOCKS5" : "SS2022" }}</small
          ><i :class="family(x.server)">{{ family(x.server) }}</i>
        </button>
      </div>
    </div>
  </div>
</template>
<style scoped>
.picker {
  margin: 0 0 14px;
}
.picker button {
  background: white;
  color: inherit;
  text-align: left;
  font: inherit;
  width: 100%;
}
.trigger {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 9px 12px;
  border: 1px solid #d8e0ec;
  margin-top: 5px;
}
.trigger span {
  flex: 1;
}
.trigger[aria-expanded="true"] {
  outline: 2px solid #dfeaff;
  border-color: #759ded;
}
.trigger[aria-expanded="true"] svg {
  transform: rotate(180deg);
}
.options {
  margin-top: 5px;
  border: 1px solid #d2dbe7;
  border-radius: 5px;
  max-height: min(340px, 44dvh);
  overflow: auto;
  overscroll-behavior: contain;
  box-shadow: 0 4px 12px #0b285511;
  padding: 4px;
}
.groupTitle {
  padding: 4px 9px;
  font-size: 12px;
  color: #60718a;
  background: #f4f7fb;
  font-weight: 600;
  overflow-wrap: anywhere;
}
.picker .choice {
  display: grid;
  grid-template-columns: minmax(0, 1.5fr) minmax(0, 1fr) 55px 38px;
  gap: 6px;
  align-items: center;
  min-height: 34px;
  font-size: 13px;
  position: relative;
  padding: 5px 8px 5px 28px;
}
.picker .direct {
  display: block;
}
.choice i {
  justify-self: end;
}
.choice[aria-pressed="true"]::before {
  content: "✓";
  position: absolute;
  left: 9px;
  color: #205bd0;
}
.choice:hover,
.choice:focus-visible,
.choice[aria-pressed="true"] {
  background: #eef4ff;
  color: #235fc6;
  filter: none;
}
.picker span,
.choice small {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
@media (max-width: 440px) {
  .picker .choice {
    grid-template-columns: minmax(0, 1fr) 55px 38px;
    min-height: 39px;
  }
  .choice small:first-of-type {
    display: none;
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

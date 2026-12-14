<script setup lang="ts">
import { computed, ref, nextTick } from "vue";
type NodeItem = Record<string, any>;
const props = defineProps<{
  groups: { id: string; name: string; items: NodeItem[] }[];
  clone: boolean;
  modelValue: string;
}>();
const emit = defineEmits<{ "update:modelValue": [id: string] }>();
const selected = computed(() =>
  props.groups.flatMap((g) => g.items).find((x) => x.id === props.modelValue),
);
const root = ref<HTMLElement>(),
  trigger = ref<HTMLButtonElement>(),
  expanded = ref(false);
function family(host: string) {
  return host.includes(":")
    ? "V6"
    : /^\d{1,3}(?:\.\d{1,3}){3}$/.test(host)
      ? "V4"
      : "域名";
}
function choose(id: string) {
  if (id !== props.modelValue) emit("update:modelValue", id);
  close();
}
function close() {
  expanded.value = false;
  trigger.value?.focus();
}
async function move(step: number) {
  if (!expanded.value) {
    expanded.value = true;
    await nextTick();
    step = 0;
  }
  const buttons = Array.from(
    root.value!.querySelectorAll<HTMLButtonElement>(".choice"),
  );
  if (!buttons.length) return;
  const i = buttons.findIndex((b) => b === document.activeElement);
  const active = buttons.findIndex(
    (b) => b.getAttribute("aria-pressed") === "true",
  );
  buttons[
    i < 0 ? Math.max(0, active) : (i + step + buttons.length) % buttons.length
  ].focus();
}
function blur(e: FocusEvent) {
  if (!root.value?.contains(e.relatedTarget as Node)) expanded.value = false;
}
function escape(e: KeyboardEvent) {
  if (expanded.value) {
    e.preventDefault();
    e.stopPropagation();
    close();
  }
}
</script>
<template>
  <div
    ref="root"
    class="picker"
    @focusout="blur"
    @keydown.esc="escape"
    @keydown.down.prevent="move(1)"
    @keydown.up.prevent="move(-1)"
  >
    <label for="exitTrigger">落地节点</label>
    <button
      type="button"
      id="exitTrigger"
      ref="trigger"
      :aria-expanded="expanded"
      class="trigger"
      @click="expanded = !expanded"
    >
      <span>{{
        selected?.name || (clone ? "请选择落地节点" : "本机直出")
      }}</span>
      <i v-if="selected" :class="family(selected.server)">{{
        family(selected.server)
      }}</i
      ><b aria-hidden="true">{{ expanded ? "⌃" : "⌄" }}</b>
    </button>
    <div v-if="expanded" class="options">
      <button
        type="button"
        v-if="!clone"
        class="choice"
        :aria-pressed="!modelValue"
        @click="choose('')"
      >
        本机直出
      </button>
      <div v-for="g in groups" :key="g.id" role="group" :aria-label="g.name">
        <div class="groupTitle">{{ g.name }}</div>
        <button
          type="button"
          class="choice"
          v-for="x in g.items"
          :key="x.id"
          :aria-pressed="x.id === modelValue"
          @mousedown.prevent
          @click="choose(x.id)"
        >
          <span
            >{{ x.name
            }}<small
              >{{ x.kind === "socks" ? "SOCKS5" : "SS2022"
              }}{{ x.note ? " · " + x.note : "" }}</small
            ></span
          >
          <i :class="family(x.server)">{{ family(x.server) }}</i>
        </button>
      </div>
    </div>
  </div>
</template>
<style scoped>
.picker {
  margin-bottom: 14px;
}
.picker button {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  color: #243146;
  font: inherit;
  font-size: 14px;
  text-align: left;
  background: white;
  padding: 9px 12px;
  min-height: 42px;
}
.trigger,
.options {
  margin-top: 5px;
  border: 1px solid #d8e0ec;
  border-radius: 5px;
}
.options {
  max-height: min(295px, 40vh);
  overflow-y: auto;
  overscroll-behavior: contain;
  padding: 4px;
}
.groupTitle {
  padding: 7px 10px;
  background: #f6f8fb;
  color: #637087;
  font-size: 12px;
  font-weight: 600;
  overflow-wrap: anywhere;
}
.picker span {
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
}
.picker small {
  display: block;
  color: #758297;
  font-size: 12px;
  margin-top: 2px;
}
.picker b {
  font-weight: 400;
  color: #687487;
}
.choice:hover,
.choice:focus-visible,
.choice[aria-pressed="true"] {
  background: #eef4ff;
  filter: none;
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

<script setup lang="ts">
import { ref } from "vue";
const props = defineProps<{ items: string[] }>();
const value = defineModel<string>({ required: true });
const expanded = ref(false),
  active = ref(-1);
function choose(i: number) {
  value.value = props.items[i];
  expanded.value = false;
  active.value = -1;
}
function move(step: number) {
  expanded.value = true;
  active.value =
    active.value < 0
      ? step > 0
        ? 0
        : props.items.length - 1
      : (active.value + step + props.items.length) % props.items.length;
}
function key(e: KeyboardEvent) {
  if (e.isComposing) return;
  if (e.key === "ArrowDown" || e.key === "ArrowUp") {
    e.preventDefault();
    move(e.key === "ArrowDown" ? 1 : -1);
  }
  if (e.key === "Enter" && expanded.value && active.value >= 0) {
    e.preventDefault();
    choose(active.value);
  }
  if (e.key === "Escape" && expanded.value) {
    e.preventDefault();
    e.stopPropagation();
    expanded.value = false;
  }
}
</script>
<template>
  <div class="sni-input">
    <input
      id="sni"
      v-model.trim="value"
      role="combobox"
      aria-controls="sni-options"
      :aria-expanded="expanded"
      :aria-activedescendant="
        expanded && active >= 0 ? 'sni-' + active : undefined
      "
      autocomplete="off"
      placeholder="点击选择预置域名，或直接输入"
      required
      @focus="expanded = true"
      @click="expanded = true"
      @input="
        expanded = false;
        active = -1;
      "
      @blur="
        expanded = false;
        active = -1;
      "
      @keydown="key"
    />
    <div v-if="expanded" id="sni-options" role="listbox">
      <button
        v-for="(item, i) in items"
        :id="'sni-' + i"
        :key="item"
        type="button"
        role="option"
        tabindex="-1"
        :aria-selected="i === active"
        @pointerdown.prevent
        @click="choose(i)"
      >
        {{ item }}
      </button>
    </div>
  </div>
</template>
<style scoped>
.sni-input {
  position: relative;
}
#sni-options {
  position: relative;
  z-index: 3;
  left: 0;
  right: 0;
  margin: -8px 0 14px;
  background: white;
  border: 1px solid var(--line);
  border-radius: 6px;
  box-shadow: 0 8px 20px #14265420;
  padding: 4px;
  max-height: 190px;
  overflow: auto;
}
button {
  display: block;
  color: inherit;
  background: white;
  text-align: left;
  width: 100%;
  padding: 7px 10px;
}
button:hover,
button[aria-selected="true"] {
  background: #eef4ff;
  color: #2153b9;
}
</style>

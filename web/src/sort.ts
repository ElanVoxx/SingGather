import Sortable from "sortablejs";
import type { ObjectDirective } from "vue";

type Move = (ids: string[]) => void;
const active = new WeakMap<HTMLElement, Sortable>();
export const vSort: ObjectDirective<HTMLElement, Move> = {
  mounted(el, binding) {
    const tabs = el.tagName === "NAV";
    const sortable = Sortable.create(el, {
      handle: ".grip",
      draggable: "[data-sort-id]",
      dataIdAttr: "data-sort-id",
      direction: tabs ? "horizontal" : "vertical",
      animation: 170,
      easing: "cubic-bezier(.2,.8,.2,1)",
      ghostClass: "sort-placeholder",
      chosenClass: "sort-chosen",
      forceFallback: true,
      fallbackTolerance: 4,
      delayOnTouchOnly: true,
      delay: 100,
      touchStartThreshold: 5,
      onMove: (e) => e.related === el || e.related.hasAttribute("data-sort-id"),
      onEnd(e) {
        const { oldIndex, newIndex, item } = e;
        if (oldIndex == null || newIndex == null || newIndex === oldIndex)
          return;
        const ids = sortable.toArray();
        // Vue owns DOM order. Undo the DOM move, then synchronously reorder its model.
        item.remove();
        el.insertBefore(item, el.children[oldIndex] ?? null);
        binding.value(ids);
      },
    });
    active.set(el, sortable);
  },
  beforeUnmount(el) {
    active.get(el)?.destroy();
    active.delete(el);
  },
};

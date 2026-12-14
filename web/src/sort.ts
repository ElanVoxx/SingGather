import Sortable from "sortablejs";
import type { ObjectDirective } from "vue";

const active = new WeakMap<HTMLElement, Sortable>();
export const vSort: ObjectDirective<HTMLElement, (ids: string[]) => void> = {
  mounted(el, binding) {
    mount(el, false, () => {
      const ids = active.get(el)!.toArray();
      return () => binding.value(ids);
    });
  },
  beforeUnmount: destroy,
};
export const vTabSort: ObjectDirective<
  HTMLElement,
  (rows: string[][]) => void
> = {
  mounted(el, binding) {
    mount(el, true, () => {
      const rows = Array.from(
        el.closest(".tabRows")!.querySelectorAll<HTMLElement>("nav.tabs"),
        (row) => active.get(row)!.toArray(),
      );
      return () => binding.value(rows);
    });
  },
  beforeUnmount: destroy,
};
function destroy(el: HTMLElement) {
  active.get(el)?.destroy();
  active.delete(el);
}
function mount(el: HTMLElement, tabs: boolean, read: () => () => void) {
  const sortable = Sortable.create(el, {
    ...(tabs
      ? { group: "server-tabs", emptyInsertThreshold: 12, fallbackOnBody: true }
      : {}),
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
    onMove: (e) => e.related === e.to || e.related.hasAttribute("data-sort-id"),
    onEnd(e) {
      const { oldIndex, newIndex, item } = e;
      if (
        oldIndex == null ||
        newIndex == null ||
        (e.from === e.to && newIndex === oldIndex)
      )
        return;
      const apply = read();
      // Vue owns DOM order. Undo the DOM move, then synchronously reorder its model.
      item.remove();
      el.insertBefore(item, el.children[oldIndex] ?? null);
      apply();
    },
  });
  active.set(el, sortable);
}

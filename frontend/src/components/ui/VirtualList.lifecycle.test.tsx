// @vitest-environment jsdom
import { it, expect, vi } from "vitest";
import { render } from "@testing-library/react";
import { VirtualList } from "./VirtualList";

it("observes viewport and rows after an empty placeholder and drops removed rows", () => {
  const observe = vi.fn(),
    unobserve = vi.fn();
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe = observe;
      unobserve = unobserve;
      disconnect = vi.fn();
    }
  );
  const list = (items: string[]) => (
    <VirtualList
      items={items}
      height={200}
      variableHeight
      emptyPlaceholder={<span>empty</span>}
      getItemKey={(s) => s}
      renderItem={(s) => <span>{s}</span>}
    />
  );
  const tree = render(list([]));
  try {
    tree.rerender(list(["a", "b"]));
    expect.soft(observe).toHaveBeenCalledWith(tree.container.querySelector(".virtual-list"));
    const first = tree.container.querySelector("[data-virtual-index]");
    expect(observe).toHaveBeenCalledWith(first);
    tree.rerender(list(["b"]));
    expect(unobserve).toHaveBeenCalledWith(first);
  } finally {
    tree.unmount();
    vi.unstubAllGlobals();
  }
});

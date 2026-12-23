import { useLayoutEffect, useState, type RefObject } from "react";

// Scroll in coarse blocks so playback does not force a React render for every pixel.
export function useLaneWindow(ref: RefObject<HTMLDivElement>, projectId?: string) {
  const [bounds, setBounds] = useState({ left: 0, right: 2048 });
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const block = 512;
    const update = () => {
      const left = Math.max(0, Math.floor(el.scrollLeft / block) * block - block);
      const right = Math.ceil((el.scrollLeft + (el.clientWidth || 1536)) / block) * block + block;
      setBounds((prev) => (prev.left === left && prev.right === right ? prev : { left, right }));
    };
    update();
    el.addEventListener("scroll", update, { passive: true });
    const observer = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(update);
    observer?.observe(el);
    return () => {
      el.removeEventListener("scroll", update);
      observer?.disconnect();
    };
  }, [ref, projectId]);
  return bounds;
}

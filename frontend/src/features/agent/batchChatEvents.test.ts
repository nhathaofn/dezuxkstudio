import { it, expect, vi } from "vitest";
import { batchChatEvents } from "./batchChatEvents";
it("preserves 10000 fragments and flushes before done even when frames are suspended", () => {
  vi.useFakeTimers();
  vi.stubGlobal("requestAnimationFrame", () => 1);
  vi.stubGlobal("cancelAnimationFrame", vi.fn());
  try {
    const deliver = vi.fn();
    const batch = batchChatEvents(deliver);
    const event = {
      message_id: "one",
      provider_id: "codex" as const,
      type: "delta" as const,
      text: "x",
      error: "",
    };
    for (let i = 0; i < 10000; i++) batch.receive(event);
    vi.advanceTimersByTime(80);
    batch.receive({ ...event, text: "end" });
    batch.receive({ ...event, type: "done", text: "" });
    expect(deliver.mock.calls.map(([e]) => e.text)).toEqual(["x".repeat(10000), "end", ""]);
    expect(vi.getTimerCount()).toBe(0);
  } finally {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  }
});

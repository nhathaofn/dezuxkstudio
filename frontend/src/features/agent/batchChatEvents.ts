import type { AgentChatEvent } from "../../contracts/generated";

// Only adjacent fragments of the same stream may be coalesced.
// A tool, terminal event or disconnect is an ordering boundary.
export function batchChatEvents(deliver: (event: AgentChatEvent) => void) {
  let pending: AgentChatEvent | undefined;
  let frame: number | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  const flush = () => {
    if (frame !== undefined) cancelAnimationFrame(frame);
    if (timer !== undefined) clearTimeout(timer);
    frame = timer = undefined;
    const next = pending;
    pending = undefined;
    if (next) deliver(next);
  };
  const receive = (event: AgentChatEvent) => {
    if (
      (event.type !== "delta" && event.type !== "thought") ||
      !event.message_id ||
      typeof requestAnimationFrame !== "function"
    ) {
      flush();
      deliver(event);
      return;
    }
    if (
      pending &&
      pending.type === event.type &&
      pending.message_id === event.message_id &&
      pending.provider_id === event.provider_id
    ) {
      pending.text += event.text;
      return;
    }
    flush();
    pending = { ...event };
    frame = requestAnimationFrame(flush);
    timer = setTimeout(flush, 80);
  };
  return { receive, flush };
}

// Flush before mouseup so fast drags commit the final pointer position.
export function frameMove(apply: (move: MouseEvent) => void) {
  let frame: number | null = null;
  let latest: MouseEvent | null = null;
  function cancel() {
    if (frame !== null) cancelAnimationFrame(frame);
    frame = null;
    latest = null;
  }
  function flush() {
    const move = latest;
    cancel();
    if (move) apply(move);
  }
  function onMove(move: MouseEvent) {
    latest = move;
    if (frame === null) frame = requestAnimationFrame(flush);
  }
  return { onMove, flush, cancel };
}

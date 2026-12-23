import type { Clip } from "../../../contracts/generated";

// Committed snapshots and optimistic edits replace the clips array. Weak keys
// let the entire index go when its corresponding snapshot is discarded.
const indexes = new WeakMap<readonly Clip[], ClipIndex>();
export function indexClips(clips: readonly Clip[]) {
  let index = indexes.get(clips);
  if (!index) {
    index = new ClipIndex(clips);
    indexes.set(clips, index);
  }
  return index;
}

class ClipIndex {
  readonly sorted: Clip[];
  readonly positions = new Map<string, number>();
  readonly sortedPositions = new Map<string, number>();
  private readonly ends: Float64Array;
  private readonly base: number;
  private readonly ordered: boolean;
  constructor(clips: readonly Clip[]) {
    clips.forEach((c, i) => this.positions.set(c.id, i));
    this.ordered = clips.every((c, i) => i === 0 || clips[i - 1].start_ms <= c.start_ms);
    this.sorted = [...clips];
    if (!this.ordered) this.sorted.sort((a, b) => a.start_ms - b.start_ms);
    this.sorted.forEach((c, i) => this.sortedPositions.set(c.id, i));
    let n = 1;
    while (n < clips.length) n *= 2;
    this.base = n;
    this.ends = new Float64Array(2 * n);
    for (let i = 0; i < clips.length; i++)
      this.ends[n + i] = this.sorted[i].start_ms + this.sorted[i].duration_ms;
    for (let i = n - 1; i > 0; i--) this.ends[i] = Math.max(this.ends[i * 2], this.ends[i * 2 + 1]);
  }

  // Closed range for prewarming and viewport overscan. The exact playhead
  // check below excludes the right endpoint of each clip.
  range(lo: number, hi: number) {
    const hits: number[] = [];
    const visit = (node: number, left: number, right: number) => {
      if (left >= this.sorted.length || this.sorted[left].start_ms > hi || this.ends[node] < lo)
        return;
      if (right - left === 1) {
        hits.push(left);
        return;
      }
      const mid = (left + right) >>> 1;
      visit(node * 2, left, mid);
      visit(node * 2 + 1, mid, right);
    };
    visit(1, 0, this.base);
    return hits;
  }

  visible(lo: number, hi: number, pinned: ReadonlySet<string> | null) {
    const hits = this.range(lo, hi);
    if (!pinned?.size) return hits;
    const result = new Set(hits);
    for (const id of pinned) {
      const pos = this.sortedPositions.get(id);
      if (pos !== undefined) result.add(pos);
    }
    return [...result].sort((a, b) => a - b);
  }

  overlapping(lo: number, hi: number) {
    const items = this.range(lo, hi).map((i) => this.sorted[i]);
    if (!this.ordered) items.sort((a, b) => this.positions.get(a.id)! - this.positions.get(b.id)!);
    return items;
  }
}

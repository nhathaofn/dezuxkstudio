// Scale the preview drawing buffer only. Never mutate project dimensions.
const scales = [1, 0.75, 0.5];
let pressure = false;
export function setRenderPressure(busy: boolean) {
  pressure = busy;
}
export class PreviewQuality {
  private level = 0;
  private slow = 0;
  private fast = 0;
  get scale() {
    return scales[this.level];
  }
  sample(fps: number, target: number, p95: number, width: number, height: number) {
    const goal = Math.max(1, Math.min(60, target));
    const overloaded =
      fps < goal * 0.85 ||
      p95 > 950 / goal ||
      (pressure && width * height > 1920 * 1080 && this.level === 0);
    const comfortable = !pressure && fps >= goal * 0.97 && p95 < 700 / goal;
    this.slow = overloaded ? this.slow + 1 : 0;
    this.fast = comfortable ? this.fast + 1 : 0;
    const old = this.level;
    if (
      this.slow >= 2 &&
      this.level + 1 < scales.length &&
      Math.min(width, height) * scales[this.level + 1] >= 480
    )
      this.level++;
    else if (this.fast >= 5 && this.level > 0) this.level--;
    if (this.level !== old) {
      this.fast = 0;
      this.slow = 0;
    }
    return this.level !== old;
  }
}

import { it, expect } from "vitest";
import { PreviewQuality, setRenderPressure } from "./previewQuality";
it("filters transient drops and recovers after sustained headroom", () => {
  const q = new PreviewQuality();
  const slow = () => q.sample(13, 30, 30, 1920, 1080);
  const fast = () => q.sample(60, 30, 2, 1920, 1080);
  slow();
  fast();
  expect(q.scale).toBe(1);
  slow();
  slow();
  expect(q.scale).toBe(0.75);
  slow();
  slow();
  expect(q.scale).toBe(0.5);
  for (let i = 0; i < 10; i++) fast();
  expect(q.scale).toBe(1);
});
it("preserves small projects under pressure", () => {
  const q = new PreviewQuality();
  setRenderPressure(true);
  try {
    for (let i = 0; i < 4; i++) q.sample(10, 30, 90, 640, 360);
    expect(q.scale).toBe(1);
    for (let i = 0; i < 2; i++) q.sample(60, 30, 3, 3840, 2160);
    expect(q.scale).toBe(0.75);
  } finally {
    setRenderPressure(false);
  }
});

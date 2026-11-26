export interface ParsedCubeLUT {
  title: string;
  size: number;
  domainMin: [number, number, number];
  domainMax: [number, number, number];
  /** RGBA8 row-major volume (Red varies fastest, then Green, then Blue) ready for WebGL2 texImage3D. */
  data: Uint8Array;
}

export function parseCubeLUT(rawText: string): ParsedCubeLUT {
  const cleanText = rawText.replace(/^\uFEFF/, "");
  const lines = cleanText.split(/\r?\n/);

  let title = "";
  let size = 0;
  let domainMin: [number, number, number] = [0, 0, 0];
  let domainMax: [number, number, number] = [1, 1, 1];
  const samples: number[] = [];

  for (const rawLine of lines) {
    const line = rawLine.trim();
    if (!line || line.startsWith("#")) continue;

    const parts = line.split(/\s+/);
    const kw = parts[0].toUpperCase();

    if (kw === "TITLE") {
      const rest = line.slice(parts[0].length).trim();
      title = rest.replace(/^["']|["']$/g, "");
      continue;
    }
    if (kw === "LUT_1D_SIZE") {
      throw new Error("1D .cube LUTs are not supported; expected LUT_3D_SIZE");
    }
    if (kw === "LUT_3D_SIZE") {
      if (parts.length < 2) throw new Error("Invalid LUT_3D_SIZE declaration");
      const n = Number.parseInt(parts[1], 10);
      if (!Number.isInteger(n) || n < 2 || n > 65) {
        throw new Error(`Invalid LUT_3D_SIZE "${parts[1]}" (expected integer 2..65)`);
      }
      size = n;
      continue;
    }
    if (kw === "DOMAIN_MIN" || kw === "DOMAIN_MAX") {
      if (parts.length < 4) throw new Error(`Invalid ${kw} declaration`);
      const vec: [number, number, number] = [
        Number.parseFloat(parts[1]),
        Number.parseFloat(parts[2]),
        Number.parseFloat(parts[3]),
      ];
      if (vec.some((v) => !Number.isFinite(v))) {
        throw new Error(`Non-finite value in ${kw}`);
      }
      if (kw === "DOMAIN_MIN") domainMin = vec;
      else domainMax = vec;
      continue;
    }
    if (kw === "LUT_3D_INPUT_RANGE") {
      if (parts.length === 3) {
        const minVal = Number.parseFloat(parts[1]);
        const maxVal = Number.parseFloat(parts[2]);
        if (!Number.isFinite(minVal) || !Number.isFinite(maxVal) || maxVal <= minVal) {
          throw new Error("Invalid LUT_3D_INPUT_RANGE values");
        }
        domainMin = [minVal, minVal, minVal];
        domainMax = [maxVal, maxVal, maxVal];
        continue;
      }
      if (parts.length >= 7) {
        const minVec: [number, number, number] = [
          Number.parseFloat(parts[1]),
          Number.parseFloat(parts[2]),
          Number.parseFloat(parts[3]),
        ];
        const maxVec: [number, number, number] = [
          Number.parseFloat(parts[4]),
          Number.parseFloat(parts[5]),
          Number.parseFloat(parts[6]),
        ];
        if (
          minVec.some((v) => !Number.isFinite(v)) ||
          maxVec.some((v) => !Number.isFinite(v)) ||
          maxVec.some((v, i) => v <= minVec[i])
        ) {
          throw new Error("Invalid LUT_3D_INPUT_RANGE values");
        }
        domainMin = minVec;
        domainMax = maxVec;
        continue;
      }
      throw new Error("Invalid LUT_3D_INPUT_RANGE declaration");
    }

    if (parts.length !== 3) {
      throw new Error(`Invalid .cube RGB sample row: "${line}"`);
    }
    const r = Number.parseFloat(parts[0]);
    const g = Number.parseFloat(parts[1]);
    const b = Number.parseFloat(parts[2]);
    if (!Number.isFinite(r) || !Number.isFinite(g) || !Number.isFinite(b)) {
      throw new Error(`Invalid numeric value in .cube row: "${line}"`);
    }
    samples.push(
      Math.max(0, Math.min(255, Math.round(r * 255))),
      Math.max(0, Math.min(255, Math.round(g * 255))),
      Math.max(0, Math.min(255, Math.round(b * 255))),
      255
    );
  }

  if (size <= 0) {
    throw new Error("Missing LUT_3D_SIZE declaration");
  }
  const expectedEntries = size * size * size;
  const actualEntries = samples.length / 4;
  if (actualEntries !== expectedEntries) {
    throw new Error(
      `Expected ${expectedEntries} LUT entries for size ${size}, got ${actualEntries}`
    );
  }

  return {
    title,
    size,
    domainMin,
    domainMax,
    data: Uint8Array.from(samples),
  };
}

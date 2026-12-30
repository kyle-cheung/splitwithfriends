/**
 * Edge refraction for Liquid Glass capsules (see `components/glass/GlassSurface.svelte`).
 *
 * Only Chromium renders SVG filters inside `backdrop-filter`. Safari accepts the syntax but drops the
 * whole effect, so `@supports` can't tell them apart and support is detected by engine instead.
 * Every other browser keeps the plain CSS glass.
 */

export interface GlassLens {
  width: number;
  height: number;
  /** Displacement map as a data URL: red = x offset, green = y offset, 128 = no offset. */
  mapUrl: string;
}

interface UserAgentBrand {
  brand: string;
}

export function supportsBackdropRefraction(): boolean {
  if (typeof navigator === 'undefined') return false;
  const brands = (navigator as Navigator & { userAgentData?: { brands?: UserAgentBrand[] } })
    .userAgentData?.brands;
  return brands?.some((b) => b.brand === 'Chromium') ?? false;
}

/** Builds a capsule-shaped lens that is flat in the middle and bends light across `bezel` px at the rim. */
export function createCapsuleLens(width: number, height: number, bezel: number): GlassLens | null {
  const w = Math.round(width);
  const h = Math.round(height);
  if (w < 1 || h < 1) return null;

  const canvas = document.createElement('canvas');
  canvas.width = w;
  canvas.height = h;
  const ctx = canvas.getContext('2d');
  if (!ctx) return null;

  const image = ctx.createImageData(w, h);
  const radius = h / 2;
  for (let y = 0; y < h; y++) {
    for (let x = 0; x < w; x++) {
      const px = x + 0.5;
      const py = y + 0.5;
      // Nearest point on the capsule's centre line gives the outward normal
      const cx = Math.min(Math.max(px, radius), w - radius);
      const dx = px - cx;
      const dy = py - radius;
      const fromAxis = Math.hypot(dx, dy) || 1;
      const depth = Math.min(1, Math.max(0, (radius - fromAxis) / bezel));
      const bend = (1 - depth) ** 2;
      const i = (y * w + x) * 4;
      image.data[i] = Math.round(128 - (dx / fromAxis) * bend * 127);
      image.data[i + 1] = Math.round(128 - (dy / fromAxis) * bend * 127);
      image.data[i + 2] = 128;
      image.data[i + 3] = 255;
    }
  }
  ctx.putImageData(image, 0, 0);
  return { width: w, height: h, mapUrl: canvas.toDataURL('image/png') };
}

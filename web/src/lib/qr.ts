import { encode } from 'uqr';

export interface QrSvgData {
  /** Total viewBox width/height in module units (including quiet zone). */
  size: number;
  /** Compact SVG path `d` string drawing all dark modules. */
  path: string;
}

/**
 * Encodes a URL/text string into an SVG path using `uqr` (ECC level M, 3-module quiet zone).
 */
export function qrToSvgPath(text: string, margin = 3): QrSvgData {
  const result = encode(text, { ecc: 'M', border: 0 });
  const parts: string[] = [];
  for (let y = 0; y < result.size; y++) {
    const row = result.data[y];
    let x = 0;
    while (x < result.size) {
      if (!row[x]) {
        x++;
        continue;
      }
      const start = x;
      while (x < result.size && row[x]) {
        x++;
      }
      parts.push(`M${start + margin} ${y + margin}h${x - start}v1h-${x - start}z`);
    }
  }
  return {
    size: result.size + margin * 2,
    path: parts.join(''),
  };
}

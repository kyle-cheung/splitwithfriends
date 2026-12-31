/**
 * Deterministic architectural map generators for the landing hero backdrop.
 *
 * Faithfully reproduces the Opus 5.6 cartography:
 * - Tokyo Yamanote map: real station coordinates gently projected so the
 *   Yamanote loop rings the right-side phone, with radiating rail lines,
 *   Imperial Palace radial parcels, parks, Sumida River, Tokyo Bay, and a
 *   looping subtle route pulse.
 * - Downtown night-out map: two rotated street grids meeting along a diagonal
 *   avenue, waterfront river + piers, squares, and a dotted evening route
 *   connecting Cocktails → Jazz → Ramen → Home.
 */

export const MAP_VIEWBOX = '-700 -550 1400 1100';
export const MAP_WIDTH = 1400;
export const MAP_HEIGHT = 1100;

/** `dinner` and `night` share the downtown streets; each adds its own pins. */
export type MapSceneId = 'dinner' | 'tokyo' | 'night';
export type Point = readonly [number, number];
export type TextAnchor = 'start' | 'middle' | 'end';

export interface MapFabricLayer {
  baseD: string;
  solidD: string;
}

export interface MapParkRect {
  x: number;
  y: number;
  width: number;
  height: number;
  rx: number;
  rotateDeg: number;
  cx: number;
  cy: number;
  fill: string;
  strokeOpacity: number;
}

export interface MapPulseTail {
  length: number;
  gap: number;
  opacity: number;
}

export interface MapRoutePulse {
  id: string;
  d: string;
  loop: boolean;
  durationSec: number;
  tails: readonly MapPulseTail[];
}

export interface TokyoStationDot {
  key: string;
  x: number;
  y: number;
  r: number;
  major: boolean;
}

export interface TokyoStationLabel {
  key: string;
  name: string;
  jp: string;
  x: number;
  y: number;
  jpY: number;
  textAnchor: TextAnchor;
}

export interface TokyoMapData {
  viewBox: string;
  fabric: MapFabricLayer;
  roadsD: string;
  parks: readonly MapParkRect[];
  riverD: string;
  coastD: string;
  bayD: string;
  bayClipId: string;
  swellD: string;
  railLinesD: string;
  loopD: string;
  stations: readonly TokyoStationDot[];
  labels: readonly TokyoStationLabel[];
  pulse: MapRoutePulse;
}

export interface DowntownStop {
  name: string;
  time: string;
  cx: number;
  cy: number;
  labelX: number;
  labelY: number;
  timeY: number;
  textAnchor: TextAnchor;
}

export interface DowntownMapData {
  viewBox: string;
  upperClipId: string;
  lowerClipId: string;
  upperClipD: string;
  lowerClipD: string;
  upperFabric: MapFabricLayer;
  lowerFabric: MapFabricLayer;
  avenueD: string;
  squares: readonly MapParkRect[];
  riverD: string;
  waterFillD: string;
  piersD: string;
  routeD: string;
  stops: readonly DowntownStop[];
  /** Friday dinner's one pin, on the same streets as the night route. */
  dinnerStop: DowntownStop;
  pulse: MapRoutePulse;
}

export interface RenderedMapSvg {
  viewBox: string;
  baseMarkup: string;
  pulseMarkup: string;
}

/* ── Geometry & deterministic PRNG primitives ─────────────────────────── */

function createRng(seed: number): () => number {
  let state = seed;
  return () => {
    state = (state * 16807) % 2147483647;
    return state / 2147483647;
  };
}

function f1(n: number): string {
  return n.toFixed(1);
}

function polylineD(pts: readonly Point[]): string {
  return 'M' + pts.map((p) => `${f1(p[0])} ${f1(p[1])}`).join('L');
}

/** Catmull–Rom spline converted to SVG cubic Bezier path. */
function curveD(pts: readonly Point[], closed = false): string {
  const n = pts.length;
  const at = (i: number): Point =>
    closed ? pts[((i % n) + n) % n] : pts[Math.max(0, Math.min(n - 1, i))];

  let d = `M${f1(pts[0][0])} ${f1(pts[0][1])}`;
  const segCount = closed ? n : n - 1;
  for (let i = 0; i < segCount; i++) {
    const a = at(i - 1);
    const b = at(i);
    const c = at(i + 1);
    const e = at(i + 2);
    const c1x = b[0] + (c[0] - a[0]) / 6;
    const c1y = b[1] + (c[1] - a[1]) / 6;
    const c2x = c[0] - (e[0] - b[0]) / 6;
    const c2y = c[1] - (e[1] - b[1]) / 6;
    d += `C${f1(c1x)} ${f1(c1y)} ${f1(c2x)} ${f1(c2y)} ${f1(c[0])} ${f1(c[1])}`;
  }
  return d + (closed ? 'Z' : '');
}

/** Rounded-corner polyline path (for crisp downtown route turns). */
function roundedD(pts: readonly Point[], radius: number): string {
  let d = `M${f1(pts[0][0])} ${f1(pts[0][1])}`;
  const pull = (u: Point, v: Point): Point => {
    const len = Math.hypot(v[0] - u[0], v[1] - u[1]);
    if (len === 0) return u;
    const k = Math.min(radius, len / 2) / len;
    return [u[0] + (v[0] - u[0]) * k, u[1] + (v[1] - u[1]) * k];
  };
  for (let i = 1; i < pts.length - 1; i++) {
    const a = pts[i - 1];
    const b = pts[i];
    const c = pts[i + 1];
    const s = pull(b, a);
    const e = pull(b, c);
    d += `L${f1(s[0])} ${f1(s[1])}Q${f1(b[0])} ${f1(b[1])} ${f1(e[0])} ${f1(e[1])}`;
  }
  const last = pts[pts.length - 1];
  return `${d}L${f1(last[0])} ${f1(last[1])}`;
}

function polygonArea(poly: readonly Point[]): number {
  let acc = 0;
  for (let i = 0; i < poly.length; i++) {
    const v = poly[i];
    const w = poly[(i + 1) % poly.length];
    acc += v[0] * w[1] - w[0] * v[1];
  }
  return Math.abs(acc) / 2;
}

/** Recursively cut a parcel across its longest side until it reaches block scale. */
function subdivideParcels(
  poly: readonly Point[],
  minArea: number,
  rnd: () => number,
  out: Point[][],
): void {
  if (polygonArea(poly) < minArea * (0.65 + rnd() * 1.1)) {
    out.push([...poly]);
    return;
  }

  let bestIdx = 0;
  let bestLen = 0;
  for (let i = 0; i < poly.length; i++) {
    const v = poly[i];
    const w = poly[(i + 1) % poly.length];
    const len = Math.hypot(w[0] - v[0], w[1] - v[1]);
    if (len > bestLen) {
      bestLen = len;
      bestIdx = i;
    }
  }

  const v = poly[bestIdx];
  const w = poly[(bestIdx + 1) % poly.length];
  const t = 0.4 + rnd() * 0.2;
  const origin: Point = [v[0] + (w[0] - v[0]) * t, v[1] + (w[1] - v[1]) * t];
  const normal: Point = [(w[0] - v[0]) / bestLen, (w[1] - v[1]) / bestLen];
  const side = (q: Point): number => (q[0] - origin[0]) * normal[0] + (q[1] - origin[1]) * normal[1];

  const left: Point[] = [];
  const right: Point[] = [];
  for (let i = 0; i < poly.length; i++) {
    const q = poly[i];
    const z = poly[(i + 1) % poly.length];
    const s = side(q);
    const e = side(z);
    (s <= 0 ? left : right).push(q);
    if (s * e < 0) {
      const k = s / (s - e);
      const mid: Point = [q[0] + (z[0] - q[0]) * k, q[1] + (z[1] - q[1]) * k];
      left.push(mid);
      right.push(mid);
    }
  }

  if (left.length < 3 || right.length < 3) {
    out.push([...poly]);
    return;
  }
  subdivideParcels(left, minArea, rnd, out);
  subdivideParcels(right, minArea, rnd, out);
}

function insetPolygon(poly: readonly Point[], gap: number): Point[] {
  let cx = 0;
  let cy = 0;
  for (const v of poly) {
    cx += v[0];
    cy += v[1];
  }
  cx /= poly.length;
  cy /= poly.length;

  return poly.map((v) => {
    const len = Math.hypot(v[0] - cx, v[1] - cy);
    const k = len > 0 ? Math.max(0, 1 - gap / len) : 0;
    return [cx + (v[0] - cx) * k, cy + (v[1] - cy) * k];
  });
}

function buildFabric(cells: readonly Point[][], rnd: () => number, gap: number): MapFabricLayer {
  let baseD = '';
  let solidD = '';
  for (const cell of cells) {
    const d = polylineD(insetPolygon(cell, gap)) + 'Z';
    baseD += d;
    if (rnd() < 0.13) {
      solidD += d;
    }
  }
  return { baseD, solidD };
}

function buildPulseSpec(id: string, d: string, loop: boolean, durationSec: number): MapRoutePulse {
  const rawTails: readonly [number, number][] = [
    [70, 0.16],
    [36, 0.26],
    [13, 0.5],
  ];
  return {
    id,
    d,
    loop,
    durationSec,
    tails: rawTails.map(([length, opacity]) => ({
      length,
      gap: loop ? 1000 - length : 3000,
      opacity,
    })),
  };
}

/* ── Tokyo Yamanote map ───────────────────────────────────────────────── */

const TOKYO_STATION_COORDS = {
  Tokyo: [35.6812, 139.7671],
  Kanda: [35.6918, 139.7709],
  Akihabara: [35.6984, 139.7731],
  Okachimachi: [35.7075, 139.7748],
  Ueno: [35.7138, 139.7773],
  Uguisudani: [35.7213, 139.778],
  Nippori: [35.7278, 139.771],
  NNippori: [35.732, 139.7669],
  Tabata: [35.7381, 139.7608],
  Komagome: [35.7365, 139.747],
  Sugamo: [35.7335, 139.7394],
  Otsuka: [35.7318, 139.729],
  Ikebukuro: [35.7295, 139.7109],
  Mejiro: [35.7212, 139.7066],
  Baba: [35.7126, 139.7038],
  ShinOkubo: [35.7013, 139.7],
  Shinjuku: [35.6896, 139.7006],
  Yoyogi: [35.6831, 139.702],
  Harajuku: [35.6702, 139.7027],
  Shibuya: [35.658, 139.7016],
  Ebisu: [35.6467, 139.7101],
  Meguro: [35.634, 139.7158],
  Gotanda: [35.6262, 139.7236],
  Osaki: [35.6197, 139.7286],
  Shinagawa: [35.6285, 139.7388],
  Takanawa: [35.6355, 139.7407],
  Tamachi: [35.6457, 139.7476],
  Hamamatsucho: [35.6554, 139.7571],
  Shimbashi: [35.6663, 139.7583],
  Yurakucho: [35.6749, 139.7628],
} as const;

type TokyoStationKey = keyof typeof TOKYO_STATION_COORDS;

const MAJOR_TOKYO_STATIONS = new Set<string>([
  'Shinjuku',
  'Shibuya',
  'Ueno',
  'Tokyo',
  'Ikebukuro',
]);

/** Project WGS84 lat/lon so the Yamanote loop gently frames the right-hand phone. */
function projectTokyo(lat: number, lon: number): Point {
  return [(lon - 139.737) * 7000, (35.679 - lat) * 5900];
}

let cachedTokyo: TokyoMapData | null = null;

export function getTokyoMapData(): TokyoMapData {
  if (cachedTokyo) return cachedTokyo;

  const rnd = createRng(4127);

  const stationEntries = (
    Object.entries(TOKYO_STATION_COORDS) as [TokyoStationKey, readonly [number, number]][]
  ).map(([key, [lat, lon]]) => [key, projectTokyo(lat, lon)] as const);

  const projected: Record<TokyoStationKey, Point> = Object.fromEntries(stationEntries) as Record<
    TokyoStationKey,
    Point
  >;

  const loopD = curveD(
    stationEntries.map(([, p]) => p),
    true,
  );

  type Waypoint = TokyoStationKey | readonly [number, number];
  const resolveLine = (pts: readonly Waypoint[]): Point[] =>
    pts.map((p) => (typeof p === 'string' ? projected[p] : projectTokyo(p[0], p[1])));

  const railSpecs: readonly (readonly Waypoint[])[] = [
    ['Shinjuku', [35.686, 139.73], [35.6995, 139.7447], [35.699, 139.765], 'Kanda', 'Tokyo'],
    [[35.7056, 139.6657], [35.7063, 139.683], [35.7007, 139.697], 'Shinjuku'],
    [
      'Shibuya',
      [35.665, 139.712],
      [35.6727, 139.724],
      [35.67, 139.75],
      'Shimbashi',
      [35.6717, 139.765],
      [35.682, 139.774],
      'Kanda',
      'Ueno',
      [35.711, 139.798],
    ],
    [
      'Ikebukuro',
      [35.717, 139.737],
      [35.707, 139.751],
      [35.6847, 139.766],
      [35.6717, 139.765],
      [35.673, 139.751],
      [35.686, 139.73],
      'Shinjuku',
      [35.697, 139.683],
      [35.7045, 139.62],
    ],
    ['Shibuya', [35.648, 139.703], [35.644, 139.699], [35.6287, 139.685], [35.607, 139.669]],
    ['Shibuya', [35.6505, 139.684], [35.6435, 139.67], [35.63, 139.64]],
    ['Shibuya', [35.658, 139.684], [35.6615, 139.667], [35.668, 139.64]],
    ['Shinjuku', [35.669, 139.68], [35.6615, 139.667], [35.651, 139.64]],
    ['Akihabara', [35.696, 139.793], [35.697, 139.82]],
    ['Nippori', [35.733, 139.777], [35.7497, 139.805]],
    ['Tabata', [35.752, 139.738], [35.778, 139.721]],
    ['Ikebukuro', [35.737, 139.683], [35.7375, 139.654]],
    ['Ikebukuro', [35.745, 139.72], [35.777, 139.7]],
    ['Baba', [35.716, 139.69], [35.726, 139.665]],
    ['Osaki', [35.605, 139.725], [35.59, 139.72]],
    ['Shinagawa', [35.607, 139.742], [35.588, 139.738]],
    [
      [35.644, 139.699],
      'Ebisu',
      [35.647, 139.722],
      [35.663, 139.731],
      [35.669, 139.767],
      [35.686, 139.782],
      'Ueno',
      [35.7497, 139.805],
    ],
  ];

  const railLinesD = railSpecs.map((spec) => curveD(resolveLine(spec))).join('');

  // Rings and radials around the Imperial Palace, recursively cut into city blocks.
  const palace = projectTokyo(35.685, 139.753);
  const rings = [0, 74, 140, 214, 300, 396, 506, 640, 800];
  const spokeCount = 19;
  const cells: Point[][] = [];

  const ringPoint = (r: number, a: number): Point => {
    const wobble = 1 + 0.05 * Math.sin(a * 3 + r / 90);
    return [
      palace[0] + Math.cos(a + r / 2600) * r * wobble,
      palace[1] + Math.sin(a + r / 2600) * r * wobble * 0.97,
    ];
  };

  const angles = Array.from(
    { length: spokeCount },
    (_, i) => ((i + (rnd() - 0.5) * 0.42) / spokeCount) * Math.PI * 2,
  );

  for (let i = 0; i < spokeCount; i++) {
    for (let j = 1; j < rings.length - 1; j++) {
      const a = angles[i];
      const b = i === spokeCount - 1 ? angles[0] + Math.PI * 2 : angles[i + 1];
      subdivideParcels(
        [
          ringPoint(rings[j], a),
          ringPoint(rings[j + 1], a),
          ringPoint(rings[j + 1], b),
          ringPoint(rings[j], b),
        ],
        430,
        rnd,
        cells,
      );
    }
  }

  const visibleCells = cells.filter(
    (p) => p[0][0] > -640 && p[0][0] < 560 && Math.abs(p[0][1]) < 520,
  );
  const fabric = buildFabric(visibleCells, rnd, 1.5);

  const coastPoints = (
    [
      [35.664, 139.7725],
      [35.6595, 139.7655],
      [35.652, 139.7605],
      [35.643, 139.7575],
      [35.6345, 139.7535],
      [35.626, 139.7475],
      [35.612, 139.749],
      [35.59, 139.747],
    ] as const
  ).map(([lat, lon]) => projectTokyo(lat, lon));

  const coastD = curveD(coastPoints);
  const bayD = `${coastD}L700 520L700 60L${f1(coastPoints[0][0] + 26)} ${f1(coastPoints[0][1] - 22)}Z`;

  const riverD = curveD(
    (
      [
        [35.76, 139.808],
        [35.735, 139.808],
        [35.711, 139.7995],
        [35.697, 139.7885],
        [35.683, 139.7875],
        [35.672, 139.7825],
        [35.664, 139.7755],
      ] as const
    ).map(([lat, lon]) => projectTokyo(lat, lon)),
  );

  let swellD = '';
  for (let y = 90; y < 520; y += 9) {
    swellD += `M120 ${y}q14 -2.6 28 0t28 0t28 0t28 0t28 0t28 0t28 0t28 0t28 0t28 0t28 0`;
  }

  const makePark = (
    lat: number,
    lon: number,
    width: number,
    height: number,
    rotateDeg: number,
  ): MapParkRect => {
    const [cx, cy] = projectTokyo(lat, lon);
    return {
      x: cx - width / 2,
      y: cy - height / 2,
      width,
      height,
      rx: 9,
      rotateDeg,
      cx,
      cy,
      fill: '#e3e8e5',
      strokeOpacity: 0.08,
    };
  };

  const parks: MapParkRect[] = [
    makePark(35.6715, 139.6955, 66, 74, 12),
    makePark(35.6852, 139.71, 60, 34, -6),
    makePark(35.7158, 139.7722, 30, 62, 14),
  ];

  const roadsD =
    [1, 3, 5]
      .map((j) =>
        polylineD(
          Array.from({ length: 73 }, (_, i) => ringPoint(rings[j + 1], (i / 72) * Math.PI * 2)),
        ),
      )
      .join('') +
    angles
      .filter((_, i) => i % 2 === 1)
      .map((a) => polylineD([ringPoint(80, a), ringPoint(300, a), ringPoint(800, a)]))
      .join('');

  const stations: TokyoStationDot[] = stationEntries.map(([key, p]) => {
    const major = MAJOR_TOKYO_STATIONS.has(key);
    return {
      key,
      x: p[0],
      y: p[1],
      r: major ? 4 : 2.3,
      major,
    };
  });

  const makeLabel = (
    key: TokyoStationKey,
    name: string,
    jp: string,
    dx: number,
    dy: number,
    textAnchor: TextAnchor = 'start',
  ): TokyoStationLabel => {
    const [x, y] = projected[key];
    return {
      key,
      name,
      jp,
      x: x + dx,
      y: y + dy,
      jpY: y + dy + 11,
      textAnchor,
    };
  };

  const labels: TokyoStationLabel[] = [
    makeLabel('Shinjuku', 'Shinjuku', '新宿', 9, -1),
    makeLabel('Shibuya', 'Shibuya', '渋谷', 9, -2),
    makeLabel('Ueno', 'Ueno', '上野', -9, -1, 'end'),
    makeLabel('Tokyo', 'Tokyo', '東京', 10, 2),
    makeLabel('Ikebukuro', 'Ikebukuro', '池袋', -9, -4, 'end'),
  ];

  cachedTokyo = {
    viewBox: MAP_VIEWBOX,
    fabric,
    roadsD,
    parks,
    riverD,
    coastD,
    bayD,
    bayClipId: 'landing-tokyo-bay-clip',
    swellD,
    railLinesD,
    loopD,
    stations,
    labels,
    pulse: buildPulseSpec('landing-pulse-tokyo', loopD, true, 40),
  };
  return cachedTokyo;
}

/* ── Downtown night-out map ───────────────────────────────────────────── */

let cachedDowntown: DowntownMapData | null = null;

export function getDowntownMapData(): DowntownMapData {
  if (cachedDowntown) return cachedDowntown;

  const rnd = createRng(9241);
  const angleUpper = -0.2;
  const angleLower = 0.1;

  const rotate = (x: number, y: number, a: number, oy = 0): Point => [
    x * Math.cos(a) - y * Math.sin(a),
    x * Math.sin(a) + y * Math.cos(a) + oy,
  ];

  const buildGrid = (
    angle: number,
    ax: number,
    sy: number,
    y0: number,
    y1: number,
    minArea: number,
    oy: number,
  ): Point[][] => {
    const out: Point[][] = [];
    for (let i = -9; i < 9; i++) {
      for (let y = y0; y < y1; y += sy) {
        subdivideParcels(
          [
            rotate(i * ax, y, angle, oy),
            rotate((i + 1) * ax, y, angle, oy),
            rotate((i + 1) * ax, y + sy, angle, oy),
            rotate(i * ax, y + sy, angle, oy),
          ],
          minArea,
          rnd,
          out,
        );
      }
    }
    return out;
  };

  const upperCells = buildGrid(angleUpper, 84, 31, -651, 155, 900, 0);
  const lowerCells = buildGrid(angleLower, 62, 38, -62, 480, 640, 196);

  const upperFabric = buildFabric(upperCells, rnd, 1.9);
  const lowerFabric = buildFabric(lowerCells, rnd, 1.7);

  const cutY = (x: number): number => 170 - (x + 700) * 0.035;
  const upperClipD = `M-700 -560H700V${f1(cutY(700))}L-700 ${f1(cutY(-700))}Z`;
  const lowerClipD = `M-700 ${f1(cutY(-700) + 9)}L700 ${f1(cutY(700) + 9)}V560H-700Z`;

  const gridPt = (i: number, j: number): Point => rotate(i * 84, j * 31, angleUpper);

  const avenueD = curveD([
    [-420, -560],
    [-262, -250],
    [-120, 30],
    [-20, 300],
    [40, 560],
  ]);

  const riverD = curveD([
    [262, -560],
    [300, -380],
    [318, -190],
    [352, -20],
    [338, 160],
    [300, 330],
    [262, 560],
  ]);
  const waterFillD = `${riverD}L760 560L760 -560Z`;

  let piersD = '';
  for (let y = -330; y < 420; y += 47) {
    const x = 322 + 18 * Math.sin((y + 200) / 160);
    piersD += `M${f1(x)} ${y}l26 5l-1.5 8l-26 -5z`;
  }

  const routePts: Point[] = [
    gridPt(-3, 7),
    gridPt(-3, -2),
    gridPt(-3, -8),
    gridPt(2, -8),
    gridPt(2, -4),
    gridPt(3, -4),
    gridPt(3, 5),
    gridPt(3, 7),
  ];
  const routeD = roundedD(routePts, 9);

  const makeStop = (
    p: Point,
    name: string,
    time: string,
    dx: number,
    dy: number,
    textAnchor: TextAnchor = 'start',
  ): DowntownStop => ({
    name,
    time,
    cx: p[0],
    cy: p[1],
    labelX: p[0] + dx,
    labelY: p[1] + dy,
    timeY: p[1] + dy + 11,
    textAnchor,
  });

  const stops: DowntownStop[] = [
    makeStop(routePts[0], 'Cocktails', '8:40', -10, 0, 'end'),
    makeStop(gridPt(-3, -4), 'Jazz', '10:15', 10, 0, 'start'),
    makeStop(gridPt(3, -2), 'Ramen', '12:05', 10, 0, 'start'),
    makeStop(routePts[routePts.length - 1], 'Home', '1:20', -10, 0, 'end'),
  ];

  const makeSquare = (p: Point, width: number, height: number): MapParkRect => ({
    x: p[0] - width / 2,
    y: p[1] - height / 2,
    width,
    height,
    rx: 5,
    rotateDeg: (angleUpper * 180) / Math.PI,
    cx: p[0],
    cy: p[1],
    fill: '#e8eae5',
    strokeOpacity: 0.09,
  });

  const squares: MapParkRect[] = [
    makeSquare(rotate(-294, -108.5, angleUpper), 78, 56),
    makeSquare(rotate(210, 46.5, angleUpper), 78, 25),
  ];

  cachedDowntown = {
    viewBox: MAP_VIEWBOX,
    upperClipId: 'landing-downtown-upper-clip',
    lowerClipId: 'landing-downtown-lower-clip',
    upperClipD,
    lowerClipD,
    upperFabric,
    lowerFabric,
    avenueD,
    squares,
    riverD,
    waterFillD,
    piersD,
    routeD,
    stops,
    dinnerStop: makeStop(gridPt(-3, -4), 'Trattoria Rosa', 'Fri 7:30', 10, 0, 'start'),
    pulse: buildPulseSpec('landing-pulse-night', routeD, false, 22),
  };
  return cachedDowntown;
}

/* ── Optional SVG markup helpers (same structured data, zero duplication) ─ */

const INK_ATTRS = 'stroke="#111827" fill="none" stroke-linecap="round" stroke-linejoin="round"';

function renderPulseMarkup(pulse: MapRoutePulse): string {
  const timing = `dur="${pulse.durationSec}s" repeatCount="indefinite"`;
  const tails = pulse.tails
    .map(
      (tail) =>
        `<path d="${pulse.d}" ${INK_ATTRS} pathLength="1000" stroke-width="2" stroke-opacity="${tail.opacity}" stroke-dasharray="${tail.length} ${tail.gap}"><animate attributeName="stroke-dashoffset" from="${tail.length}" to="${tail.length - 1000}" ${timing}/></path>`,
    )
    .join('');

  return `<path id="${pulse.id}" d="${pulse.d}" fill="none"/>${tails}<g><circle r="9" fill="#111827" fill-opacity=".07"><animate attributeName="r" values="6;12;6" dur="3s" repeatCount="indefinite"/></circle><circle r="3.6" fill="#fff" stroke="#111827" stroke-opacity=".7" stroke-width="1.5"/><animateMotion ${timing}><mpath href="#${pulse.id}"/></animateMotion></g>`;
}

function renderFabricMarkup(layer: MapFabricLayer): string {
  return `<path d="${layer.baseD}" fill="#fff" fill-opacity=".42" stroke="#111827" stroke-opacity=".085" stroke-width=".6"/><path d="${layer.solidD}" fill="#111827" fill-opacity=".03"/>`;
}

function renderParkMarkup(park: MapParkRect): string {
  return `<rect x="${f1(park.x)}" y="${f1(park.y)}" width="${park.width}" height="${park.height}" rx="${park.rx}" transform="rotate(${f1(park.rotateDeg)} ${f1(park.cx)} ${f1(park.cy)})" fill="${park.fill}" stroke="#111827" stroke-opacity="${park.strokeOpacity}" stroke-width=".6"/>`;
}

export function renderTokyoMapSvg(): RenderedMapSvg {
  const m = getTokyoMapData();
  const parksMarkup = m.parks.map(renderParkMarkup).join('');
  const dotsMarkup = m.stations
    .map(
      (s) =>
        `<circle cx="${f1(s.x)}" cy="${f1(s.y)}" r="${s.r}" fill="#f6f7f9" stroke="#111827" stroke-opacity="${s.major ? 0.55 : 0.36}" stroke-width="${s.major ? 1.4 : 1}"/>`,
    )
    .join('');
  const labelsMarkup = m.labels
    .map(
      (l) =>
        `<text x="${f1(l.x)}" y="${f1(l.y)}" text-anchor="${l.textAnchor}">${l.name}</text><text class="jp" x="${f1(l.x)}" y="${f1(l.jpY)}" text-anchor="${l.textAnchor}">${l.jp}</text>`,
    )
    .join('');

  return {
    viewBox: m.viewBox,
    baseMarkup: `${renderFabricMarkup(m.fabric)}<path d="${m.roadsD}" ${INK_ATTRS} style="stroke:#eef0f3" stroke-width="4"/><path d="${m.roadsD}" ${INK_ATTRS} stroke-opacity=".07" stroke-width=".7"/>${parksMarkup}<path d="${m.riverD}" ${INK_ATTRS} style="stroke:#dfe4ea" stroke-width="17"/><path d="${m.bayD}" fill="#e1e6eb"/><clipPath id="${m.bayClipId}"><path d="${m.bayD}"/></clipPath><path d="${m.swellD}" clip-path="url(#${m.bayClipId})" ${INK_ATTRS} stroke-opacity=".07" stroke-width=".7"/><path d="${m.coastD}" ${INK_ATTRS} stroke-opacity=".2" stroke-width=".8"/><path d="${m.railLinesD}" ${INK_ATTRS} style="stroke:#eef0f3" stroke-width="3.4"/><path d="${m.railLinesD}" ${INK_ATTRS} stroke-opacity=".2" stroke-width="1"/><path d="${m.loopD}" ${INK_ATTRS} style="stroke:#f6f7f9" stroke-width="7"/><path d="${m.loopD}" ${INK_ATTRS} stroke-opacity=".34" stroke-width="3.4"/><path d="${m.loopD}" ${INK_ATTRS} style="stroke:#f6f7f9" stroke-width="1.5"/>${dotsMarkup}${labelsMarkup}`,
    pulseMarkup: renderPulseMarkup(m.pulse),
  };
}

export function renderDowntownMapSvg(): RenderedMapSvg {
  const m = getDowntownMapData();
  const squaresMarkup = m.squares.map(renderParkMarkup).join('');
  const stopsMarkup = m.stops
    .map(
      (s) =>
        `<circle cx="${f1(s.cx)}" cy="${f1(s.cy)}" r="4.2" fill="#f8f7f6" stroke="#111827" stroke-opacity=".6" stroke-width="1.4"/><text x="${f1(s.labelX)}" y="${f1(s.labelY)}" text-anchor="${s.textAnchor}">${s.name}</text><text x="${f1(s.labelX)}" y="${f1(s.timeY)}" text-anchor="${s.textAnchor}" style="fill-opacity:.4">${s.time}</text>`,
    )
    .join('');

  return {
    viewBox: m.viewBox,
    baseMarkup: `<clipPath id="${m.upperClipId}"><path d="${m.upperClipD}"/></clipPath><clipPath id="${m.lowerClipId}"><path d="${m.lowerClipD}"/></clipPath><g clip-path="url(#${m.upperClipId})">${renderFabricMarkup(m.upperFabric)}</g><g clip-path="url(#${m.lowerClipId})">${renderFabricMarkup(m.lowerFabric)}</g><path d="${m.avenueD}" ${INK_ATTRS} style="stroke:#f1f0f0" stroke-width="9"/><path d="${m.avenueD}" ${INK_ATTRS} stroke-opacity=".1" stroke-width=".8"/>${squaresMarkup}<path d="${m.waterFillD}" fill="#e4e7ee"/><path d="${m.piersD}" fill="#f1f1f2" stroke="#111827" stroke-opacity=".16" stroke-width=".6"/><path d="${m.riverD}" ${INK_ATTRS} stroke-opacity=".2" stroke-width=".9"/><path d="${m.routeD}" ${INK_ATTRS} style="stroke:#f8f7f6" stroke-width="7"/><path d="${m.routeD}" ${INK_ATTRS} stroke-opacity=".36" stroke-width="1.5" stroke-dasharray="1 5"/>${stopsMarkup}`,
    pulseMarkup: renderPulseMarkup(m.pulse),
  };
}

export function prefersReducedMotion(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
    return false;
  }
  return window.matchMedia('(prefers-reduced-motion: reduce)').matches;
}

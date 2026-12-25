import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { inflateSync } from 'node:zlib';
import { Resvg, initWasm } from '@resvg/resvg-wasm';
import bidiFactory from 'bidi-js';
import * as hb from 'harfbuzzjs';
import { wordmarks } from './wordmark.ts';

export type Lang = 'en' | 'ar';

export type Card = {
  lang: Lang;
  title: string;
  kicker?: string;
  body?: string;
  address: string;
};

const require = createRequire(createRequire(import.meta.url).resolve('@fidraq/brand/package.json'));
const width = 1200;
const height = 630;
const pixelScale = 2;
export const cardWidth = width * pixelScale;
export const cardHeight = height * pixelScale;
const edge = 80;
const dot = 150;
const room = width - edge * 2;
const titleSizes = [76, 68, 60, 54, 48];
const titleLines = 3;
const bidi = bidiFactory();

const tokens = readFileSync(require.resolve('@fidraq/brand/tokens.css'), 'utf8');

function token(name: string): string {
  const value = tokens.match(new RegExp(`--fd-${name}: (#[0-9a-fA-F]{6});`))?.[1];
  if (!value) throw new Error(`packages/brand/tokens.css has no plain colour for --fd-${name}, which the share cards need`);
  return value;
}

function sfnt(woff: Buffer, name: string): Uint8Array {
  if (woff.toString('latin1', 0, 4) !== 'wOFF') throw new Error(`the share card font ${name} is not a WOFF file`);
  const flavor = woff.readUInt32BE(4);
  const count = woff.readUInt16BE(12);
  const tables = Array.from({ length: count }, (_, i) => {
    const at = 44 + i * 20;
    const offset = woff.readUInt32BE(at + 4);
    const packed = woff.readUInt32BE(at + 8);
    const size = woff.readUInt32BE(at + 12);
    const raw = woff.subarray(offset, offset + packed);
    return { tag: woff.readUInt32BE(at), checksum: woff.readUInt32BE(at + 16), data: packed < size ? inflateSync(raw) : raw };
  });
  const power = 2 ** Math.floor(Math.log2(count));
  const head = 12 + count * 16;
  const total = tables.reduce((sum, t) => sum + Math.ceil(t.data.length / 4) * 4, head);
  const out = Buffer.alloc(total);
  out.writeUInt32BE(flavor, 0);
  out.writeUInt16BE(count, 4);
  out.writeUInt16BE(power * 16, 6);
  out.writeUInt16BE(Math.log2(power), 8);
  out.writeUInt16BE(count * 16 - power * 16, 10);
  let offset = head;
  tables.forEach((t, i) => {
    const at = 12 + i * 16;
    out.writeUInt32BE(t.tag, at);
    out.writeUInt32BE(t.checksum, at + 4);
    out.writeUInt32BE(offset, at + 8);
    out.writeUInt32BE(t.data.length, at + 12);
    t.data.copy(out, offset);
    offset += Math.ceil(t.data.length / 4) * 4;
  });
  return out;
}

type Face = { font: hb.Font; upem: number; paths: Map<number, string> };

function face(pkg: string, file: string): Face {
  const f = new hb.Face(new hb.Blob(sfnt(readFileSync(require.resolve(`${pkg}/files/${file}`)), `${pkg}/files/${file}`)));
  return { font: new hb.Font(f), upem: f.upem, paths: new Map() };
}

type Weight = 500 | 600;

const faces: Record<'latin' | 'arabic', Record<Weight, Face>> = {
  latin: {
    500: face('@fontsource/ibm-plex-sans', 'ibm-plex-sans-latin-500-normal.woff'),
    600: face('@fontsource/ibm-plex-sans', 'ibm-plex-sans-latin-600-normal.woff'),
  },
  arabic: {
    500: face('@fontsource/ibm-plex-sans-arabic', 'ibm-plex-sans-arabic-arabic-500-normal.woff'),
    600: face('@fontsource/ibm-plex-sans-arabic', 'ibm-plex-sans-arabic-arabic-600-normal.woff'),
  },
};

let raster: Promise<void> | undefined;

function setup(): Promise<void> {
  raster ??= initWasm(readFileSync(require.resolve('@resvg/resvg-wasm/index_bg.wasm')));
  return raster;
}

type Style = { size: number; weight: Weight; lang: Lang; tracking: boolean; arabicScale: number };

type Glyph = { face: Face; id: number; x: number; y: number; scale: number };

type Shaped = { glyphs: Glyph[]; width: number };

const graphemes = new Intl.Segmenter('en', { granularity: 'grapheme' });
const ignorable = /^\p{Default_Ignorable_Code_Point}$/u;

export type Piece = { text: string; arabic: boolean; level: number };

function arabicFace(grapheme: string): boolean {
  const first = grapheme.codePointAt(0) ?? 0;
  return faces.arabic[500].font.nominalGlyph(first) !== undefined && faces.latin[500].font.nominalGlyph(first) === undefined;
}

function undrawable(value: string): string | undefined {
  for (const ch of value) {
    const code = ch.codePointAt(0) ?? 0;
    if (ignorable.test(ch)) continue;
    if (faces.arabic[500].font.nominalGlyph(code) === undefined && faces.latin[500].font.nominalGlyph(code) === undefined) return ch;
  }
  return undefined;
}

export function itemize(value: string, rtl: boolean): Piece[] {
  const levels = bidi.getEmbeddingLevels(value, rtl ? 'rtl' : 'ltr');
  const order = Array.from({ length: value.length }, (_, i) => i);
  const visual = order.slice();
  for (const [from, to] of bidi.getReorderSegments(value, levels)) order.splice(from, to - from + 1, ...order.slice(from, to + 1).toReversed());
  order.forEach((logical, position) => {
    visual[logical] = position;
  });
  const logical: (Piece & { at: number })[] = [];
  let index = 0;
  for (const { segment } of graphemes.segment(value)) {
    const level = levels.levels[index] ?? (rtl ? 1 : 0);
    const arabic = arabicFace(segment);
    const last = logical.at(-1);
    if (last && last.level === level && last.arabic === arabic) last.text += segment;
    else logical.push({ text: segment, arabic, level, at: index });
    index += segment.length;
  }
  return logical
    .map((piece) => ({ piece, position: Math.min(...Array.from({ length: piece.text.length }, (_, i) => visual[piece.at + i] ?? 0)) }))
    .toSorted((a, b) => a.position - b.position)
    .map(({ piece }) => ({ text: piece.text, arabic: piece.arabic, level: piece.level }));
}

function shape(value: string, style: Style): Shaped {
  const glyphs: Glyph[] = [];
  let x = 0;
  let lastTrack = 0;
  for (const piece of itemize(value, style.lang === 'ar')) {
    const f = faces[piece.arabic ? 'arabic' : 'latin'][style.weight];
    const rtlPiece = piece.level % 2 === 1;
    const scale = (style.size * (piece.arabic || rtlPiece ? style.arabicScale : 1)) / f.upem;
    const track = style.tracking && !piece.arabic && !rtlPiece ? -style.size * 0.022 : 0;
    const buffer = new hb.Buffer();
    buffer.addText(piece.text);
    buffer.setDirection(rtlPiece ? hb.Direction.RTL : hb.Direction.LTR);
    buffer.setScript(piece.arabic ? 'Arab' : 'Latn');
    buffer.setLanguage(piece.arabic ? 'ar' : 'en');
    hb.shape(f.font, buffer);
    const infos = buffer.getGlyphInfos();
    const positions = buffer.getGlyphPositions();
    infos.forEach((info, i) => {
      const p = positions[i];
      if (!p || info.codepoint === 0) throw new Error(`the share card fonts lost a letter while shaping "${value}"`);
      glyphs.push({ face: f, id: info.codepoint, x: x + p.xOffset * scale, y: -p.yOffset * scale, scale });
      x += p.xAdvance * scale + track;
      lastTrack = track;
    });
  }
  return { glyphs, width: x - lastTrack };
}

function outline(g: Glyph): string {
  let d = g.face.paths.get(g.id);
  if (d === undefined) {
    d = g.face.font.glyphToPath(g.id);
    g.face.paths.set(g.id, d);
  }
  return d;
}

function draw(shaped: Shaped, x: number, baseline: number, fill: string): string {
  const parts = shaped.glyphs
    .map((g) => {
      const d = outline(g);
      if (!d) return '';
      const s = g.scale;
      return `<path transform="translate(${(x + g.x).toFixed(2)} ${(baseline + g.y).toFixed(2)}) scale(${s.toFixed(5)} ${(-s).toFixed(5)})" d="${d}"/>`;
    })
    .join('');
  return `<g fill="${fill}">${parts}</g>`;
}

function wrap(words: string[], style: Style, limit: number): string[] {
  const lines: string[] = [];
  for (const word of words) {
    const last = lines.at(-1);
    if (last !== undefined && shape(`${last} ${word}`, style).width <= limit) lines[lines.length - 1] = `${last} ${word}`;
    else lines.push(word);
  }
  return lines;
}

function balance(value: string, style: Style, limit: number): string[] {
  const words = value.split(/[ \t\n]+/).filter(Boolean);
  const lines = wrap(words, style, limit);
  if (lines.length < 2) return lines;
  let low = limit / 2;
  let high = limit;
  while (high - low > 2) {
    const middle = (low + high) / 2;
    if (wrap(words, style, middle).length > lines.length) low = middle;
    else high = middle;
  }
  return wrap(words, style, high);
}

type Run = { lines: string[]; style: Style; fill: string; leading: number; gap: number };

function fits(r: Run, limit: number): boolean {
  return r.lines.every((l) => shape(l, r.style).width <= limit);
}

function stack(runs: Run[], start: number, bottom: number, rtl: boolean): { svg: string; top: number } {
  const total = runs.reduce((sum, r, i) => sum + r.lines.length * r.style.size * r.leading + (i ? r.gap : 0), 0);
  let y = bottom - total;
  const top = y;
  const svg = runs
    .map((r, i) => {
      if (i) y += r.gap;
      return r.lines
        .map((value) => {
          const shaped = shape(value, r.style);
          const baseline = y + r.style.size * (r.leading * 0.5 + 0.36);
          y += r.style.size * r.leading;
          return draw(shaped, rtl ? start - shaped.width : start, baseline, r.fill);
        })
        .join('');
    })
    .join('');
  return { svg, top };
}

export async function card(c: Card): Promise<Uint8Array> {
  await setup();
  for (const [part, text] of [['title', c.title], ['section name', c.kicker], ['description', c.body], ['address', c.address]] as const) {
    const missing = text === undefined ? undefined : undrawable(text);
    if (missing) throw new Error(`the share card fonts cannot draw "${missing}" in the ${part} "${text}": use letters from the Latin or Arabic alphabet`);
  }
  const rtl = c.lang === 'ar';
  const ink = token('foreground');
  const quiet = token('muted-foreground');
  const start = rtl ? width - edge : edge;

  const mark = wordmarks[c.lang];
  const [, , mw, mh] = mark.viewBox.split(' ').map(Number);
  if (!mw || !mh) throw new Error(`the ${c.lang} wordmark in packages/brand/wordmark.ts has a viewBox without a width and height`);
  const tall = rtl ? 66 : 48;
  const wide = (tall * mw) / mh;
  const logo = `<svg x="${rtl ? width - edge - wide : edge}" y="${edge}" width="${wide}" height="${tall}" viewBox="${mark.viewBox}"><path fill="${ink}" d="${mark.ink}"/><path fill="${token('brand')}" d="${mark.dot}"/></svg>`;

  const footer = height - edge;
  const address: Style = { size: 26, weight: 500, lang: 'en', tracking: false, arabicScale: 1 };
  const addressShape = shape(c.address, address);
  if (addressShape.width > room) throw new Error(`the share card address "${c.address}" is too long to fit`);
  const ceiling = edge + tall + 48;
  const floor = footer - address.size - 40;
  const small: Style = { size: 30, weight: 500, lang: c.lang, tracking: false, arabicScale: 1.1 };

  const kicker: Run | undefined = c.kicker ? { lines: [c.kicker], style: small, fill: token('primary'), leading: rtl ? 1.6 : 1.3, gap: 0 } : undefined;
  if (kicker && !fits(kicker, room)) throw new Error(`the share card section name "${c.kicker}" is wider than the card: shorten it`);

  const layout = (size: number) => {
    const style: Style = { size, weight: 600, lang: c.lang, tracking: !rtl, arabicScale: 1 };
    const title: Run = { lines: balance(c.title, style, room), style, fill: ink, leading: rtl ? 1.35 : 1.1, gap: rtl ? 10 : 14 };
    const runs: Run[] = [];
    if (kicker) runs.push(kicker);
    runs.push(title);
    if (c.body) runs.push({ lines: balance(c.body, small, room), style: small, fill: quiet, leading: rtl ? 1.75 : 1.45, gap: 28 });
    const overflow = !runs.every((r) => fits(r, room));
    const crowded = title.lines.length > titleLines;
    return { runs, overflow, crowded, fits: !overflow && !crowded && stack(runs, start, floor, rtl).top >= ceiling };
  };

  const layouts = titleSizes.map(layout);
  const chosen = layouts.find((l) => l.fits);
  if (!chosen) {
    const smallest = layouts.at(-1);
    const reason = smallest?.overflow
      ? 'a single word in the title or the description is wider than the card'
      : smallest?.crowded
        ? `the title needs more than ${titleLines} lines even at ${titleSizes.at(-1)}px`
        : 'the title and the description together are taller than the card';
    throw new Error(`the share card for "${c.title}" does not fit: ${reason}. Shorten the title${c.body ? ' or the description' : ''}.`);
  }
  const body = stack(chosen.runs, start, floor, rtl);

  const svg = [
    `<svg xmlns="http://www.w3.org/2000/svg" width="${width}" height="${height}" viewBox="0 0 ${width} ${height}">`,
    `<rect width="${width}" height="${height}" fill="${token('background')}"/>`,
    `<circle cx="${rtl ? 0 : width}" cy="0" r="${dot}" fill="${token('brand')}"/>`,
    logo,
    body.svg,
    draw(addressShape, rtl ? start - addressShape.width : start, footer, quiet),
    '</svg>',
  ].join('');

  const r = new Resvg(svg, { fitTo: { mode: 'zoom', value: pixelScale } });
  const image = r.render();
  try {
    return image.asPng();
  } finally {
    image.free();
    r.free();
  }
}

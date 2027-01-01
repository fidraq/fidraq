import { create } from 'fontkit';
import type { Font } from 'fontkit';
import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, join } from 'node:path';
import { bezel, ground, screen } from './phone.ts';
import { wordmarks } from './wordmark.ts';

export type Theme = 'light' | 'dark';
export type Lettering = 'text' | 'outline';
export type Tone = 'ink' | 'card' | 'money' | 'accent';
type Side = 'above' | 'below' | 'left' | 'right' | 'on';
type Face = 'sans' | 'mono' | 'arabic';
type Weight = 400 | 500 | 600;
export type Type = { size: number; weight: Weight; face: Face };
type Point = readonly [number, number];
type Run = { value: string; type: Type; fill: string };

const require = createRequire(import.meta.url);
const here = dirname(require.resolve('./package.json'));

const families: Record<Face, { pkg: string; stack: string; subset?: string }> = {
  sans: { pkg: '@fontsource/ibm-plex-sans', stack: "'IBM Plex Sans Variable', 'IBM Plex Sans', ui-sans-serif, system-ui, -apple-system, 'Segoe UI', sans-serif" },
  mono: { pkg: '@fontsource/ibm-plex-mono', stack: "'IBM Plex Mono', ui-monospace, SFMono-Regular, Menlo, Consolas, monospace" },
  arabic: { pkg: '@fontsource/ibm-plex-sans-arabic', stack: "'IBM Plex Sans Arabic', ui-sans-serif, system-ui, sans-serif", subset: 'arabic' },
};

const loaded = new Map<string, Font>();

function font(type: Type): Font {
  const key = `${type.face}-${type.weight}`;
  const known = loaded.get(key);
  if (known) return known;
  const { pkg, subset = 'latin' } = families[type.face];
  const file = join(dirname(require.resolve(`${pkg}/package.json`)), 'files', `${pkg.split('/')[1]}-${subset}-${type.weight}-normal.woff`);
  const opened = create(readFileSync(file));
  if (!('layout' in opened)) throw new Error(`${file} holds several fonts, but a diagram needs one`);
  loaded.set(key, opened);
  return opened;
}

type Piece = { key: string; scale: number; left: number; glyphs: { id: number; d: string; x: number; y: number }[] };
type Laid = { pieces: Piece[]; width: number };

const fallback: Partial<Record<Face, Face>> = { arabic: 'sans' };

function pieces(value: string, type: Type): { text: string; type: Type }[] {
  const behind = fallback[type.face];
  if (!behind) return [{ text: value, type }];
  const face = font(type);
  const spare: Type = { ...type, face: behind };
  const runs: { text: string; type: Type }[] = [];
  for (const letter of value) {
    const last = runs[runs.length - 1];
    const kind = face.hasGlyphForCodePoint(letter.codePointAt(0) ?? 0) ? type : spare;
    if (last?.type === kind) last.text += letter;
    else runs.push({ text: letter, type: kind });
  }
  return runs.reverse();
}

function lay(value: string, type: Type): Laid {
  let left = 0;
  const laid = pieces(value, type).map(({ text, type: kind }) => {
    const face = font(kind);
    const scale = kind.size / face.unitsPerEm;
    const run = face.layout(text);
    let pen = 0;
    const glyphs = run.glyphs.map((glyph, i) => {
      if (glyph.id === 0) throw new Error(`"${value}" has a character that IBM Plex ${kind.face} ${kind.weight} (the ${families[kind.face].subset ?? 'latin'} file) cannot draw: use another character`);
      const position = run.positions[i];
      if (!position) throw new Error(`"${value}" was laid out without a position for every glyph`);
      const placed = { id: glyph.id, d: glyph.path.toSVG(), x: pen + position.xOffset, y: position.yOffset };
      pen += position.xAdvance;
      return placed;
    });
    const piece = { key: `${kind.face}${kind.weight}`, scale, left, glyphs };
    left += pen * scale;
    return piece;
  });
  return { pieces: laid, width: left };
}

const widthOf = (value: string, type: Type) => lay(value, type).width;

const channels = (hex: string) => [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16)) as [number, number, number];

function mix(over: string, under: string, share: number): string {
  const a = channels(over);
  const b = channels(under);
  return `#${a.map((v, i) => Math.round(v * share + (b[i] ?? 0) * (1 - share)).toString(16).padStart(2, '0')).join('')}`;
}

function luminance(hex: string): number {
  const [r, g, b] = channels(hex).map((v) => {
    const s = v / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  }) as [number, number, number];
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrast(a: string, b: string): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x) as [number, number];
  return (hi + 0.05) / (lo + 0.05);
}

const css = readFileSync(join(here, 'tokens.css'), 'utf8');
const split = css.indexOf('.dark,');
if (split < 0) throw new Error('packages/brand/tokens.css no longer has a ".dark," block after :root, which the diagrams read their dark colours from');
const blocks: Record<Theme, string> = { light: css.slice(0, split), dark: css.slice(split) };

export function token(theme: Theme, name: string): string {
  const found = blocks[theme].match(new RegExp(`--fd-${name}: (#[0-9a-f]{6});`));
  if (!found?.[1]) throw new Error(`packages/brand/tokens.css has no plain ${theme} colour named --fd-${name}, which the diagrams use`);
  return found[1];
}

export type Palette = {
  canvas: string;
  zone: string;
  node: string;
  inner: string;
  panel: string;
  border: string;
  title: string;
  text: string;
  muted: string;
  tones: Record<Tone, { line: string; text: string }>;
};

function palette(theme: Theme): Palette {
  const light = theme === 'light';
  const canvas = token(theme, 'background');
  const title = token(theme, 'foreground');
  const brand = token(theme, 'brand');
  const money = token(theme, 'success');
  return {
    canvas,
    zone: token(theme, 'secondary'),
    node: token(theme, 'card'),
    inner: light ? token(theme, 'card') : token(theme, 'accent'),
    panel: token(theme, 'card'),
    border: mix(title, canvas, 0.15),
    title,
    text: token(theme, 'text'),
    muted: token(theme, 'muted-foreground'),
    tones: {
      ink: { line: token(theme, 'text'), text: title },
      card: { line: brand, text: light ? token(theme, 'primary') : brand },
      money: { line: money, text: money },
      accent: { line: brand, text: light ? token(theme, 'primary') : brand },
    },
  };
}

export const type = {
  title: { size: 13, weight: 600, face: 'sans' },
  sub: { size: 11.5, weight: 400, face: 'sans' },
  lead: { size: 13.5, weight: 600, face: 'sans' },
  note: { size: 11.5, weight: 400, face: 'sans' },
  label: { size: 11.5, weight: 500, face: 'sans' },
  code: { size: 10, weight: 500, face: 'mono' },
  count: { size: 10, weight: 600, face: 'sans' },
} as const satisfies Record<string, Type>;

const fit = 0.95;
const margin = 12;
const bar = 13;
const clear = 2;
export const windowBar = 30;

const n = (value: number) => String(Math.round(value * 100) / 100);
const escape = (value: string) => value.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');

export type Crop = { left: number; top: number; width: number; of: { width: number; height: number } };
type Box = { left: number; top: number; right: number; bottom: number };
type Anchor = 'start' | 'middle' | 'end';
type NodeOptions = { x: number; y: number; w: number; h: number; title: string; subs?: string[]; surface?: 'node' | 'inner'; browser?: boolean };
type ArrowOptions = { tone?: Tone; label?: string; side?: Side; run?: number; at?: number; code?: boolean; dash?: boolean; on?: string; lost?: boolean };

export class Sheet {
  readonly colours: Palette;
  private readonly parts: string[] = [];
  private readonly defs = new Map<string, string>();
  private readonly words: (Box & { value: string; on: string; order: number; arrow?: number })[] = [];
  private readonly surfaces: (Box & { fill: string; stroked: boolean; order: number })[] = [];
  private readonly strokes: (Box & { arrow?: number })[] = [];
  private arrows = 0;

  constructor(
    readonly slug: string,
    readonly theme: Theme,
    readonly lettering: Lettering,
    readonly width: number,
    readonly height: number,
    readonly title: string,
    readonly desc: string,
    readonly bleed = false,
    ground?: (colours: Palette) => string,
  ) {
    const colours = palette(theme);
    this.colours = { ...colours, canvas: ground ? ground(colours) : colours.canvas };
  }

  private id(name: string) {
    return `${this.slug}-${this.theme}-${this.lettering}-${name}`;
  }

  private readable(fill: string, on: string, what: string, least: number) {
    const ratio = contrast(fill, on);
    if (ratio < least) throw new Error(`${this.slug} (${this.theme}): ${what} in ${fill} on ${on} has a contrast of ${ratio.toFixed(2)}, below ${least}: pick a stronger colour`);
  }

  private claim(start: number, y: number, width: number, size: number, anchor: Anchor, value: string, on: string, arrow?: number) {
    const grows = width / fit - width;
    const before = anchor === 'end' ? grows : anchor === 'middle' ? grows / 2 : 0;
    this.words.push({ left: start - before, right: start + width + grows - before, top: y - size * 0.78, bottom: y + size * 0.24, value, on, order: this.parts.length, arrow });
  }

  private glyphs(x: number, y: number, value: string, kind: Type, fill: string): string {
    const groups = lay(value, kind).pieces.map((piece, _, all) => {
      const uses = piece.glyphs
        .filter((glyph) => glyph.d !== '')
        .map((glyph) => {
          const key = this.id(`${piece.key}-${glyph.id}`);
          this.defs.set(key, `<path id="${key}" d="${glyph.d}"/>`);
          return `<use href="#${key}" x="${n(glyph.x)}"${glyph.y === 0 ? '' : ` y="${n(glyph.y)}"`}/>`;
        });
      const scale = piece.scale.toFixed(5);
      return `<g transform="translate(${n(x + piece.left)} ${n(y)}) scale(${scale} -${scale})"${all.length === 1 ? ` fill="${fill}"` : ''}>${uses.join('')}</g>`;
    });
    return groups.length === 1 ? (groups[0] ?? '') : `<g fill="${fill}">${groups.join('')}</g>`;
  }

  private attrs(kind: Type, fill: string) {
    return `${kind.face === 'sans' ? '' : ` font-family="${escape(families[kind.face].stack)}"`} font-size="${n(kind.size)}" font-weight="${kind.weight}" fill="${fill}"`;
  }

  rect(x: number, y: number, w: number, h: number, radius: number, fill: string, stroke?: string, dash?: string) {
    this.surfaces.push({ left: x, top: y, right: x + w, bottom: y + h, fill, stroked: stroke !== undefined, order: this.parts.length });
    if (stroke) this.parts.push(`<rect x="${n(x + 0.5)}" y="${n(y + 0.5)}" width="${n(w - 1)}" height="${n(h - 1)}" rx="${n(radius)}" fill="${fill}" stroke="${stroke}"${dash ? ` stroke-dasharray="${dash}"` : ''}/>`);
    else this.parts.push(`<rect x="${n(x)}" y="${n(y)}" width="${n(w)}" height="${n(h)}" rx="${n(radius)}" fill="${fill}"/>`);
  }

  lift(x: number, y: number, w: number, h: number, radius: number, depth: number) {
    const id = this.id(`lift-${this.parts.length}`);
    const shade = this.theme === 'light' ? token('light', 'foreground') : '#000000';
    const strength = this.theme === 'light' ? 0.2 : 0.55;
    this.defs.set(id, `<filter id="${id}" x="-50%" y="-50%" width="200%" height="200%"><feDropShadow dx="0" dy="${n(depth / 2)}" stdDeviation="${n(depth)}" flood-color="${shade}" flood-opacity="${strength}"/></filter>`);
    this.parts.push(`<rect x="${n(x)}" y="${n(y)}" width="${n(w)}" height="${n(h)}" rx="${n(radius)}" fill="${this.colours.canvas}" filter="url(#${id})"/>`);
  }

  image(x: number, y: number, w: number, h: number, png: Uint8Array, lowerRadius = 0, crop?: Crop) {
    const id = this.id(`image-${this.parts.length}`);
    this.surfaces.push({ left: x, top: y, right: x + w, bottom: y + h, fill: id, stroked: false, order: this.parts.length });
    const r = lowerRadius;
    if (r > 0) this.defs.set(id, `<clipPath id="${id}"><path d="M${n(x)} ${n(y)}h${n(w)}v${n(h - r)}a${n(r)} ${n(r)} 0 0 1 -${n(r)} ${n(r)}h-${n(w - 2 * r)}a${n(r)} ${n(r)} 0 0 1 -${n(r)} -${n(r)}Z"/></clipPath>`);
    const href = `data:image/png;base64,${Buffer.from(png).toString('base64')}`;
    const clip = r > 0 ? ` clip-path="url(#${id})"` : '';
    if (!crop) {
      this.parts.push(`<image x="${n(x)}" y="${n(y)}" width="${n(w)}" height="${n(h)}"${clip} href="${href}"/>`);
      return;
    }
    const tall = (crop.width * h) / w;
    if (crop.left < 0 || crop.top < 0 || crop.left + crop.width > crop.of.width || crop.top + tall > crop.of.height) throw new Error(`${this.slug}: the part of the picture to show runs past its ${crop.of.width} by ${crop.of.height} pixels: move the crop in or make it smaller`);
    this.parts.push(`<g${clip}><svg x="${n(x)}" y="${n(y)}" width="${n(w)}" height="${n(h)}" viewBox="${n(crop.left)} ${n(crop.top)} ${n(crop.width)} ${n(tall)}" preserveAspectRatio="none"><image width="${crop.of.width}" height="${crop.of.height}" href="${href}"/></svg></g>`);
  }

  phone(x: number, y: number, w: number, shot: Uint8Array, frame: Uint8Array) {
    const scale = w / bezel.width;
    const h = bezel.height * scale;
    this.lift(x + w * ground.left, y + h * ground.top, w * (1 - ground.left - ground.right), h * (1 - ground.top - ground.bottom), w * ground.radius, 16);
    const id = this.id(`phone-${this.parts.length}`);
    this.surfaces.push({ left: x, top: y, right: x + w, bottom: y + h, fill: id, stroked: false, order: this.parts.length });
    this.defs.set(id, `<clipPath id="${id}"><rect x="${screen.left}" y="${screen.top}" width="${screen.width}" height="${screen.height}" rx="${screen.radius}"/></clipPath>`);
    const png = (data: Uint8Array) => `data:image/png;base64,${Buffer.from(data).toString('base64')}`;
    this.parts.push(`<g transform="translate(${n(x)} ${n(y)}) scale(${scale.toFixed(6)})"><image x="${screen.left}" y="${screen.top}" width="${screen.width}" height="${screen.height}" clip-path="url(#${id})" href="${png(shot)}"/><image width="${bezel.width}" height="${bezel.height}" href="${png(frame)}"/></g>`);
    return h;
  }

  window(x: number, y: number, w: number, h: number, address: string, content: Uint8Array, crop?: Crop, chrome: Theme = this.theme) {
    const c = chrome === this.theme ? this.colours : palette(chrome);
    const radius = 10;
    this.lift(x, y, w, h, radius, 14);
    this.rect(x, y, w, h, radius, c.node, c.border);
    const dot = mix(c.muted, c.node, 0.4);
    for (const i of [0, 1, 2]) this.parts.push(`<circle cx="${n(x + 18 + i * 14)}" cy="${n(y + windowBar / 2)}" r="4" fill="${dot}"/>`);
    const kind: Type = { size: 10, weight: 400, face: 'sans' };
    const wide = Math.ceil(widthOf(address, kind) / fit) + 40;
    this.rect(x + (w - wide) / 2, y + 6, wide, windowBar - 12, (windowBar - 12) / 2, c.zone);
    this.text(x + w / 2, y + windowBar / 2 + 3.5, address, kind, c.muted, c.zone, { anchor: 'middle' });
    this.rule(x + 1, y + windowBar - 1, w - 2);
    this.image(x + 1, y + windowBar, w - 2, h - windowBar - 1, content, radius - 1, crop);
  }

  rule(x: number, y: number, length: number) {
    this.strokes.push({ left: x, right: x + length, top: y, bottom: y + 1 });
    this.parts.push(`<path d="M${n(x)} ${n(y + 0.5)}h${n(length)}" fill="none" stroke="${this.colours.border}"/>`);
  }

  drop(x: number, y: number, length: number) {
    this.strokes.push({ left: x, right: x + 1, top: y, bottom: y + length });
    this.parts.push(`<path d="M${n(x + 0.5)} ${n(y)}v${n(length)}" fill="none" stroke="${mix(this.colours.muted, this.colours.canvas, 0.6)}" stroke-dasharray="2 3"/>`);
  }

  pill(x: number, y: number, value: string, on: string, tone?: Tone): number {
    const c = this.colours;
    const wide = Math.ceil(widthOf(value, type.code) / fit) + 16;
    const fill = on === c.inner ? c.zone : c.inner;
    this.rect(x, y, wide, 22, 11, fill, tone ? c.tones[tone].line : c.border);
    this.text(x + wide / 2, y + 14.5, value, type.code, tone ? c.tones[tone].text : c.title, fill, { anchor: 'middle' });
    return wide;
  }

  badge(x: number, y: number, value: string) {
    const c = this.colours;
    this.rect(x - 9, y - 9, 18, 18, 9, c.title);
    this.text(x, y + 3.6, value, type.count, c.canvas, c.title, { anchor: 'middle' });
  }

  wrap(value: string, kind: Type, room: number, most: number): string[] {
    const words = value.split(' ');
    const fill = (limit: number) =>
      words.reduce<string[]>((rows, word) => {
        const last = rows[rows.length - 1];
        if (last !== undefined && widthOf(`${last} ${word}`, kind) <= limit) rows[rows.length - 1] = `${last} ${word}`;
        else rows.push(word);
        return rows;
      }, []);
    const loose = fill(room * fit);
    if (loose.some((row) => widthOf(row, kind) > room * fit)) throw new Error(`${this.slug}: a word in "${value}" is wider than the ${Math.floor(room)} it has: shorten it or give it more room`);
    if (loose.length > most) throw new Error(`${this.slug}: "${value}" needs ${loose.length} lines but has room for ${most}: shorten it or give it more room`);
    let [low, high] = [0, room * fit];
    while (high - low > 0.5) {
      const middle = (low + high) / 2;
      if (fill(middle).length > loose.length) low = middle;
      else high = middle;
    }
    return fill(high);
  }

  disc(cx: number, cy: number, r: number, fill: string) {
    this.parts.push(`<circle cx="${n(cx)}" cy="${n(cy)}" r="${n(r)}" fill="${fill}"/>`);
  }

  measure(value: string, kind: keyof typeof type | Type): number {
    return widthOf(value, typeof kind === 'string' ? type[kind] : kind);
  }

  text(x: number, y: number, value: string, kind: Type, fill: string, on: string, options: { anchor?: Anchor; within?: number; arrow?: number } = {}) {
    const anchor = options.anchor ?? 'start';
    const width = widthOf(value, kind);
    if (options.within !== undefined && width > options.within * fit) throw new Error(`${this.slug}: "${value}" is ${Math.ceil(width)} wide but has ${Math.floor(options.within * fit)} to fit in, counting the room a wider fallback font needs: shorten it or give it more room`);
    this.readable(fill, on, `the text "${value}"`, 4.5);
    const start = anchor === 'middle' ? x - width / 2 : anchor === 'end' ? x - width : x;
    this.claim(start, y, width, kind.size, anchor, value, on, options.arrow);
    if (this.lettering === 'outline') {
      this.parts.push(this.glyphs(start, y, value, kind, fill));
    } else {
      this.parts.push(`<text x="${n(x)}" y="${n(y)}"${anchor === 'start' ? '' : ` text-anchor="${anchor}"`}${this.attrs(kind, fill)}>${escape(value)}</text>`);
    }
  }

  phrase(x: number, y: number, runs: Run[], on: string) {
    for (const run of runs) this.readable(run.fill, on, `the text "${run.value}"`, 4.5);
    const whole = runs.map((run) => run.value).join('');
    const size = Math.max(...runs.map((run) => run.type.size));
    this.claim(x, y, runs.reduce((sum, run) => sum + widthOf(run.value, run.type), 0), size, 'start', whole, on);
    if (this.lettering === 'outline') {
      let pen = x;
      for (const run of runs) {
        this.parts.push(this.glyphs(pen, y, run.value, run.type, run.fill));
        pen += widthOf(run.value, run.type);
      }
      return;
    }
    const spans = runs.map((run) => `<tspan${this.attrs(run.type, run.fill)}>${escape(run.value)}</tspan>`).join('');
    this.parts.push(`<text x="${n(x)}" y="${n(y)}">${spans}</text>`);
  }

  wordmarkWidth(height: number, language: 'en' | 'ar' = 'en'): number {
    const [, , wide = 1, tall = 1] = wordmarks[language].viewBox.split(' ').map(Number);
    return (wide * height) / tall;
  }

  wordmark(x: number, y: number, height: number, on: string, language: 'en' | 'ar' = 'en'): number {
    const mark = wordmarks[language];
    const [left = 0, top = 0, wide = 1, tall = 1] = mark.viewBox.split(' ').map(Number);
    const scale = (height / tall).toFixed(5);
    this.readable(this.colours.title, on, 'the wordmark', 4.5);
    this.parts.push(`<g transform="translate(${n(x)} ${n(y)}) scale(${scale}) translate(${-left} ${-top})"><path d="${mark.ink}" fill="${this.colours.title}"/><path d="${mark.dot}" fill="${this.colours.tones.card.line}"/></g>`);
    return (wide * height) / tall;
  }

  zone(x: number, y: number, w: number, h: number) {
    this.rect(x, y, w, h, 12, this.colours.zone, this.colours.border);
  }

  panel(x: number, y: number, w: number, h: number, caption: string) {
    const c = this.colours;
    this.rect(x, y, w, h, 8, c.panel, c.border);
    this.text(x + 12, y + 19, caption, type.label, c.muted, c.panel, { within: w - 24 });
  }

  item(x: number, y: number, w: number, title: string, sub: string, on: string) {
    const c = this.colours;
    this.text(x, y, title, type.title, c.title, on, { within: w });
    this.text(x, y + 15, sub, type.sub, c.text, on, { within: w });
  }

  node({ x, y, w, h, title, subs = [], surface = 'node', browser = false }: NodeOptions) {
    const c = this.colours;
    const fill = c[surface];
    this.rect(x, y, w, h, 8, fill, c.border);
    if (browser) this.chrome(x, y, w, fill);
    const top = browser ? bar : 0;
    const tall = 10 + subs.length * 15;
    const first = y + top + (h - top - tall) / 2 + 10;
    const room = w - 24;
    this.text(x + 12, first, title, type.title, c.title, fill, { within: room });
    subs.forEach((sub, i) => this.text(x + 12, first + 16 + i * 15, sub, type.sub, c.text, fill, { within: room }));
  }

  chrome(x: number, y: number, w: number, on: string) {
    this.rule(x + 1, y + bar, w - 2);
    const dot = mix(this.colours.muted, on, 0.55);
    for (const i of [0, 1, 2]) this.parts.push(`<circle cx="${n(x + 11 + i * 7)}" cy="${n(y + bar / 2 + 0.5)}" r="1.75" fill="${dot}"/>`);
  }

  arrow(points: Point[], { tone = 'ink', label, side = 'above', run, at: centre, code = false, dash = false, on, lost = false }: ArrowOptions = {}) {
    const own = this.arrows++;
    const c = this.colours;
    const t = c.tones[tone];
    const under = on ?? c.canvas;
    this.readable(t.line, under, 'an arrow', 3);
    const route = points.map((point) => [point[0], point[1]] as [number, number]);
    points.forEach((point, i) => {
      const next = points[i + 1];
      const [from, to] = [route[i], route[i + 1]];
      if (!next || !from || !to) return;
      if (point[1] === next[1]) from[1] = to[1] = Math.floor(point[1]) + 0.5;
      else if (point[0] === next[0]) from[0] = to[0] = Math.floor(point[0]) + 0.5;
      else throw new Error(`${this.slug}: arrows run straight across or straight down, but one goes from ${point.join(',')} to ${next.join(',')}`);
    });
    route.forEach((point, i) => {
      const next = route[i + 1];
      if (next) this.strokes.push({ left: Math.min(point[0], next[0]) - 0.5, right: Math.max(point[0], next[0]) + 0.5, top: Math.min(point[1], next[1]) - 0.5, bottom: Math.max(point[1], next[1]) + 0.5, arrow: own });
    });
    const last = route[route.length - 1];
    const before = route[route.length - 2];
    if (!last || !before) throw new Error(`${this.slug}: an arrow needs at least two points`);
    const length = Math.hypot(last[0] - before[0], last[1] - before[1]);
    const ux = (last[0] - before[0]) / length;
    const uy = (last[1] - before[1]) / length;
    const head = 6;
    const half = 3;
    const base: Point = [last[0] - ux * head, last[1] - uy * head];
    const path = lost ? route : [...route.slice(0, -1), [last[0] - ux * (head - 1), last[1] - uy * (head - 1)] as Point];
    const radius = 6;
    let d = '';
    path.forEach((point, i) => {
      const prev = path[i - 1];
      const next = path[i + 1];
      if (!prev) {
        d += `M${n(point[0])} ${n(point[1])}`;
        return;
      }
      if (!next) {
        d += `L${n(point[0])} ${n(point[1])}`;
        return;
      }
      const into = Math.hypot(point[0] - prev[0], point[1] - prev[1]);
      const out = Math.hypot(next[0] - point[0], next[1] - point[1]);
      const r = Math.min(radius, into / 2, out / 2);
      const a: Point = [point[0] - ((point[0] - prev[0]) / into) * r, point[1] - ((point[1] - prev[1]) / into) * r];
      const b: Point = [point[0] + ((next[0] - point[0]) / out) * r, point[1] + ((next[1] - point[1]) / out) * r];
      d += `L${n(a[0])} ${n(a[1])}Q${n(point[0])} ${n(point[1])} ${n(b[0])} ${n(b[1])}`;
    });
    this.parts.push(`<path d="${d}" fill="none" stroke="${t.line}"${dash ? ' stroke-dasharray="3 3"' : ''}/>`);
    if (lost) {
      const arm = 4;
      this.strokes.push({ left: last[0] - arm - 0.5, right: last[0] + arm + 0.5, top: last[1] - arm - 0.5, bottom: last[1] + arm + 0.5, arrow: own });
      this.parts.push(`<path d="M${n(last[0] - arm)} ${n(last[1] - arm)}L${n(last[0] + arm)} ${n(last[1] + arm)}M${n(last[0] - arm)} ${n(last[1] + arm)}L${n(last[0] + arm)} ${n(last[1] - arm)}" fill="none" stroke="${t.line}" stroke-width="1.5" stroke-linecap="round"/>`);
    } else this.parts.push(`<path d="M${n(last[0])} ${n(last[1])}L${n(base[0] - uy * half)} ${n(base[1] + ux * half)}L${n(base[0] + uy * half)} ${n(base[1] - ux * half)}Z" fill="${t.line}"/>`);
    if (label === undefined) return;
    const runs = route.slice(0, -1).map((point, i) => {
      const next = route[i + 1] ?? point;
      return { length: Math.hypot(next[0] - point[0], next[1] - point[1]), middle: [(point[0] + next[0]) / 2, (point[1] + next[1]) / 2] as Point, from: point, to: next };
    });
    const chosen = run === undefined ? runs.reduce((best, each) => (each.length > best.length ? each : best)) : runs[run];
    if (!chosen) throw new Error(`${this.slug}: the arrow labelled "${label}" has no part number ${run} to carry its label`);
    const flat = chosen.from[1] === chosen.to[1];
    const axis = flat ? 0 : 1;
    if (centre !== undefined && (centre < Math.min(chosen.from[axis], chosen.to[axis]) || centre > Math.max(chosen.from[axis], chosen.to[axis]))) throw new Error(`${this.slug}: the label "${label}" is placed at ${centre}, off the part of the arrow that carries it`);
    const at: Point = centre === undefined ? chosen.middle : flat ? [centre, chosen.middle[1]] : [chosen.middle[0], centre];
    const kind = code ? type.code : type.label;
    const fill = tone === 'ink' ? c.title : t.text;
    if (side === 'on') {
      const wide = widthOf(label, kind);
      const pad = 7 + (wide * (1 - fit)) / 2;
      this.rect(at[0] - wide / 2 - pad, at[1] - 9, wide + pad * 2, 18, 9, under);
      this.text(at[0], at[1] + 3.8, label, kind, fill, under, { anchor: 'middle', arrow: own });
      return;
    }
    if (side === 'above') this.text(at[0], at[1] - 8, label, kind, fill, under, { anchor: 'middle', arrow: own });
    if (side === 'below') this.text(at[0], at[1] + 14, label, kind, fill, under, { anchor: 'middle', arrow: own });
    if (side === 'left') this.text(at[0] - 7, at[1] + 3.8, label, kind, fill, under, { anchor: 'end', arrow: own });
    if (side === 'right') this.text(at[0] + 7, at[1] + 3.8, label, kind, fill, under, { arrow: own });
  }

  private settle() {
    const touch = (a: Box, b: Box) => a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom;
    const holds = (outer: Box, inner: Box) => outer.left <= inner.left && inner.right <= outer.right && outer.top <= inner.top && inner.bottom <= outer.bottom;
    const edge: Box = { left: margin, top: margin, right: this.width - margin, bottom: this.height - margin };
    const drawn = [...this.surfaces, ...this.strokes];
    for (const part of drawn) if (!holds(edge, part)) throw new Error(`${this.slug}: a box or a line runs into the ${margin}px margin around the picture: move it in or make the picture bigger`);
    const all = [...drawn, ...this.words];
    const beside = Math.min(Math.min(...all.map((part) => part.left)), this.width - Math.max(...all.map((part) => part.right)));
    const under = this.height - Math.max(...all.map((part) => part.bottom));
    if (!this.bleed && under < Math.floor(beside)) throw new Error(`${this.slug}: the drawing leaves ${Math.round(under)}px under it but ${Math.round(beside)}px beside it: make the picture ${Math.ceil(beside - under)}px taller so the margins match`);
    this.words.forEach((word, i) => {
      const room: Box = { left: word.left - clear, top: word.top - clear, right: word.right + clear, bottom: word.bottom + clear };
      if (!holds(edge, word)) throw new Error(`${this.slug}: "${word.value}" runs past the edge of the picture, counting the room a wider fallback font needs: shorten it or move it`);
      let under = this.colours.canvas;
      for (const surface of this.surfaces) {
        const inside = holds(surface, room);
        if (surface.stroked && touch(surface, room) && !inside) throw new Error(`${this.slug}: "${word.value}" crosses or touches the border of a box, counting the room a wider fallback font needs: shorten it or move it`);
        if (surface.order > word.order && touch(surface, word)) throw new Error(`${this.slug}: "${word.value}" is drawn before a box that covers it: draw the box first`);
        if (inside) under = surface.fill;
        else if (!surface.stroked && touch(surface, word)) throw new Error(`${this.slug}: "${word.value}" sits half on a filled shape: move it on or off`);
      }
      if (under !== word.on) throw new Error(`${this.slug}: "${word.value}" was checked for contrast against ${word.on} but sits on ${under}: pass the colour it sits on`);
      for (const stroke of this.strokes) {
        if (stroke.arrow !== undefined && stroke.arrow === word.arrow) continue;
        if (touch(stroke, room)) throw new Error(`${this.slug}: "${word.value}" touches a line or an arrow: move one of them`);
      }
      for (const other of this.words.slice(i + 1)) {
        if (touch(room, other)) throw new Error(`${this.slug}: "${word.value}" overlaps or touches "${other.value}", counting the room a wider fallback font needs: move one of them`);
      }
    });
  }

  svg(): string {
    this.settle();
    const c = this.colours;
    const title = this.id('title');
    const desc = this.id('desc');
    const defs = this.defs.size ? `<defs>${[...this.defs.values()].join('')}</defs>` : '';
    return (
      `<svg xmlns="http://www.w3.org/2000/svg" width="${this.width}" height="${this.height}" viewBox="0 0 ${this.width} ${this.height}" role="img" aria-labelledby="${title}" aria-describedby="${desc}"${this.lettering === 'text' ? ` font-family="${escape(families.sans.stack)}"` : ''}>` +
      `<title id="${title}">${escape(this.title)}</title><desc id="${desc}">${escape(this.desc)}</desc>${defs}` +
      (this.bleed ? `<rect width="${this.width}" height="${this.height}" fill="${c.canvas}"/>` : `<rect x="0.5" y="0.5" width="${this.width - 1}" height="${this.height - 1}" rx="10" fill="${c.canvas}" stroke="${c.border}"/>`) +
      this.parts.join('') +
      `</svg>\n`
    );
  }
}

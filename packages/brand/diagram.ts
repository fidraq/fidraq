import { create } from 'fontkit';
import type { Font } from 'fontkit';
import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, join } from 'node:path';
import { wordmarks } from './wordmark.ts';

export type Theme = 'light' | 'dark';
export type Lettering = 'text' | 'outline';
export type Tone = 'ink' | 'card' | 'money';
type Face = 'sans' | 'mono';
type Weight = 400 | 500 | 600;
type Type = { size: number; weight: Weight; face: Face };
type Point = readonly [number, number];
export type Run = { value: string; type: Type; fill: string; whole?: boolean };

const require = createRequire(import.meta.url);
const here = dirname(require.resolve('./package.json'));

const families: Record<Face, { pkg: string; stack: string }> = {
  sans: { pkg: '@fontsource/ibm-plex-sans', stack: "'IBM Plex Sans Variable', 'IBM Plex Sans', ui-sans-serif, system-ui, -apple-system, 'Segoe UI', sans-serif" },
  mono: { pkg: '@fontsource/ibm-plex-mono', stack: "'IBM Plex Mono', ui-monospace, SFMono-Regular, Menlo, Consolas, monospace" },
};

const loaded = new Map<string, Font>();

function font(type: Type): Font {
  const key = `${type.face}-${type.weight}`;
  const known = loaded.get(key);
  if (known) return known;
  const { pkg } = families[type.face];
  const file = join(dirname(require.resolve(`${pkg}/package.json`)), 'files', `${pkg.split('/')[1]}-latin-${type.weight}-normal.woff`);
  const opened = create(readFileSync(file));
  if (!('layout' in opened)) throw new Error(`${file} holds several fonts, but a diagram needs one`);
  loaded.set(key, opened);
  return opened;
}

type Laid = { glyphs: { id: number; d: string; x: number }[]; width: number };

function lay(value: string, type: Type): Laid {
  const face = font(type);
  const scale = type.size / face.unitsPerEm;
  const run = face.layout(value);
  let pen = 0;
  const glyphs = run.glyphs.map((glyph, i) => {
    if (glyph.id === 0) throw new Error(`"${value}" has a character that IBM Plex ${type.face} ${type.weight} (the latin file) cannot draw: use another character`);
    const position = run.positions[i];
    if (!position) throw new Error(`"${value}" was laid out without a position for every glyph`);
    const placed = { id: glyph.id, d: glyph.path.toSVG(), x: pen + position.xOffset };
    pen += position.xAdvance;
    return placed;
  });
  return { glyphs, width: pen * scale };
}

const widthOf = (value: string, type: Type) => lay(value, type).width;

const channels = (hex: string) => [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16)) as [number, number, number];

export function mix(over: string, under: string, share: number): string {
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

function token(theme: Theme, name: string): string {
  const found = blocks[theme].match(new RegExp(`--fd-${name}: (#[0-9a-f]{6});`));
  if (!found?.[1]) throw new Error(`packages/brand/tokens.css has no plain ${theme} colour named --fd-${name}, which the diagrams use`);
  return found[1];
}

type Palette = {
  canvas: string;
  zone: string;
  node: string;
  inner: string;
  border: string;
  title: string;
  text: string;
  muted: string;
  tones: Record<Tone, { line: string; text: string; badge: string; onBadge: string }>;
};

function palette(theme: Theme): Palette {
  const light = theme === 'light';
  const canvas = token(theme, 'background');
  const title = token(theme, 'foreground');
  const brand = token(theme, 'brand');
  const money = token(theme, 'success');
  const onBadge = light ? token(theme, 'primary-foreground') : canvas;
  return {
    canvas,
    zone: token(theme, 'secondary'),
    node: token(theme, 'card'),
    inner: light ? token(theme, 'card') : token(theme, 'accent'),
    border: mix(title, canvas, 0.15),
    title,
    text: token(theme, 'text'),
    muted: token(theme, 'muted-foreground'),
    tones: {
      ink: { line: token(theme, 'text'), text: title, badge: title, onBadge: canvas },
      card: { line: brand, text: light ? token(theme, 'primary') : brand, badge: light ? token(theme, 'primary') : brand, onBadge },
      money: { line: money, text: money, badge: money, onBadge },
    },
  };
}

export const type = {
  title: { size: 14, weight: 600, face: 'sans' },
  sub: { size: 12, weight: 400, face: 'sans' },
  body: { size: 12.5, weight: 400, face: 'sans' },
  strong: { size: 12.5, weight: 600, face: 'sans' },
  label: { size: 12, weight: 500, face: 'sans' },
  code: { size: 11.5, weight: 500, face: 'mono' },
  badge: { size: 11, weight: 600, face: 'sans' },
} as const satisfies Record<string, Type>;

const fit = 0.95;

const n = (value: number) => String(Math.round(value * 100) / 100);
const escape = (value: string) => value.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');

type NodeOptions = { x: number; y: number; w: number; h: number; title: string; sub?: string; surface?: 'node' | 'inner'; browser?: boolean };
type ArrowOptions = { tone?: Tone; badge?: number; label?: string };

const margin = 16;
const leading = 18;
const bar = 15;

export class Sheet {
  readonly colours: Palette;
  private readonly parts: string[] = [];
  private readonly defs = new Map<string, string>();

  constructor(
    readonly slug: string,
    readonly theme: Theme,
    readonly lettering: Lettering,
    readonly width: number,
    readonly height: number,
    readonly title: string,
    readonly desc: string,
  ) {
    this.colours = palette(theme);
  }

  private id(name: string) {
    return `${this.slug}-${this.theme}-${this.lettering}-${name}`;
  }

  private readable(fill: string, on: string, what: string, least: number) {
    const ratio = contrast(fill, on);
    if (ratio < least) throw new Error(`${this.slug} (${this.theme}): ${what} in ${fill} on ${on} has a contrast of ${ratio.toFixed(2)}, below ${least}: pick a stronger colour`);
  }

  private glyphs(x: number, y: number, value: string, kind: Type, fill: string): string {
    const face = font(kind);
    const scale = kind.size / face.unitsPerEm;
    const uses = lay(value, kind)
      .glyphs.filter((glyph) => glyph.d !== '')
      .map((glyph) => {
        const key = this.id(`${kind.face}${kind.weight}-${glyph.id}`);
        this.defs.set(key, glyph.d);
        return `<use href="#${key}" x="${n(glyph.x)}"/>`;
      });
    const k = scale.toFixed(5);
    return `<g transform="translate(${n(x)} ${n(y)}) scale(${k} -${k})" fill="${fill}">${uses.join('')}</g>`;
  }

  private attrs(kind: Type, fill: string) {
    return `${kind.face === 'mono' ? ` font-family="${escape(families.mono.stack)}"` : ''} font-size="${n(kind.size)}" font-weight="${kind.weight}" fill="${fill}"`;
  }

  rect(x: number, y: number, w: number, h: number, radius: number, fill: string, stroke?: string, dash?: string) {
    this.parts.push(`<rect x="${n(x)}" y="${n(y)}" width="${n(w)}" height="${n(h)}" rx="${n(radius)}" fill="${fill}"${stroke ? ` stroke="${stroke}"` : ''}${dash ? ` stroke-dasharray="${dash}"` : ''}/>`);
  }

  circle(x: number, y: number, r: number, fill: string) {
    this.parts.push(`<circle cx="${n(x)}" cy="${n(y)}" r="${n(r)}" fill="${fill}"/>`);
  }

  line(from: Point, to: Point, stroke: string) {
    this.parts.push(`<path d="M${n(from[0])} ${n(from[1])}L${n(to[0])} ${n(to[1])}" fill="none" stroke="${stroke}"/>`);
  }

  text(x: number, y: number, value: string, kind: Type, fill: string, on: string, options: { anchor?: 'start' | 'middle' | 'end'; within?: number } = {}) {
    const anchor = options.anchor ?? 'start';
    const width = widthOf(value, kind);
    if (options.within !== undefined && width > options.within * fit) throw new Error(`${this.slug}: "${value}" is ${Math.ceil(width)} wide but has ${Math.floor(options.within * fit)} to fit in, counting the room a wider fallback font needs: shorten it or give it more room`);
    this.readable(fill, on, `the text "${value}"`, 4.5);
    const start = anchor === 'middle' ? x - width / 2 : anchor === 'end' ? x - width : x;
    this.inside(start, width, value, anchor);
    if (this.lettering === 'outline') {
      this.parts.push(this.glyphs(start, y, value, kind, fill));
    } else {
      this.parts.push(`<text x="${n(x)}" y="${n(y)}"${anchor === 'start' ? '' : ` text-anchor="${anchor}"`}${this.attrs(kind, fill)}>${escape(value)}</text>`);
    }
  }

  private inside(start: number, width: number, value: string, anchor: 'start' | 'middle' | 'end') {
    const grows = width / fit - width;
    const before = anchor === 'end' ? grows : anchor === 'middle' ? grows / 2 : 0;
    if (start - before < margin || start + width + grows - before > this.width - margin) throw new Error(`${this.slug}: "${value}" runs past the edge of the picture, counting the room a wider fallback font needs: shorten it or move it`);
  }

  phrase(x: number, y: number, runs: Run[], on: string) {
    for (const run of runs) this.readable(run.fill, on, `the text "${run.value}"`, 4.5);
    const whole = runs.map((run) => run.value).join('');
    this.inside(x, runs.reduce((sum, run) => sum + widthOf(run.value, run.type), 0), whole, 'start');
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

  paragraph(x: number, y: number, width: number, runs: Run[], on: string) {
    type Word = { value: string; type: Type; fill: string };
    const words: Word[] = runs.flatMap((run) => (run.whole ? [run.value] : run.value.split(' ').filter((word) => word !== '')).map((value) => ({ value, type: run.type, fill: run.fill })));
    const room = width * fit;
    const space = (kind: Type) => widthOf('n n', kind) - widthOf('nn', kind);
    const lines: Word[][] = [[]];
    let used = 0;
    for (const word of words) {
      const wide = widthOf(word.value, word.type);
      if (wide > room) throw new Error(`${this.slug}: "${word.value}" is wider than its ${width} wide paragraph`);
      const line = lines[lines.length - 1] ?? [];
      const before = line[line.length - 1];
      const gap = before ? space(before.type) : 0;
      if (used + gap + wide > room) {
        lines.push([word]);
        used = wide;
      } else {
        line.push(word);
        used += gap + wide;
      }
    }
    lines.forEach((line, i) => {
      const merged: Run[] = [];
      line.forEach((word, j) => {
        const last = merged[merged.length - 1];
        const lead = j ? ' ' : '';
        if (last && last.type === word.type && last.fill === word.fill) last.value += lead + word.value;
        else {
          if (last && lead) last.value += lead;
          merged.push({ ...word });
        }
      });
      this.phrase(x, y + i * leading, merged, on);
    });
  }

  wordmark(x: number, y: number, height: number, on: string) {
    const mark = wordmarks.en;
    const [left = 0, top = 0, , tall = 1] = mark.viewBox.split(' ').map(Number);
    const scale = (height / tall).toFixed(5);
    this.readable(this.colours.title, on, 'the wordmark', 4.5);
    this.parts.push(`<g transform="translate(${n(x)} ${n(y)}) scale(${scale}) translate(${-left} ${-top})"><path d="${mark.ink}" fill="${this.colours.title}"/><path d="${mark.dot}" fill="${this.colours.tones.card.line}"/></g>`);
  }

  zone(x: number, y: number, w: number, h: number) {
    this.rect(x, y, w, h, 14, this.colours.zone, this.colours.border);
  }

  node({ x, y, w, h, title, sub, surface = 'node', browser = false }: NodeOptions) {
    const c = this.colours;
    const fill = c[surface];
    this.rect(x, y, w, h, 10, fill, c.border);
    if (browser) this.chrome(x, y, w, fill);
    const top = browser ? bar : 0;
    const middle = y + top + (h - top) / 2;
    const room = w - 28;
    if (sub === undefined) {
      this.text(x + 14, middle + 5, title, type.title, c.title, fill, { within: room });
      return;
    }
    this.text(x + 14, middle - 3, title, type.title, c.title, fill, { within: room });
    this.text(x + 14, middle + 14, sub, type.sub, c.muted, fill, { within: room });
  }

  chrome(x: number, y: number, w: number, on: string) {
    this.line([x, y + bar], [x + w, y + bar], this.colours.border);
    for (const i of [0, 1, 2]) this.circle(x + 12 + i * 8, y + bar / 2, 2, mix(this.colours.muted, on, 0.55));
  }

  badge(x: number, y: number, value: number, tone: Tone, on: string) {
    const t = this.colours.tones[tone];
    this.circle(x, y, 12, on);
    this.circle(x, y, 9, t.badge);
    this.text(x, y + 3.9, String(value), type.badge, t.onBadge, t.badge, { anchor: 'middle' });
  }

  arrow(points: Point[], { tone = 'ink', badge, label }: ArrowOptions = {}) {
    const c = this.colours;
    const t = c.tones[tone];
    this.readable(t.line, c.canvas, 'an arrow', 3);
    const last = points[points.length - 1];
    const before = points[points.length - 2];
    if (!last || !before) throw new Error(`${this.slug}: an arrow needs at least two points`);
    const length = Math.hypot(last[0] - before[0], last[1] - before[1]);
    const ux = (last[0] - before[0]) / length;
    const uy = (last[1] - before[1]) / length;
    const head = 7;
    const half = 3.6;
    const base: Point = [last[0] - ux * head, last[1] - uy * head];
    const route = [...points.slice(0, -1), [last[0] - ux * (head - 1), last[1] - uy * (head - 1)] as Point];
    const radius = 8;
    let d = '';
    route.forEach((point, i) => {
      const prev = route[i - 1];
      const next = route[i + 1];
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
    this.parts.push(`<path d="${d}" fill="none" stroke="${t.line}" stroke-width="1.5" stroke-linecap="round"/>`);
    this.parts.push(`<path d="M${n(last[0])} ${n(last[1])}L${n(base[0] - uy * half)} ${n(base[1] + ux * half)}L${n(base[0] + uy * half)} ${n(base[1] - ux * half)}Z" fill="${t.line}"/>`);
    if (badge === undefined && label === undefined) return;
    const runs = points.slice(0, -1).map((point, i) => {
      const next = points[i + 1] ?? point;
      return { length: Math.hypot(next[0] - point[0], next[1] - point[1]), middle: [(point[0] + next[0]) / 2, (point[1] + next[1]) / 2] as Point };
    });
    const at = runs.reduce((best, run) => (run.length > best.length ? run : best)).middle;
    if (label === undefined) {
      if (badge !== undefined) this.badge(at[0], at[1], badge, tone, c.canvas);
      return;
    }
    const wide = widthOf(label, type.label);
    const lead = badge === undefined ? 0 : 24;
    const total = lead + wide;
    const left = at[0] - total / 2;
    const pad = 8 + (wide * (1 - fit)) / 2;
    this.rect(left - pad, at[1] - 11, total + pad * 2, 22, 11, c.canvas);
    if (badge !== undefined) this.badge(left + 9, at[1], badge, tone, c.canvas);
    this.text(left + lead, at[1] + 4.2, label, type.label, t.text, c.canvas);
  }

  svg(): string {
    const c = this.colours;
    const title = this.id('title');
    const desc = this.id('desc');
    const defs = this.defs.size ? `<defs>${[...this.defs].map(([id, d]) => `<path id="${id}" d="${d}"/>`).join('')}</defs>` : '';
    return (
      `<svg xmlns="http://www.w3.org/2000/svg" width="${this.width}" height="${this.height}" viewBox="0 0 ${this.width} ${this.height}" role="img" aria-labelledby="${title}" aria-describedby="${desc}"${this.lettering === 'text' ? ` font-family="${escape(families.sans.stack)}"` : ''}>` +
      `<title id="${title}">${escape(this.title)}</title><desc id="${desc}">${escape(this.desc)}</desc>${defs}` +
      `<rect x="0.5" y="0.5" width="${this.width - 1}" height="${this.height - 1}" rx="12" fill="${c.canvas}" stroke="${c.border}"/>` +
      this.parts.join('') +
      `</svg>\n`
    );
  }
}

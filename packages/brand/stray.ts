import { wordmarks } from './wordmark.ts';

type Point = { x: number; y: number };

export type Scene = {
  viewBox: string;
  ink: string;
  kept: string;
  home: Point;
  rest: Point;
  radius: number;
  trail: number[];
  stroke: number;
};

const dotsOf = (path: string) => path.split(/(?=M)/);

function scene(lang: 'en' | 'ar', start: string, home: Point, radius: number, rest: Point, viewBox: string, trail: number[], stroke: number): Scene {
  const mark = wordmarks[lang];
  const dots = dotsOf(mark.dot);
  if (!dots.some((d) => d.startsWith(start))) throw new Error(`the ${lang} wordmark has no dot starting at ${start}; update the stray scene to the new wordmark`);
  return { viewBox, ink: mark.ink, kept: dots.filter((d) => !d.startsWith(start)).join(''), home, rest, radius, trail, stroke };
}

export const scenes: Record<'en' | 'ar', Scene> = {
  en: scene('en', 'M644.0 180.0', { x: 686, y: 180 }, 42, { x: 2190, y: 470 }, '380 60 1870 580', [1950, 2018, 2086], 8),
  ar: scene('ar', 'M2910 -655', { x: 2910, y: -743 }, 88, { x: -330, y: -88 }, '-470 -1060 3660 1420', [-34, -128, -222], 12),
};

const escape = (value: string) => value.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');

export type StrayOptions = { label?: string; width?: number };

export function strayMarkup(lang: 'en' | 'ar', { label, width }: StrayOptions = {}): string {
  const s = scenes[lang];
  const ground = s.rest.y + s.radius;
  const tiny = s.radius / 5;
  const dots = s.trail.map((x, i) => `<circle cx="${x}" cy="${ground - tiny}" r="${tiny}" opacity="${(0.14 + i * 0.11).toFixed(2)}"/>`).join('');
  const sized = width ? ` width="${width}" height="${Math.round((width * Number(s.viewBox.split(' ')[3])) / Number(s.viewBox.split(' ')[2]))}"` : '';
  const dot = `<circle class="fd-stray-fill" cx="${s.rest.x}" cy="${s.rest.y}" r="${s.radius}" fill="#e5482c"/>`;
  const moving = label
    ? `<g class="fd-stray-dot" role="button" tabindex="0" aria-label="${escape(label)}"><g class="fd-stray-move"><g class="fd-stray-lift">` +
      `<circle class="fd-stray-ring" cx="${s.rest.x}" cy="${s.rest.y}" r="${s.radius * 1.45}" fill="none" stroke="currentColor" stroke-width="${s.radius * 0.22}" opacity="0"/>` +
      `<g class="fd-stray-squash">${dot}</g></g></g></g>`
    : dot;
  return (
    `<svg class="fd-stray" viewBox="${s.viewBox}"${sized} overflow="visible"${label ? ` style="--fd-stray-lift: ${-s.radius * 0.45}px"` : ' aria-hidden="true"'}>` +
    `<path class="fd-stray-ink" d="${s.ink}" fill="currentColor"/>` +
    (s.kept ? `<path class="fd-stray-kept" d="${s.kept}" fill="#e5482c"/>` : '') +
    `<circle class="fd-stray-socket" cx="${s.home.x}" cy="${s.home.y}" r="${s.radius}" fill="none" stroke="currentColor" stroke-width="${s.stroke}" stroke-dasharray="${s.stroke * 1.7} ${s.stroke * 1.9}" opacity="0.4"/>` +
    `<g class="fd-stray-trail" fill="currentColor">${dots}</g>` +
    moving +
    `</svg>`
  );
}

type Move = [number, number];

const place = ([x, y]: Move) => `translate(${x}px, ${y}px)`;

function arc(from: Move, to: Move, lift: number): Keyframe[] {
  const frames: Keyframe[] = [];
  const steps = 28;
  for (let i = 0; i <= steps; i++) {
    const t = i / steps;
    const x = from[0] + (to[0] - from[0]) * t;
    const y = from[1] + (to[1] - from[1]) * t - 4 * lift * t * (1 - t);
    frames.push({ transform: place([x, y]) });
  }
  return frames;
}

const squash: Keyframe[] = [
  { transform: 'scale(1, 1)' },
  { transform: 'scale(1.18, 0.8)', offset: 0.35 },
  { transform: 'scale(0.95, 1.06)', offset: 0.7 },
  { transform: 'scale(1, 1)' },
];

export function attachStray(root: Element, lang: 'en' | 'ar', onHome: () => void): () => void {
  const dot = root.querySelector<SVGGElement>('.fd-stray-dot');
  const move = root.querySelector<SVGGElement>('.fd-stray-move');
  const body = root.querySelector<SVGGElement>('.fd-stray-squash');
  if (!dot || !move || !body) return () => {};
  const s = scenes[lang];
  const home: Move = [s.home.x - s.rest.x, s.home.y - s.rest.y];
  const rise = Math.abs(home[1]);
  const tries = [
    { to: [home[0] * 0.3, 0] as Move, lift: rise * 0.55, back: true },
    { to: [home[0] * 0.62, 0] as Move, lift: rise * 0.9, back: true },
    { to: home, lift: rise * 0.35, back: false },
  ];
  const still = matchMedia('(prefers-reduced-motion: reduce)');
  let attempt = 0;
  let busy = false;
  let gone = false;
  let at: Move = [0, 0];

  const settle = (to: Move) => {
    at = to;
    move.style.transform = place(to);
  };

  const run = async (el: Element, frames: Keyframe[], options: KeyframeAnimationOptions) => {
    const animation = el.animate(frames, { fill: 'forwards', ...options });
    await animation.finished.catch(() => {});
    return animation;
  };

  const hop = async (to: Move, lift: number, duration: number) => {
    const flight = await run(move, arc(at, to, lift), { duration, easing: 'linear' });
    if (gone) return;
    settle(to);
    flight.cancel();
    const landing = await run(body, squash, { duration: 260, easing: 'ease-out' });
    landing.cancel();
  };

  const roll = async (to: Move) => {
    const rolling = await run(move, [{ transform: place(at) }, { transform: place(to) }], { duration: 560, easing: 'cubic-bezier(0.45, 0, 0.3, 1)' });
    if (gone) return;
    settle(to);
    rolling.cancel();
  };

  const arrive = () => {
    root.setAttribute('data-home', '');
    onHome();
  };

  const nudge = async () => {
    if (busy || gone) return;
    if (root.hasAttribute('data-home')) {
      if (still.matches) return;
      busy = true;
      await hop(at, s.radius, 320);
      busy = false;
      return;
    }
    if (still.matches) {
      settle(home);
      arrive();
      return;
    }
    const step = tries[Math.min(attempt, tries.length - 1)]!;
    attempt += 1;
    busy = true;
    const distance = Math.abs(step.to[0] - at[0]) / Math.abs(home[0]);
    await hop(step.to, step.lift, 380 + 420 * distance);
    if (gone) return;
    if (step.back) await roll([0, 0]);
    else arrive();
    busy = false;
  };

  const onKey = (event: KeyboardEvent) => {
    if (event.key !== 'Enter' && event.key !== ' ') return;
    event.preventDefault();
    void nudge();
  };
  const onClick = () => void nudge();
  dot.addEventListener('click', onClick);
  dot.addEventListener('keydown', onKey);

  return () => {
    gone = true;
    dot.removeEventListener('click', onClick);
    dot.removeEventListener('keydown', onKey);
    for (const animation of [...move.getAnimations(), ...body.getAnimations()]) animation.cancel();
  };
}

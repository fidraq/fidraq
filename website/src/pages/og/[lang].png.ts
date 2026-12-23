import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { wordmarks } from '@fidraq/brand/wordmark';
import type { APIRoute } from 'astro';
import sharp from 'sharp';
import { langs } from '../../lib/i18n';

const tokens = readFileSync(resolve(process.cwd(), '../packages/brand/tokens.css'), 'utf8');

function token(name: string): string {
  const value = tokens.match(new RegExp(`--fd-${name}: (#[0-9a-fA-F]{6});`))?.[1];
  if (!value) throw new Error(`packages/brand/tokens.css has no plain colour for --fd-${name}, which the share picture needs`);
  return value;
}

export function getStaticPaths() {
  return langs.map((lang) => ({ params: { lang } }));
}

export const GET: APIRoute = async ({ params }) => {
  const lang = langs.find((known) => known === params.lang);
  if (!lang) return new Response(null, { status: 404 });
  const mark = wordmarks[lang];
  const [, , width, height] = mark.viewBox.split(' ').map(Number);
  const tall = 150;
  const wide = (tall * width) / height;
  const picture = `<svg xmlns="http://www.w3.org/2000/svg" width="1200" height="630"><rect width="1200" height="630" fill="${token('background')}"/><svg x="${(1200 - wide) / 2}" y="${(630 - tall) / 2}" width="${wide}" height="${tall}" viewBox="${mark.viewBox}"><path fill="${token('foreground')}" d="${mark.ink}"/><path fill="${token('brand')}" d="${mark.dot}"/></svg></svg>`;
  return new Response(await sharp(Buffer.from(picture)).png().toBuffer(), { headers: { 'Content-Type': 'image/png' } });
};

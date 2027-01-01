import { existsSync, readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, join } from 'node:path';
import { bezelName, screen, type Finish } from './phone.ts';

const repo = join(dirname(createRequire(import.meta.url).resolve('./package.json')), '..', '..');

function bezelFile(finish: Finish): string {
  return join(repo, 'website', 'src', 'assets', 'apple-bezels', bezelName(finish));
}

export const bezels: Record<Finish, Buffer> = { silver: readFileSync(bezelFile('silver')), black: readFileSync(bezelFile('black')) };
export const desk = { width: 2880, height: 1800 };
export const compact = { width: 2048, height: 2200 };
export const hand = { width: screen.width, height: screen.height };

function pngSize(png: Uint8Array): { width: number; height: number } {
  const view = new DataView(png.buffer, png.byteOffset, png.byteLength);
  if (png.byteLength < 24 || view.getUint32(12) !== 0x49484452) throw new Error('this file is not a PNG');
  return { width: view.getUint32(16), height: view.getUint32(20) };
}

export function recorded(name: string, size: { width: number; height: number }): Buffer {
  const file = join(repo, 'website', 'src', 'recording', 'shots', `${name}.png`);
  if (!existsSync(file)) throw new Error(`website/src/recording/shots/${name}.png is missing: record it again with mise run record:website`);
  const png = readFileSync(file);
  const found = pngSize(png);
  if (found.width !== size.width || found.height !== size.height) throw new Error(`website/src/recording/shots/${name}.png is ${found.width} by ${found.height} pixels, but the README pictures and share cards are laid out for ${size.width} by ${size.height}: record it again with mise run record:website`);
  return png;
}

export function recordedRequest(lang: 'en' | 'ar'): string {
  const file = join(repo, 'website', 'src', 'recording', 'recording.json');
  const runs = JSON.parse(readFileSync(file, 'utf8')) as Record<string, { request?: { sent?: unknown } }>;
  const sent = runs[lang]?.request?.sent;
  if (typeof sent !== 'string') throw new Error(`website/src/recording/recording.json has no ${lang} request: record it again with mise run record:website`);
  return sent;
}

export function websiteText(lang: 'en' | 'ar', key: string): string {
  const file = join(repo, 'website', 'src', 'i18n', `${lang}.json`);
  const value = (JSON.parse(readFileSync(file, 'utf8')) as Record<string, unknown>)[key];
  if (typeof value !== 'string') throw new Error(`website/src/i18n/${lang}.json has no ${key}, which the fidraq.com share card prints`);
  return value;
}

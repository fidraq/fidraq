import { existsSync, readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, join } from 'node:path';
import { bezelName, type Finish } from './phone.ts';

const repo = join(dirname(createRequire(import.meta.url).resolve('./package.json')), '..', '..');

export function bezelFile(finish: Finish): string {
  return join(repo, 'website', 'src', 'assets', 'apple-bezels', bezelName(finish));
}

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
  if (found.width !== size.width || found.height !== size.height) throw new Error(`website/src/recording/shots/${name}.png is ${found.width} by ${found.height} pixels, but the README pictures are laid out for ${size.width} by ${size.height}: record it again with mise run record:website`);
  return png;
}

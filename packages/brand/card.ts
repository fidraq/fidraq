import { spawn } from 'node:child_process';
import { createRequire } from 'node:module';
import { dirname, join } from 'node:path';

export type Lang = 'en' | 'ar';

export type Card = {
  lang: Lang;
  title: string;
  kicker?: string;
  body?: string;
  address: string;
};

export const cardWidth = 2400;
export const cardHeight = 1260;

const khazina = join(dirname(createRequire(import.meta.url).resolve('@fidraq/brand/package.json')), '../../khazina');

export async function card(c: Card): Promise<Uint8Array> {
  const child = spawn('go', ['run', './cmd/sharecard'], { cwd: khazina, stdio: ['pipe', 'pipe', 'pipe'] });
  const png: Buffer[] = [];
  const errors: Buffer[] = [];
  child.stdout.on('data', (chunk: Buffer) => png.push(chunk));
  child.stderr.on('data', (chunk: Buffer) => errors.push(chunk));
  const sent = new Promise<void>((resolve, reject) => child.stdin.once('error', reject).end(JSON.stringify({ lang: c.lang, title: c.title, kicker: c.kicker, body: c.body, address: c.address }), resolve));
  const drawn = new Promise<Uint8Array>((resolve, reject) => {
    child.once('error', (error) => reject(new Error(`Go could not run the share card drawer in khazina/cmd/sharecard (run mise install to get Go): ${error.message}`, { cause: error })));
    child.once('close', (code) => {
      if (code !== 0) {
        reject(new Error(Buffer.concat(errors).toString().trim() || `the share card drawer stopped with code ${code}`));
        return;
      }
      const image = Buffer.concat(png);
      const size = image.length >= 24 && image.toString('latin1', 1, 4) === 'PNG' ? [image.readUInt32BE(16), image.readUInt32BE(20)] : [];
      if (size[0] !== cardWidth || size[1] !== cardHeight) reject(new Error(`the share card drawer sent a ${size.join(' by ') || 'non-PNG'} picture, but the pages announce ${cardWidth} by ${cardHeight}: make cardWidth and cardHeight in packages/brand/card.ts match khazina/internal/pkg/sharecard`));
      else resolve(new Uint8Array(image));
    });
  });
  const [image] = await Promise.all([drawn, sent.catch(() => undefined)]);
  return image;
}

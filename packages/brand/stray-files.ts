import { mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { strayMarkup } from './stray.ts';

const [dir] = process.argv.slice(2);
if (!dir) throw new Error('Pass the folder to write the still stray dot pictures into, like: bun stray-files.ts ../../khazina/internal/transport/checkout/pages/stray');
mkdirSync(dir, { recursive: true });
for (const lang of ['en', 'ar'] as const) {
  writeFileSync(join(dir, `${lang}.svg`), `${strayMarkup(lang, { width: 240 })}\n`);
}

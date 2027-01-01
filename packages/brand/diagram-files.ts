import { Resvg, initWasm } from '@resvg/resvg-wasm';
import { mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { join } from 'node:path';
import { diagrams, draw, themes } from './diagrams.ts';

const [dir] = process.argv.slice(2);
if (!dir) throw new Error('Pass the folder to write the diagrams into, like: bun diagram-files.ts diagrams');
const folders = { text: dir, outline: join(dir, 'github') } as const;
const letterings = ['text', 'outline'] as const;
const drawn = diagrams.filter((diagram) => diagram.raster === undefined);
const files: { path: string; data: string | Uint8Array }[] = drawn.flatMap((diagram) => themes.flatMap((theme) => letterings.map((lettering) => ({ path: join(folders[lettering], `${diagram.slug}-${theme}.svg`), data: draw(diagram, theme, lettering) }))));
await initWasm(readFileSync(createRequire(import.meta.url).resolve('@resvg/resvg-wasm/index_bg.wasm')));
for (const diagram of diagrams) {
  const { raster } = diagram;
  if (raster === undefined) continue;
  for (const theme of raster.themes) {
    const picture = new Resvg(draw(diagram, theme, 'outline'), { fitTo: { mode: 'width', value: diagram.width * raster.scale } });
    const name = raster.themes.length === 1 ? diagram.slug : `${diagram.slug}-${theme}`;
    files.push({ path: join(folders.outline, `${name}.png`), data: picture.render().asPng() });
  }
}
for (const folder of Object.values(folders)) {
  mkdirSync(folder, { recursive: true });
  for (const name of readdirSync(folder)) if (name.endsWith('.svg') || name.endsWith('.png')) rmSync(join(folder, name));
}
for (const file of files) writeFileSync(file.path, file.data);

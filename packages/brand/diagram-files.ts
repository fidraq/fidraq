import { mkdirSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { diagrams, draw, themes } from './diagrams.ts';

const [dir] = process.argv.slice(2);
if (!dir) throw new Error('Pass the folder to write the diagrams into, like: bun diagram-files.ts diagrams');
const folders = { text: dir, outline: join(dir, 'github') } as const;
const letterings = ['text', 'outline'] as const;
const files = diagrams.flatMap((diagram) => themes.flatMap((theme) => letterings.map((lettering) => ({ path: join(folders[lettering], `${diagram.slug}-${theme}.svg`), svg: draw(diagram, theme, lettering) }))));
for (const folder of Object.values(folders)) {
  mkdirSync(folder, { recursive: true });
  for (const name of readdirSync(folder)) if (name.endsWith('.svg')) rmSync(join(folder, name));
}
for (const file of files) writeFileSync(file.path, file.svg);

import { Resvg, initWasm } from '@resvg/resvg-wasm';
import { createRequire } from 'node:module';
import { existsSync, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import path from 'node:path';

const width = 60;

const [outDir, diwanDir] = process.argv.slice(2);
if (!outDir || !diwanDir) throw new Error('usage: bun flags.ts <output folder> <diwan folder> < regions, one region code per line');

const diwan = JSON.parse(readFileSync(path.join(diwanDir, 'package.json'), 'utf8')) as { dependencies: Record<string, string> };
const pinned = diwan.dependencies['flag-icons'];
const fromDiwan = createRequire(path.resolve(diwanDir, 'package.json'));
const flagIcons = path.dirname(fromDiwan.resolve('flag-icons/package.json'));
const installed = (JSON.parse(readFileSync(path.join(flagIcons, 'package.json'), 'utf8')) as { version: string }).version;
if (!pinned || installed !== pinned) throw new Error(`diwan pins flag-icons ${pinned} but ${installed} is installed: run mise run install`);

const source = path.join(flagIcons, 'flags', '4x3');
const files = readdirSync(source);

function flagFile(region: string): string {
  const code = region.toLowerCase();
  const own = `${code}.svg`;
  if (files.includes(own)) return own;
  const territory = files.filter((name) => name.endsWith(`-${code}.svg`));
  if (territory.length !== 1) throw new Error(`flag-icons ${installed} has no flag for ${region}: add one or drop the region from the picker`);
  return territory[0]!;
}

const regions = (await Bun.stdin.text()).split('\n').map((line) => line.trim()).filter(Boolean);
if (regions.length < 200) throw new Error(`expected the full list of phone regions on stdin, got ${regions.length}`);

await initWasm(readFileSync(createRequire(import.meta.url).resolve('@resvg/resvg-wasm/index_bg.wasm')));

if (existsSync(outDir)) rmSync(outDir, { recursive: true });
mkdirSync(outDir, { recursive: true });
for (const region of regions) {
  const svg = readFileSync(path.join(source, flagFile(region)), 'utf8');
  const png = new Resvg(svg, { fitTo: { mode: 'width', value: width } }).render().asPng();
  writeFileSync(path.join(outDir, `${region.toLowerCase()}.png`), png);
}

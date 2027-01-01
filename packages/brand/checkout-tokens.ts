import { readFileSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, join } from 'node:path';

const out = process.argv[2];
if (!out) throw new Error('usage: bun packages/brand/checkout-tokens.ts <the checkout brand.css to write>');

const here = dirname(createRequire(import.meta.url).resolve('./package.json'));
const tokens = readFileSync(join(here, 'tokens.css'), 'utf8');

function block(selector: string): string {
  const start = tokens.indexOf(selector);
  if (start < 0) throw new Error(`packages/brand/tokens.css has no ${selector} block`);
  return tokens.slice(start, tokens.indexOf('}', start));
}

const shared = ['paid', 'unavailable', 'final'].flatMap((tone) => [`status-${tone}`, `status-${tone}-foreground`]);
function colour(css: string, name: string, theme: string): string {
  const found = css.match(new RegExp(`--fd-${name}: (#[0-9a-f]{6});`));
  if (!found?.[1]) throw new Error(`packages/brand/tokens.css has no plain --fd-${name} colour in its ${theme} theme`);
  return found[1];
}

const light = block(':root {');
const dark = block(".dark,\n:root[data-theme='dark'] {");
const lines = shared.flatMap((name) => [`  --brand-${name}: ${colour(light, name, 'light')};`, `  --brand-${name}-dark: ${colour(dark, name, 'dark')};`]);
writeFileSync(out, `:root {\n${lines.join('\n')}\n}\n`);
console.log(`wrote ${out}, ${lines.length} colours shared with the checkout`);

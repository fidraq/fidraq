import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import type { AstroIntegration } from 'astro';

function htmlFiles(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name);
    if (statSync(path).isDirectory()) return htmlFiles(path);
    return name.endsWith('.html') ? [path] : [];
  });
}

function target(dist: string, pathname: string): string | undefined {
  const plain = join(dist, decodeURIComponent(pathname));
  if (pathname.endsWith('/')) return existsSync(join(plain, 'index.html')) ? join(plain, 'index.html') : undefined;
  if (existsSync(plain) && statSync(plain).isFile()) return plain;
  return undefined;
}

export function linkCheck(): AstroIntegration {
  return {
    name: 'fidraq-link-check',
    hooks: {
      'astro:build:done': ({ dir }) => {
        const dist = fileURLToPath(dir);
        const ids = new Map<string, Set<string>>();
        const idsOf = (file: string) => {
          let found = ids.get(file);
          if (!found) {
            found = new Set([...readFileSync(file, 'utf8').matchAll(/\sid="([^"]+)"/g)].map((m) => m[1]));
            ids.set(file, found);
          }
          return found;
        };
        const broken: string[] = [];
        for (const file of htmlFiles(dist)) {
          const page = `/${file.slice(dist.length).replace(/index\.html$/, '')}`;
          for (const [, href] of readFileSync(file, 'utf8').matchAll(/\shref="([^"]+)"/g)) {
            if (!href.startsWith('/') || href.startsWith('//')) continue;
            const [pathname, hash] = href.replace(/\?[^#]*/, '').split('#');
            const found = target(dist, pathname);
            if (!found) broken.push(`${page} links to ${href}, which does not exist`);
            else if (hash && found.endsWith('.html') && !idsOf(found).has(decodeURIComponent(hash))) broken.push(`${page} links to ${href}, but that page has no #${hash}`);
          }
        }
        if (broken.length > 0) throw new Error(`Broken links in the docs:\n${[...new Set(broken)].join('\n')}`);
      },
    },
  };
}

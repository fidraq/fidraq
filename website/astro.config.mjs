import { readdirSync, readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import sitemap from '@astrojs/sitemap';
import tailwindcss from '@tailwindcss/vite';
import { defineConfig } from 'astro/config';

const noTunnelNames = {
  name: 'no-tunnel-names',
  hooks: {
    'astro:build:done': ({ dir }) => {
      const root = fileURLToPath(dir);
      for (const name of readdirSync(root, { recursive: true })) {
        if (!/\.(html|js|css|json|xml|txt)$/.test(String(name))) continue;
        const found = readFileSync(`${root}/${name}`, 'utf8').match(/e2e-[a-z0-9-]+\.fidraq\.com/);
        if (found) throw new Error(`dist/${name} names the test tunnel (${found[0]}). Record again with "mise run record:website".`);
      }
    },
  },
};

export default defineConfig({
  site: 'https://fidraq.com',
  trailingSlash: 'always',
  server: { port: 4322 },
  devToolbar: { enabled: false },
  build: { inlineStylesheets: 'always' },
  vite: { plugins: [tailwindcss()] },
  i18n: {
    locales: ['en', 'ar'],
    defaultLocale: 'en',
    routing: { prefixDefaultLocale: false },
  },
  integrations: [
    noTunnelNames,
    sitemap({
      i18n: { defaultLocale: 'en', locales: { en: 'en', ar: 'ar' } },
      filter: (page) => !page.includes('/404'),
    }),
  ],
});

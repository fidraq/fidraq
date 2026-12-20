import { defineRouteMiddleware } from '@astrojs/starlight/route-data';
import { langs, localPath } from './lib/i18n';

type Entry = { type: 'link'; href: string } | { type: 'group'; entries: Entry[] };

const englishOnly = ['/api/', '/openapi/'];

function toEnglish(href: string): string {
  for (const lang of langs) {
    const prefix = localPath(lang, '');
    if (!prefix) continue;
    for (const path of englishOnly) {
      if (href.startsWith(`${prefix}${path}`)) return href.slice(prefix.length);
    }
  }
  return href;
}

function fix(entries: Entry[]) {
  for (const entry of entries) {
    if (entry.type === 'link') entry.href = toEnglish(entry.href);
    else fix(entry.entries);
  }
}

export const onRequest = defineRouteMiddleware((context) => {
  const route = context.locals.starlightRoute;
  fix(route.sidebar as Entry[]);
  for (const link of [route.pagination.prev, route.pagination.next]) {
    if (link) link.href = toEnglish(link.href);
  }
});

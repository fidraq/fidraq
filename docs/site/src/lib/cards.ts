import type { Card } from '@fidraq/brand/card';
import { getCollection } from 'astro:content';
import { docId, langOfDocId, langs, localPath, translator, type Lang } from './i18n';
import { referenceDescription, resources } from './openapi';
import { guides, referenceKey } from './sidebar';

export type ShareCard = Card & { page: string; image: string };

const site = new URL(import.meta.env.SITE);

function share(lang: Lang, page: string, title: string, kicker: string | undefined, body: string | undefined): ShareCard {
  const bare = page.replace(/^\/|\/$/g, '');
  return {
    lang,
    page,
    image: `/og/${bare || 'index'}.png`,
    title,
    kicker,
    body,
    address: `${site.host}${page === '/' ? '' : page}`,
  };
}

export async function shareCards(): Promise<ShareCard[]> {
  const docs = await getCollection('docs');
  const byId = new Map(docs.map((doc) => [doc.id, doc]));
  const reference = translator('en')(referenceKey);
  const guidePages = docs
    .filter((doc) => langOfDocId(doc.id) === 'en')
    .flatMap((english) =>
      langs.map((lang) => {
        const slug = english.id === 'index' ? '' : english.id;
        const doc = byId.get(lang === 'en' ? english.id : docId(lang, slug).replace(/\/$/, ''));
        if (!doc) throw new Error(`The docs page ${english.id} has no ${lang} translation, so it has no ${lang} share card. Write docs/site/src/content/docs/${docId(lang, slug || 'index')}.mdx.`);
        if (!slug) return share(lang, localPath(lang, '/'), doc.data.title, undefined, doc.data.description);
        const group = guides.find((g) => g.slugs.includes(slug));
        if (!group) throw new Error(`The docs page ${doc.id} is in no sidebar section, so its share card has no section name. Add it to guides in docs/site/src/lib/sidebar.ts.`);
        return share(lang, localPath(lang, `/${slug}/`), doc.data.title, translator(lang)(group.key), doc.data.description);
      }),
    );
  return [
    ...guidePages,
    share('en', '/api/', reference, undefined, referenceDescription),
    ...resources.map((r) => share('en', `/api/${r.slug}/`, r.title, reference, r.description)),
  ];
}

export async function shareCard(page: string): Promise<ShareCard | undefined> {
  return (await shareCards()).find((c) => c.page === page);
}

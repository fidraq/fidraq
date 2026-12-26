import type { Card } from '@fidraq/brand/card';
import { getCollection } from 'astro:content';
import { t } from './i18n';
import { referenceDescription, resources } from './openapi';
import { guides, referenceKey } from './sidebar';

export type ShareCard = Card & { page: string; image: string };

const site = new URL(import.meta.env.SITE);

function share(page: string, title: string, kicker: string | undefined, body: string | undefined): ShareCard {
  const bare = page.replace(/^\/|\/$/g, '');
  return {
    lang: 'en',
    page,
    image: `/og/${bare || 'index'}.png`,
    title,
    kicker,
    body,
    address: `${site.host}${page === '/' ? '' : page}`,
  };
}

export async function shareCards(): Promise<ShareCard[]> {
  const reference = t(referenceKey);
  const guidePages = (await getCollection('docs')).map((doc) => {
    if (doc.id === 'index') return share('/', doc.data.title, undefined, doc.data.description);
    const group = guides.find((g) => g.slugs.includes(doc.id));
    if (!group) throw new Error(`The docs page ${doc.id} is in no sidebar section, so its share card has no section name. Add it to guides in docs/site/src/lib/sidebar.ts.`);
    return share(`/${doc.id}/`, doc.data.title, t(group.key), doc.data.description);
  });
  return [
    ...guidePages,
    share('/api/', reference, undefined, referenceDescription),
    ...resources.map((r) => share(`/api/${r.slug}/`, r.title, reference, r.description)),
  ];
}

export async function shareCard(page: string): Promise<ShareCard | undefined> {
  return (await shareCards()).find((c) => c.page === page);
}

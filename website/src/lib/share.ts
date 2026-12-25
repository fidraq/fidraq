import type { Card } from '@fidraq/brand/card';
import { localPath, translator, type Lang } from './i18n';

export function shareCard(lang: Lang, site: URL): Card & { image: string } {
  const t = translator(lang);
  const home = new URL(localPath(lang, '/'), site);
  return {
    lang,
    image: new URL(`/og/${lang}.png`, site).href,
    title: t('hero.title'),
    body: t('hero.lede'),
    address: `${home.host}${home.pathname === '/' ? '' : home.pathname}`,
  };
}

import { translator, type Lang } from './i18n';

export function shareCard(lang: Lang, site: URL): { image: string; title: string } {
  return { image: new URL(`/og/${lang}.png`, site).href, title: translator(lang)('hero.title') };
}

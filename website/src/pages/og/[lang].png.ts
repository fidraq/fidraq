import { card } from '@fidraq/brand/card';
import type { APIRoute } from 'astro';
import { langs } from '../../lib/i18n';
import { shareCard } from '../../lib/share';

export function getStaticPaths() {
  return langs.map((lang) => ({ params: { lang } }));
}

export const GET: APIRoute = async ({ params, site }) => {
  const lang = langs.find((known) => known === params.lang);
  if (!lang) return new Response(null, { status: 404 });
  if (!site) throw new Error('website/astro.config.mjs has no site address, which the share cards print and link to');
  const png = await card(shareCard(lang, site)).catch((error: Error) => {
    throw new Error(`The share card for the ${lang} home page failed: ${error.message}`, { cause: error });
  });
  return new Response(png, { headers: { 'Content-Type': 'image/png' } });
};

import { drawn } from '@fidraq/brand/card';
import type { APIRoute } from 'astro';
import { langs } from '../../lib/i18n';

export function getStaticPaths() {
  return langs.map((lang) => ({ params: { lang } }));
}

export const GET: APIRoute = ({ params }) => {
  const lang = langs.find((known) => known === params.lang);
  if (!lang) return new Response(null, { status: 404 });
  return new Response(drawn(`share-fidraq-com-${lang}`), { headers: { 'Content-Type': 'image/png' } });
};

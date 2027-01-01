import { card, drawn } from '@fidraq/brand/card';
import type { APIRoute, GetStaticPaths } from 'astro';
import { shareCards } from '../../lib/cards';

const slugOf = (image: string) => image.replace(/^\/og\/|\.png$/g, '');

export const getStaticPaths: GetStaticPaths = async () => (await shareCards()).map((c) => ({ params: { slug: slugOf(c.image) } }));

export const GET: APIRoute = async ({ params }) => {
  const share = (await shareCards()).find((c) => slugOf(c.image) === params.slug);
  if (!share) return new Response(null, { status: 404 });
  if (share.page === '/') return new Response(drawn('share-docs'), { headers: { 'Content-Type': 'image/png' } });
  const png = await card(share).catch((error: Error) => {
    throw new Error(`The share card for the docs page ${share.page} failed: ${error.message}`, { cause: error });
  });
  return new Response(png, { headers: { 'Content-Type': 'image/png' } });
};

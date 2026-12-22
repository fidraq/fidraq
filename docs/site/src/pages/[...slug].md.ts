import type { APIRoute, GetStaticPaths } from 'astro';
import { getCollection } from 'astro:content';
import { langOfDocId } from '../lib/i18n';
import { pageMarkdown } from '../lib/markdown';

export const getStaticPaths: GetStaticPaths = async () => {
  const pages = await getCollection('docs');
  return pages
    .filter((p) => p.id !== 'index' && p.id !== 'ar')
    .map((p) => ({ params: { slug: p.id }, props: { lang: langOfDocId(p.id), title: p.data.title, description: p.data.description, body: p.body ?? '' } }));
};

export const GET: APIRoute = ({ props }) =>
  new Response(pageMarkdown(props.lang, props.title, props.description, props.body), {
    headers: { 'Content-Type': 'text/markdown; charset=utf-8' },
  });

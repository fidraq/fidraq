import type { APIRoute, GetStaticPaths } from 'astro';
import { getCollection } from 'astro:content';
import { pageMarkdown } from '../lib/markdown';

export const getStaticPaths: GetStaticPaths = async () => {
  const pages = await getCollection('docs');
  return pages
    .filter((p) => p.id !== 'index')
    .map((p) => ({ params: { slug: p.id }, props: { title: p.data.title, description: p.data.description, body: p.body ?? '' } }));
};

export const GET: APIRoute = ({ props }) =>
  new Response(pageMarkdown(props.title, props.description, props.body), {
    headers: { 'Content-Type': 'text/markdown; charset=utf-8' },
  });

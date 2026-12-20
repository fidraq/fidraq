import type { APIRoute, GetStaticPaths } from 'astro';
import { resourceMarkdown } from '../../lib/markdown';
import { resources } from '../../lib/openapi';

export const getStaticPaths: GetStaticPaths = () => resources.map((r) => ({ params: { resource: r.slug }, props: { resource: r } }));

export const GET: APIRoute = ({ props }) =>
  new Response(resourceMarkdown(props.resource), { headers: { 'Content-Type': 'text/markdown; charset=utf-8' } });

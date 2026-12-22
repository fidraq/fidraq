import type { APIRoute } from 'astro';
import { referenceIndexMarkdown } from '../lib/markdown';
import { apiInfo } from '../lib/openapi';

export const GET: APIRoute = () =>
  new Response(referenceIndexMarkdown(apiInfo.description), { headers: { 'Content-Type': 'text/markdown; charset=utf-8' } });

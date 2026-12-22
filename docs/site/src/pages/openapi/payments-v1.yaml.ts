import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import type { APIRoute } from 'astro';

export const GET: APIRoute = () =>
  new Response(readFileSync(resolve(process.cwd(), '../openapi/payments-v1.yaml'), 'utf8'), {
    headers: { 'Content-Type': 'application/yaml; charset=utf-8' },
  });

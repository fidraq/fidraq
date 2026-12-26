import { existsSync } from 'node:fs';
import { resolve } from 'node:path';

const docsSite = 'https://docs.fidraq.com';
const docsContent = resolve(process.cwd(), '../docs/site/src/content/docs');

export const github = 'https://github.com/fidraq/fidraq';
export const licence = `${github}/blob/main/LICENSE`;
export const contact = 'salam@fidraq.com';
export const apiReference = `${docsSite}/api/`;
export const openapiFile = `${docsSite}/openapi/payments-v1.yaml`;

export function docs(slug = ''): string {
  const page = slug || 'index';
  if (!existsSync(resolve(docsContent, `${page}.mdx`))) {
    throw new Error(`The website links to the docs page ${page}, which docs/site/src/content/docs does not have`);
  }
  return `${docsSite}/${slug ? `${slug}/` : ''}`;
}

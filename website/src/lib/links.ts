import { existsSync } from 'node:fs';
import { resolve } from 'node:path';
import type { Lang } from './i18n';

const docsSite = 'https://docs.fidraq.com';
const docsContent = resolve(process.cwd(), '../docs/site/src/content/docs');

export const github = 'https://github.com/fidraq/fidraq';
export const licence = `${github}/blob/main/LICENSE`;
export const contact = 'salam@fidraq.com';
export const apiReference = `${docsSite}/api/`;
export const openapiFile = `${docsSite}/openapi/payments-v1.yaml`;

export function docs(lang: Lang, slug = ''): string {
  const folder = lang === 'en' ? '' : `${lang}/`;
  const page = slug || 'index';
  if (!existsSync(resolve(docsContent, `${folder}${page}.mdx`))) {
    throw new Error(`The website links to the docs page ${folder}${page}, which docs/site/src/content/docs does not have`);
  }
  return `${docsSite}/${folder}${slug ? `${slug}/` : ''}`;
}

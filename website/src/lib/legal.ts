import type { MarkdownInstance } from 'astro';
import { langs, localPath, type Lang } from './i18n';

export const legalPages = ['terms', 'privacy'] as const;
export type LegalPage = (typeof legalPages)[number];

interface Front {
  title: string;
  description: string;
  version: string;
  updated: string;
}

const files = import.meta.glob<MarkdownInstance<Front>>('../legal/*/*.md', { eager: true });
const day = /^\d{4}-\d{2}-\d{2}$/;

export function legal(lang: Lang, page: LegalPage): MarkdownInstance<Front> {
  const found = files[`../legal/${lang}/${page}.md`];
  if (!found) throw new Error(`website/src/legal/${lang}/${page}.md is missing. Every legal page needs an English and an Arabic file.`);
  return found;
}

export function legalPath(lang: Lang, page: LegalPage): string {
  return localPath(lang, `/legal/${page}/`);
}

for (const page of legalPages) {
  const english = legal('en', page);
  for (const lang of langs) {
    const name = `website/src/legal/${lang}/${page}.md`;
    const file = legal(lang, page);
    const { frontmatter } = file;
    const sections = file.getHeadings().length;
    for (const field of ['title', 'description'] as const) {
      if (!frontmatter[field]) throw new Error(`${name} has no ${field}. Add it at the top of the file.`);
    }
    for (const field of ['version', 'updated'] as const) {
      if (!day.test(frontmatter[field])) throw new Error(`${name} needs ${field} as a quoted date like '2026-12-26'.`);
      if (frontmatter[field] !== english.frontmatter[field]) throw new Error(`${name} and the English page have a different ${field}. Change both languages together.`);
    }
    if (sections !== english.getHeadings().length) {
      throw new Error(`${name} has ${sections} sections and the English page has ${english.getHeadings().length}. Both languages must say the same things.`);
    }
    if (/[٠-٩۰-۹]/.test(`${frontmatter.title} ${frontmatter.description} ${file.rawContent()}`)) throw new Error(`${name} writes digits as ٠-٩. Use 0-9 in every language.`);
  }
}

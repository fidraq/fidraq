import en from '../i18n/en.json';
import ar from '../i18n/ar.json';

export type Lang = 'en' | 'ar';
export type Key = keyof typeof en;

const catalogs: Record<Lang, Record<Key, string>> = { en, ar };

for (const [lang, catalog] of Object.entries(catalogs)) {
  const missing = Object.keys(en).filter((key) => !(key in catalog));
  const extra = Object.keys(catalog).filter((key) => !(key in en));
  if (missing.length || extra.length) {
    throw new Error(`docs/site/src/i18n/${lang}.json does not match en.json. Missing: ${missing.join(', ') || 'none'}. Unknown: ${extra.join(', ') || 'none'}.`);
  }
}

const prefixes: Record<Lang, string> = { en: '', ar: '/ar' };

export const langs = Object.keys(prefixes) as Lang[];

export function pathIn(path: string, from: Lang, to: Lang): string {
  const bare = path.slice(prefixes[from].length) || '/';
  return localPath(to, bare);
}

export function selfName(lang: Lang): string {
  return catalogs[lang]['language.self'];
}

export function translator(lang: Lang) {
  return (key: Key, values: Record<string, string> = {}) =>
    catalogs[lang][key].replace(/\{(\w+)\}/g, (whole, name: string) => {
      if (!(name in values)) throw new Error(`${key} needs a value for {${name}}`);
      return values[name];
    });
}

export function sidebarLabel(key: Key) {
  return { label: catalogs.en[key], translations: Object.fromEntries(langs.filter((lang) => lang !== 'en').map((lang) => [lang, catalogs[lang][key]])) };
}

export function localPath(lang: Lang, path: string): string {
  return `${prefixes[lang]}${path}`;
}

export function docId(lang: Lang, slug: string): string {
  return localPath(lang, `/${slug}`).slice(1);
}

export function langOfDocId(id: string): Lang {
  return langs.find((lang) => prefixes[lang] && (id === prefixes[lang].slice(1) || id.startsWith(`${prefixes[lang].slice(1)}/`))) ?? 'en';
}

export function routeLang(url: URL): Lang {
  return langOfDocId(url.pathname.replace(/^\/+/, ''));
}

import ar from '../i18n/ar.json';
import en from '../i18n/en.json';

export type Lang = 'en' | 'ar';
export type Key = keyof typeof en;

const catalogs: Record<Lang, Record<Key, string>> = { en, ar };

for (const [lang, catalog] of Object.entries(catalogs)) {
  const missing = Object.keys(en).filter((key) => !(key in catalog));
  const extra = Object.keys(catalog).filter((key) => !(key in en));
  if (missing.length || extra.length) {
    throw new Error(`website/src/i18n/${lang}.json does not match en.json. Missing: ${missing.join(', ') || 'none'}. Unknown: ${extra.join(', ') || 'none'}.`);
  }
  const eastern = Object.entries(catalog).filter(([, text]) => /[٠-٩۰-۹]/.test(text));
  if (eastern.length) {
    throw new Error(`website/src/i18n/${lang}.json writes digits as ٠-٩ in ${eastern.map(([key]) => key).join(', ')}. Use 0-9 in every language.`);
  }
}

const prefixes: Record<Lang, string> = { en: '', ar: '/ar' };

export const langs: Lang[] = ['en', 'ar'];

export const dirs: Record<Lang, 'ltr' | 'rtl'> = { en: 'ltr', ar: 'rtl' };

export function other(lang: Lang): Lang {
  return lang === 'en' ? 'ar' : 'en';
}

export function localPath(lang: Lang, path: string): string {
  return `${prefixes[lang]}${path}`;
}

export function translator(lang: Lang) {
  return (key: Key, values: Record<string, string> = {}) =>
    catalogs[lang][key].replace(/\{(\w+)\}/g, (whole, name: string) => {
      if (!(name in values)) throw new Error(`${key} needs a value for {${name}}`);
      return values[name];
    });
}

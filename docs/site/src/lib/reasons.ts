import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { parse } from 'smol-toml';

type Message = string | Record<string, string>;

const read = (lang: string) =>
  (parse(readFileSync(resolve(process.cwd(), `../../khazina/internal/i18n/locales/${lang}.toml`), 'utf8')).messages ?? {}) as Record<string, Message>;

const text = (m: Message | undefined) => (typeof m === 'string' ? m : m?.other ?? '');

export function reasons(lang: 'en' | 'ar'): { reason: string; message: string }[] {
  const english = read('en');
  const chosen = read(lang);
  const all = Object.keys(english).sort();
  const missing = all.filter((r) => !text(chosen[r]));
  if (missing.length > 0) throw new Error(`these reasons have no ${lang} message: ${missing.join(', ')}`);
  return all.map((reason) => ({ reason, message: text(chosen[reason]) }));
}

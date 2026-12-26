import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { parse } from 'smol-toml';

type Message = string | Record<string, string>;

const messages = (parse(readFileSync(resolve(process.cwd(), '../../khazina/internal/i18n/locales/en.toml'), 'utf8')).messages ?? {}) as Record<string, Message>;

const text = (m: Message | undefined) => (typeof m === 'string' ? m : m?.other ?? '');

export function reasons(): { reason: string; message: string }[] {
  const all = Object.keys(messages).sort();
  const missing = all.filter((r) => !text(messages[r]));
  if (missing.length > 0) throw new Error(`these reasons have no English message in khazina/internal/i18n/locales/en.toml: ${missing.join(', ')}`);
  return all.map((reason) => ({ reason, message: text(messages[reason]) }));
}

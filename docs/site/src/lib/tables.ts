import cards from '../../../test-cards.json';
import statuses from '../../../http-statuses.json';
import { translator, type Lang } from './i18n';

export type Table = { head: string[]; rows: string[][] };

const spaced = (number: string) => number.replace(/(\d{4})(?=\d)/g, '$1 ');

export function statusTable(lang: Lang): Table {
  const t = translator(lang);
  const rows = new Map<number, { meanings: string[]; retry: boolean }>();
  for (const s of statuses.statuses) {
    const row = rows.get(s.http) ?? { meanings: [], retry: s.retry };
    row.meanings.push(s.meaning[lang]);
    rows.set(s.http, row);
  }
  return {
    head: [t('statuses.http'), t('statuses.meaning'), t('statuses.retry')],
    rows: [...rows].map(([http, row]) => [String(http), row.meanings.join('; '), t(row.retry ? 'statuses.retryYes' : 'statuses.retryNo')]),
  };
}

export function cardTable(lang: Lang): Table {
  const t = translator(lang);
  return {
    head: [t('cards.number'), t('cards.expiry'), t('cards.cvc'), t('cards.result')],
    rows: cards.cards.map((c) => [spaced(c.number), `${c.month}/${c.year}`, c.cvc, c.result[lang]]),
  };
}

export function markdownTable(table: Table, code: number[] = []): string {
  const cell = (text: string, i: number) => (code.includes(i) ? `\`${text}\`` : text.replace(/\|/g, '\\|'));
  return [`| ${table.head.join(' | ')} |`, `|${table.head.map(() => '---').join('|')}|`, ...table.rows.map((r) => `| ${r.map(cell).join(' | ')} |`)].join('\n');
}

import { existsSync, readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import type { ImageMetadata } from 'astro';
import type { Lang } from './i18n';

export const momentIds = ['request', 'page', 'bank', 'gateway', 'webhook', 'dashboard'] as const;
export type MomentId = (typeof momentIds)[number];

type Exchange = { sent: string; received?: string };

export type Recording = {
  recordTime: string;
  amount: string;
  currencyCode: string;
  toldMs: number;
  request: Exchange;
  gateway: Exchange;
  webhook: Exchange;
};

const file = resolve(process.cwd(), 'src/recording/recording.json');

const secrets = [/sk_(test|live)_[A-Za-z0-9]{8,}/, /whsec_[A-Za-z0-9+/=]{8,}/, /password/i, /\bauthorization"?\s*[:=]/i, /\b(bearer|basic)\s+[A-Za-z0-9+/_=.-]{8,}/i];

const proofKeys = /^(authenticationToken|acsTransactionId|dsTransactionId|threeDSServerTransactionId|accountAuthenticationValue|cavv|ucaf|xid)$/i;

function unmasked(value: unknown, parent = ''): string | undefined {
  if (!value || typeof value !== 'object') return undefined;
  for (const [key, held] of Object.entries(value)) {
    const proof = proofKeys.test(key) || (parent === '3ds' && key === 'transactionId');
    if (proof && typeof held === 'string') {
      if (!/^x+$/.test(held)) return key;
    } else {
      const found = unmasked(held, key);
      if (found) return found;
    }
  }
  return undefined;
}

function masked(gateway: any): string | undefined {
  const ids: [string, unknown][] = [
    ['merchant', gateway?.merchant],
    ['transaction.acquirer.merchantId', gateway?.transaction?.acquirer?.merchantId],
    ['transaction.terminal', gateway?.transaction?.terminal],
  ];
  return ids.find(([, value]) => value !== undefined && !(typeof value === 'string' && /^x+$/.test(value)))?.[0];
}

function load(): Record<Lang, Recording> {
  if (!existsSync(file)) throw new Error('src/recording/recording.json is missing. Make it with "mise run record:website".');
  const text = readFileSync(file, 'utf8');
  const leaked = secrets.find((pattern) => pattern.test(text));
  if (leaked) throw new Error(`src/recording/recording.json holds something that looks like a secret (${leaked.source}). Record it again without keys, passwords or Authorization headers.`);
  const tunnel = text.match(/e2e-[a-z0-9-]+\.fidraq\.com/);
  if (tunnel) throw new Error(`src/recording/recording.json names the test tunnel (${tunnel[0]}). Record it again with "mise run record:website", which writes the hosted addresses.`);
  const local = text.match(/\b(localhost|127\.0\.0\.1|\[::1\])\b/);
  if (local) throw new Error(`src/recording/recording.json names a local address (${local[0]}). Record it again with "mise run record:website", which writes the hosted addresses.`);
  const runs: Record<Lang, Recording> = JSON.parse(text);
  for (const lang of ['en', 'ar'] as const) {
    const run = runs[lang];
    if (!run) throw new Error(`src/recording/recording.json has no payment recorded in "${lang}"`);
    for (const part of ['request', 'gateway', 'webhook'] as const) {
      if (!run[part]?.sent) throw new Error(`src/recording/recording.json needs "sent" for "${part}" in "${lang}"`);
    }
    for (const side of [run.gateway.sent, run.gateway.received]) {
      const parsed = side ? JSON.parse(side) : undefined;
      const open = parsed ? (unmasked(parsed) ?? masked(parsed)) : undefined;
      if (open) throw new Error(`src/recording/recording.json shows the bank's "${open}" of the "${lang}" payment unmasked. Record it again with "mise run record:website", which masks it.`);
    }
    if (typeof run.toldMs !== 'number' || run.toldMs <= 0) throw new Error(`src/recording/recording.json needs "toldMs" in "${lang}": the time from the bank's answer to Fidraq's first try at sending the webhook`);
  }
  return runs;
}

const recordings = load();

export function recordingIn(lang: Lang): Recording {
  return recordings[lang];
}

const files = import.meta.glob<{ default: ImageMetadata }>('../recording/shots/*.png', { eager: true });

export type Shot = { light: ImageMetadata; dark?: ImageMetadata };

export function shot(name: string, lang?: Lang): Shot {
  const base = `../recording/shots/${name}${lang ? `-${lang}` : ''}`;
  const light = files[`${base}-light.png`] ?? files[`${base}.png`];
  if (!light) throw new Error(`The screenshot ${base.replace('../', 'src/')}.png is missing. Make it with "mise run record:website".`);
  return { light: light.default, dark: files[`${base}-dark.png`]?.default };
}

export function shots(names: string[], lang: Lang): Shot[] {
  return names.map((name) => shot(name, lang));
}

import { execFileSync } from 'child_process';
import fs from 'fs';
import os from 'os';
import path from 'path';

export type Certificates = { dir: string; ca: string; cert: string; key: string };

export function mailCertificates(host: string): Certificates {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'fidraq-e2e-mail-'));
  const at = (name: string) => path.join(dir, name);
  const openssl = (...args: string[]) => execFileSync('openssl', args, { stdio: ['ignore', 'ignore', 'inherit'] });
  openssl('req', '-x509', '-newkey', 'ec', '-pkeyopt', 'ec_paramgen_curve:P-256', '-nodes', '-days', '1', '-subj', '/CN=Fidraq e2e mail CA', '-addext', 'basicConstraints=critical,CA:TRUE', '-addext', 'keyUsage=critical,keyCertSign', '-keyout', at('ca.key'), '-out', at('ca.pem'));
  openssl('req', '-newkey', 'ec', '-pkeyopt', 'ec_paramgen_curve:P-256', '-nodes', '-subj', `/CN=${host}`, '-keyout', at('mail.key'), '-out', at('mail.csr'));
  fs.writeFileSync(at('mail.ext'), `subjectAltName=DNS:${host}\nextendedKeyUsage=serverAuth\n`);
  openssl('x509', '-req', '-in', at('mail.csr'), '-CA', at('ca.pem'), '-CAkey', at('ca.key'), '-CAcreateserial', '-days', '1', '-extfile', at('mail.ext'), '-out', at('mail.pem'));
  fs.chmodSync(at('mail.key'), 0o644);
  return { dir, ca: at('ca.pem'), cert: at('mail.pem'), key: at('mail.key') };
}

type Found = { messages: { ID: string; Subject: string }[] };

function mailpit(): string {
  const url = process.env.KHAZINA_TEST_MAILPIT_URL;
  if (!url) throw new Error('KHAZINA_TEST_MAILPIT_URL is not set: global setup sets it before any test runs');
  return url;
}

async function messagesTo(email: string): Promise<Found['messages']> {
  const res = await fetch(new URL(`/api/v1/search?query=${encodeURIComponent(`to:"${email}"`)}&limit=50`, mailpit()));
  if (!res.ok) throw new Error(`Mailpit answered ${res.status} when looking for mail to ${email}`);
  return ((await res.json()) as Found).messages;
}

export type Inbox = { email: string; seen: Set<string> };

export async function inbox(email: string): Promise<Inbox> {
  return { email, seen: new Set((await messagesTo(email)).map((m) => m.ID)) };
}

export async function newCode(box: Inbox): Promise<string | undefined> {
  const fresh = (await messagesTo(box.email)).find((m) => !box.seen.has(m.ID));
  return fresh?.Subject.match(/([0-9]{6})/)?.[1];
}

import { spawnSync } from 'child_process';
import { randomBytes } from 'crypto';
import fs from 'fs';
import os from 'os';
import path from 'path';

const root = path.resolve(import.meta.dir, '..', '..');
const localFile = path.join(root, 'mise.local.toml');
const ciTokenFile = path.join(root, '.cache', 'ci-tunnel-token');
const cert = path.join(os.homedir(), '.cloudflared', 'cert.pem');
const hadCert = fs.existsSync(cert);

function cloudflared(args: string[], what: string): string {
  const run = spawnSync('cloudflared', ['tunnel', '--origincert', cert, ...args], { encoding: 'utf8' });
  if (run.error) throw new Error(`cloudflared could not start, is it installed through mise? ${run.error.message}`);
  if (run.status !== 0) throw new Error(`cloudflared could not ${what}:\n${(run.stderr || run.stdout).trim()}`);
  return run.stdout.trim();
}

function readLocal(key: string): string {
  if (!fs.existsSync(localFile)) return '';
  const line = fs.readFileSync(localFile, 'utf8').split('\n').find((l) => l.startsWith(`${key} = `));
  return line ? JSON.parse(line.slice(key.length + 3)) : '';
}

function writeLocal(values: Record<string, string>) {
  let text = fs.existsSync(localFile) ? fs.readFileSync(localFile, 'utf8') : '# Local secrets, never committed. Production gets these from its own environment.\n[env]\n';
  for (const [key, value] of Object.entries(values)) {
    const line = `${key} = ${JSON.stringify(value)}`;
    const lines = text.split('\n');
    const at = lines.findIndex((l) => l.startsWith(`${key} = `));
    if (at >= 0) lines[at] = line;
    else lines.push(line);
    text = lines.join('\n');
  }
  fs.writeFileSync(localFile, text.endsWith('\n') ? text : `${text}\n`, { mode: 0o600 });
}

function tunnel(name: string, hostnames: string[]): string {
  const found = (JSON.parse(cloudflared(['list', '--name', name, '--output', 'json'], `look for the tunnel ${name}`) || 'null') ?? []) as { name: string }[];
  if (!found.some((t) => t.name === name)) cloudflared(['create', name], `create the tunnel ${name}`);
  for (const hostname of hostnames) cloudflared(['route', 'dns', '--overwrite-dns', name, hostname], `point ${hostname} at the tunnel ${name}`);
  console.log(`  ${name}: ${hostnames.join(', ')}`);
  return cloudflared(['token', name], `read the token of ${name}`);
}

async function authorizedDomain(): Promise<string> {
  const pem = fs.readFileSync(cert, 'utf8');
  const body = pem.match(/-----BEGIN ARGO TUNNEL TOKEN-----([\s\S]+?)-----END ARGO TUNNEL TOKEN-----/)?.[1];
  if (!body) throw new Error('the Cloudflare sign-in certificate has no tunnel token in it; delete ~/.cloudflared/cert.pem and run this again');
  const { zoneID, apiToken } = JSON.parse(Buffer.from(body.replace(/\s/g, ''), 'base64').toString('utf8')) as { zoneID: string; apiToken: string };
  const res = await fetch(`https://api.cloudflare.com/client/v4/zones/${zoneID}`, { headers: { Authorization: `Bearer ${apiToken}` }, signal: AbortSignal.timeout(30000) });
  const answer = (await res.json().catch(() => ({}))) as { success?: boolean; result?: { name: string } };
  if (!res.ok || !answer.success || !answer.result) throw new Error(`Cloudflare did not say which domain you authorized (HTTP ${res.status})`);
  return answer.result.name;
}

function suffix(): string {
  const host = readLocal('KHAZINA_TEST_TUNNEL_CHECKOUT_HOST');
  const known = host.match(/^e2e-checkout-([a-f0-9]{6})\./);
  return known ? known[1] : randomBytes(3).toString('hex');
}

try {
  if (!hadCert) {
    console.log('Opening Cloudflare in your browser: pick the domain and press Authorize.');
    const login = spawnSync('cloudflared', ['tunnel', 'login'], { stdio: 'inherit' });
    if (login.status !== 0 || !fs.existsSync(cert)) throw new Error('the Cloudflare sign-in did not finish');
  }
  const domain = await authorizedDomain();
  console.log(`Your tunnels go under ${domain}.`);
  const id = suffix();
  console.log('Tunnels, made or reused:');
  const e2eLocal = { checkout: `e2e-checkout-${id}.${domain}`, api: `e2e-api-${id}.${domain}` };
  const e2eToken = tunnel(`fidraq-e2e-${id}`, [e2eLocal.checkout, e2eLocal.api]);
  const devHost = `dev-${id}.${domain}`;
  const devToken = tunnel(`fidraq-dev-${id}`, [devHost]);
  const ci = { checkout: `e2e-checkout-ci.${domain}`, api: `e2e-api-ci.${domain}` };
  const ciToken = tunnel('fidraq-e2e-ci', [ci.checkout, ci.api]);
  writeLocal({
    KHAZINA_TEST_TUNNEL_TOKEN: e2eToken,
    KHAZINA_TEST_TUNNEL_CHECKOUT_HOST: e2eLocal.checkout,
    KHAZINA_TEST_TUNNEL_API_HOST: e2eLocal.api,
    KHAZINA_DEV_TUNNEL_TOKEN: devToken,
    KHAZINA_DEV_TUNNEL_HOST: devHost,
  });
  fs.mkdirSync(path.dirname(ciTokenFile), { recursive: true });
  fs.writeFileSync(ciTokenFile, ciToken, { mode: 0o600 });
  console.log(`\nSaved your tunnels in mise.local.toml. mise run test:e2e and mise run dev:public now use them; dev:public is at https://${devHost}`);
  console.log('\nFor CI, run this once from the repository root; it reads the token from a file and deletes the file:\n');
  console.log(`  gh secret set KHAZINA_TEST_TUNNEL_TOKEN < .cache/ci-tunnel-token && rm .cache/ci-tunnel-token`);
  console.log(`  gh variable set KHAZINA_TEST_TUNNEL_CHECKOUT_HOST --body ${ci.checkout}`);
  console.log(`  gh variable set KHAZINA_TEST_TUNNEL_API_HOST --body ${ci.api}\n`);
} catch (err) {
  console.error(err instanceof Error ? err.message : String(err));
  process.exitCode = 1;
} finally {
  if (!hadCert && fs.existsSync(cert)) {
    fs.rmSync(cert);
    console.log('Removed the Cloudflare sign-in certificate; only the tunnel tokens remain, and each can only connect its own tunnel.');
  }
}

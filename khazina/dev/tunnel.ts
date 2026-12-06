import { spawn } from 'child_process';
import { promises as dns } from 'dns';
import fs from 'fs';
import net from 'net';

export interface Tunnel {
  url: string;
  exited: Promise<number | null>;
  close: () => void;
}

interface Options {
  log?: string;
  onWait?: () => void;
}

const limitMs = 120000;
const pollMs = 1000;

export async function openTunnel(port: number, { log, onWait = () => {} }: Options = {}): Promise<Tunnel> {
  const metrics = await freePort();
  const output = log ? fs.openSync(log, 'w') : 'ignore';
  const child = spawn(
    'cloudflared',
    ['tunnel', '--no-autoupdate', '--protocol', 'http2', '--metrics', `127.0.0.1:${metrics}`, '--url', `http://127.0.0.1:${port}`],
    { stdio: ['ignore', output, output] },
  );
  const close = () => {
    if (child.exitCode === null && child.signalCode === null) child.kill('SIGTERM');
  };
  process.once('exit', close);
  const exited = new Promise<number | null>((resolve) => child.once('exit', resolve));
  const failed = new Promise<never>((_, reject) => {
    child.once('error', (err) => reject(new Error(`cloudflared could not start, is it installed through mise? ${err.message}`)));
    child.once('exit', (code) => reject(new Error(`cloudflared stopped with code ${code} before the tunnel was ready`)));
  });
  failed.catch(() => {});

  try {
    const url = await Promise.race([address(metrics, onWait), failed]);
    await Promise.race([published(new URL(url).hostname, onWait), failed]);
    return { url, exited, close };
  } catch (err) {
    close();
    throw err;
  }
}

async function address(metrics: number, onWait: () => void): Promise<string> {
  const base = `http://127.0.0.1:${metrics}`;
  await until('cloudflared never connected to Cloudflare', onWait, async () => (await fetch(`${base}/ready`)).status === 200);
  const { hostname } = (await (await fetch(`${base}/quicktunnel`)).json()) as { hostname?: string };
  if (!hostname) throw new Error('cloudflared is connected but has no quick tunnel address');
  return `https://${hostname}`;
}

async function published(hostname: string, onWait: () => void) {
  const resolver = new dns.Resolver({ timeout: 3000, tries: 1 });
  resolver.setServers(['1.1.1.1', '1.0.0.1']);
  await until('Cloudflare never published the tunnel address in DNS', onWait, async () => (await resolver.resolve4(hostname)).length > 0);
}

async function until(failure: string, onWait: () => void, check: () => Promise<boolean>) {
  const deadline = Date.now() + limitMs;
  for (;;) {
    if (await check().catch(() => false)) return;
    if (Date.now() > deadline) throw new Error(failure);
    onWait();
    await new Promise((resolve) => setTimeout(resolve, pollMs));
  }
}

function freePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const server = net.createServer();
    server.once('error', reject);
    server.listen(0, '127.0.0.1', () => {
      const { port } = server.address() as net.AddressInfo;
      server.close(() => resolve(port));
    });
  });
}

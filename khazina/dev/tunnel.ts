import { spawn } from 'child_process';
import { createHash } from 'crypto';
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

export interface FixedTunnel {
  urls: string[];
  exited: Promise<number | null>;
  close: () => void;
}

const limitMs = 120000;
const pollMs = 1000;

const tries = 3;

export async function openTunnel(port: number, options: Options = {}): Promise<Tunnel> {
  for (let attempt = 1; ; attempt++) {
    try {
      return await openOnce(port, options);
    } catch (err) {
      if (attempt === tries) throw err;
      console.warn(`Cloudflare tunnel try ${attempt} of ${tries} failed: ${err instanceof Error ? err.message : String(err)}`);
      await new Promise((resolve) => setTimeout(resolve, attempt * 5000));
    }
  }
}

export async function runFixedTunnel(token: string, hostnames: string[], port: number, { log, onWait = () => {} }: Options = {}): Promise<FixedTunnel> {
  const lock = await holdTunnel(token, hostnames[0]);
  let started: Cloudflared;
  try {
    started = await startCloudflared(['--url', `http://127.0.0.1:${port}`, 'run'], { TUNNEL_TOKEN: token }, log);
  } catch (err) {
    lock.close();
    throw err;
  }
  void started.exited.then(() => lock.close());
  try {
    await Promise.race([until('cloudflared never connected to Cloudflare with this tunnel token', onWait, started.gone, async () => (await fetch(`http://127.0.0.1:${started.metrics}/ready`)).status === 200), started.failed]);
    return { urls: hostnames.map((h) => `https://${h}`), exited: started.exited, close: started.stop };
  } catch (err) {
    started.stop();
    throw started.explain(err);
  }
}

function holdTunnel(token: string, hostname: string): Promise<net.Server> {
  const port = 20000 + (createHash('sha256').update(token).digest().readUInt16BE(0) % 20000);
  let told = false;
  return new Promise((resolve, reject) => {
    const attempt = () => {
      const server = net.createServer();
      server.once('error', (err: NodeJS.ErrnoException) => {
        if (err.code !== 'EADDRINUSE') return reject(err);
        if (!told) console.log(`Another run on this machine is using the tunnel for ${hostname}; waiting for it to finish`);
        told = true;
        setTimeout(attempt, 2000);
      });
      server.listen(port, '127.0.0.1', () => {
        server.unref();
        resolve(server);
      });
    };
    attempt();
  });
}

async function openOnce(port: number, { log, onWait = () => {} }: Options): Promise<Tunnel> {
  const started = await startCloudflared(['--url', `http://127.0.0.1:${port}`], {}, log);
  try {
    const url = await Promise.race([address(started.metrics, onWait, started.gone), started.failed]);
    await Promise.race([published(new URL(url).hostname, onWait, started.gone), started.failed]);
    return { url, exited: started.exited, close: started.stop };
  } catch (err) {
    started.stop();
    throw started.explain(err);
  }
}

interface Cloudflared {
  metrics: number;
  gone: AbortSignal;
  failed: Promise<never>;
  exited: Promise<number | null>;
  stop: () => void;
  explain: (err: unknown) => Error;
}

async function startCloudflared(args: string[], env: Record<string, string>, log?: string): Promise<Cloudflared> {
  const metrics = await freePort();
  const lines: string[] = [];
  const output = log ? fs.openSync(log, 'a') : 'ignore';
  const child = spawn('cloudflared', ['tunnel', '--no-autoupdate', '--protocol', 'http2', '--metrics', `127.0.0.1:${metrics}`, ...args], {
    stdio: ['ignore', 'pipe', 'pipe'],
    env: { ...process.env, KHAZINA_TEST_TUNNEL_TOKEN: '', KHAZINA_DEV_TUNNEL_TOKEN: '', ...env },
  });
  const keep = (chunk: Buffer) => {
    if (output !== 'ignore') fs.writeSync(output, chunk);
    lines.push(...chunk.toString().split('\n').filter(Boolean));
    lines.splice(0, Math.max(0, lines.length - 15));
  };
  child.stdout.on('data', keep);
  child.stderr.on('data', keep);
  const close = () => {
    if (child.exitCode === null && child.signalCode === null) child.kill('SIGTERM');
  };
  process.once('exit', close);
  const exited = new Promise<number | null>((resolve) => child.once('exit', resolve));
  const gone = new AbortController();
  child.once('exit', () => gone.abort());
  child.once('error', () => gone.abort());
  const failed = new Promise<never>((_, reject) => {
    child.once('error', (err) => reject(new Error(`cloudflared could not start, is it installed through mise? ${err.message}`)));
    child.once('exit', (code) => reject(new Error(`cloudflared stopped with code ${code} before the tunnel was ready`)));
  });
  failed.catch(() => {});
  const explain = (err: unknown) => new Error(`${err instanceof Error ? err.message : String(err)}. cloudflared said:\n${lines.join('\n')}`);
  return { metrics, gone: gone.signal, failed, exited, stop: close, explain };
}

async function address(metrics: number, onWait: () => void, gone: AbortSignal): Promise<string> {
  const base = `http://127.0.0.1:${metrics}`;
  await until('cloudflared never connected to Cloudflare', onWait, gone, async () => (await fetch(`${base}/ready`)).status === 200);
  const { hostname } = (await (await fetch(`${base}/quicktunnel`)).json()) as { hostname?: string };
  if (!hostname) throw new Error('cloudflared is connected but has no quick tunnel address');
  return `https://${hostname}`;
}

async function published(hostname: string, onWait: () => void, gone: AbortSignal) {
  const resolver = new dns.Resolver({ timeout: 3000, tries: 1 });
  resolver.setServers(['1.1.1.1', '1.0.0.1']);
  await until('Cloudflare never published the tunnel address in DNS', onWait, gone, async () => (await resolver.resolve4(hostname)).length > 0);
}

async function until(failure: string, onWait: () => void, gone: AbortSignal, check: () => Promise<boolean>) {
  const deadline = Date.now() + limitMs;
  for (;;) {
    if (gone.aborted) throw new Error('cloudflared stopped');
    if (await check().catch(() => false)) return;
    if (Date.now() > deadline) throw new Error(failure);
    if (gone.aborted) throw new Error('cloudflared stopped');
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

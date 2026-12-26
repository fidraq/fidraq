import fs from 'fs';
import path from 'path';
import { openTunnel, runFixedTunnel } from '../../../dev/tunnel';

export interface TunnelResult {
  process: { kill: () => void };
  publicUrl: string;
}

export async function startTunnel(edgePort: number, name: string): Promise<TunnelResult> {
  const log = path.resolve(__dirname, '..', 'logs', `tunnel-${name}.log`);
  fs.mkdirSync(path.dirname(log), { recursive: true });
  fs.writeFileSync(log, '');
  const tunnel = await openTunnel(edgePort, { log });
  await reachesTheEdge(tunnel.url);
  console.log(`✅ The ${name} tunnel is live at: ${tunnel.url}`);
  return { process: { kill: tunnel.close }, publicUrl: tunnel.url };
}

export function warnAboutQuickTunnels() {
  console.warn(
    '⚠️  KHAZINA_TEST_TUNNEL_TOKEN is not set, so this run opens two Cloudflare quick tunnels. Cloudflare gives quick tunnels no uptime guarantee, and in our runs it started refusing new ones with 429 after a few runs from one address. Run mise run setup:tunnels once to get a tunnel of your own; every later run uses it.',
  );
}

export interface FixedTunnelSettings {
  token: string;
  checkoutHost: string;
  apiHost: string;
}

export function fixedTunnelSettings(): FixedTunnelSettings | undefined {
  const token = process.env.KHAZINA_TEST_TUNNEL_TOKEN ?? '';
  if (!token) return undefined;
  const checkoutHost = process.env.KHAZINA_TEST_TUNNEL_CHECKOUT_HOST ?? '';
  const apiHost = process.env.KHAZINA_TEST_TUNNEL_API_HOST ?? '';
  if (!checkoutHost || !apiHost) throw new Error('KHAZINA_TEST_TUNNEL_TOKEN is set without KHAZINA_TEST_TUNNEL_CHECKOUT_HOST and KHAZINA_TEST_TUNNEL_API_HOST; run mise run setup:tunnels again');
  return { token, checkoutHost, apiHost };
}

export async function startFixedTunnel(settings: FixedTunnelSettings, edgePort: number): Promise<{ process: { kill: () => void }; checkoutUrl: string; apiUrl: string }> {
  const log = path.resolve(__dirname, '..', 'logs', 'tunnel-fixed.log');
  fs.mkdirSync(path.dirname(log), { recursive: true });
  fs.writeFileSync(log, '');
  const tunnel = await runFixedTunnel(settings.token, [settings.checkoutHost, settings.apiHost], edgePort, { log });
  const [checkoutUrl, apiUrl] = tunnel.urls;
  try {
    await Promise.all([reachesTheEdge(checkoutUrl), reachesTheEdge(apiUrl)]);
  } catch (err) {
    tunnel.close();
    throw new Error(`${err instanceof Error ? err.message : String(err)}; run mise run setup:tunnels again if the hostnames were changed in Cloudflare`);
  }
  console.log(`✅ The tunnel is live at ${checkoutUrl} and ${apiUrl}`);
  return { process: { kill: tunnel.close }, checkoutUrl, apiUrl };
}

async function reachesTheEdge(publicUrl: string) {
  const deadline = Date.now() + 60000;
  for (;;) {
    let last = '';
    const status = await fetch(`${publicUrl}/health`, { signal: AbortSignal.timeout(5000) }).then(
      (r) => r.status,
      (err: Error) => {
        last = `${err.name}: ${err.message}`;
        return 0;
      },
    );
    if (status === 404) return;
    if (Date.now() > deadline) throw new Error(`the tunnel does not reach the edge proxy (last answer ${status || last})`);
    await new Promise((resolve) => setTimeout(resolve, 1000));
  }
}

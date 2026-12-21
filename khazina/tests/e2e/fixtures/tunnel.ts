import fs from 'fs';
import path from 'path';
import { openTunnel } from '../../../dev/tunnel';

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

import fs from 'fs';
import path from 'path';
import localtunnel from 'localtunnel';

export interface TunnelResult {
  process: { kill: () => void };
  publicUrl: string;
}

export async function startTunnel(localPort: number): Promise<TunnelResult> {
  console.log(`🚇 Starting Localtunnel for port ${localPort}...`);
  const log = path.resolve(__dirname, '..', 'logs', 'tunnel.log');
  fs.mkdirSync(path.dirname(log), { recursive: true });
  fs.writeFileSync(log, '');
  const note = (line: string) => fs.appendFileSync(log, `${new Date().toISOString()} ${line}\n`);

  try {
    const tunnel = await localtunnel({ port: localPort });
    tunnel.on('error', (err: Error) => {
      note(`error ${err.message}`);
      console.log(`🚇 Localtunnel error: ${err.message}`);
    });
    tunnel.on('close', () => note('closed'));
    console.log(`✅ Localtunnel is live at: ${tunnel.url}`);

    return {
      process: { kill: () => tunnel.close() },
      publicUrl: tunnel.url,
    };
  } catch (err) {
    throw new Error(`Failed to start localtunnel: ${err instanceof Error ? err.message : 'Unknown error'}`);
  }
}

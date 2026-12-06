import { spawn } from 'child_process';
import fs from 'fs';
import path from 'path';
import { openTunnel } from './tunnel';

const shared = path.resolve(import.meta.dir, '.checkout-url');

console.log('Opening a Cloudflare quick tunnel, the first minute can be slow while its address reaches DNS');
const tunnel = await openTunnel(Number(process.env.PORT ?? '8080'), { onWait: () => process.stdout.write('.') });
fs.writeFileSync(shared, tunnel.url);

console.log(`\nPublic checkout: ${tunnel.url}`);
console.log('Open it on any device, phones included. 3-D Secure works here, unlike on localhost.');
console.log('mise run dev:sandbox and mise run dev:shop use this address while this runs.\n');

const khazina = spawn('watchexec', ['--restart', '--exts', 'go,sql,templ,js,css,toml', '--ignore', '*_templ.go', '--', 'templ generate && go run . migrate && go run .'], {
  cwd: path.resolve(import.meta.dir, '..'),
  stdio: 'inherit',
  env: { ...process.env, CHECKOUT_URL: tunnel.url, TRUSTED_PROXIES: '127.0.0.1/32,::1/128' },
});

process.once('exit', () => {
  fs.rmSync(shared, { force: true });
  khazina.kill('SIGTERM');
  tunnel.close();
});
process.once('SIGINT', () => process.exit(0));
process.once('SIGTERM', () => process.exit(0));
khazina.once('exit', (code) => process.exit(code ?? 1));
tunnel.exited.then(() => {
  console.error('cloudflared stopped, so the public checkout is gone');
  process.exit(1);
});

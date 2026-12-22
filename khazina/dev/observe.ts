import fs from 'fs';
import path from 'path';

const grafana = process.env.GRAFANA_URL ?? 'http://localhost:3300';
const auth = `Basic ${Buffer.from('admin:admin').toString('base64')}`;
const dashboards = path.resolve(import.meta.dir, '..', '..', 'deploy', 'helm', 'fidraq', 'dashboards');

const deadline = Date.now() + 120_000;
while (true) {
  const ready = await fetch(`${grafana}/api/health`).then((r) => r.ok, () => false);
  if (ready) break;
  if (Date.now() > deadline) throw new Error(`Grafana did not start at ${grafana} within two minutes; see docker compose logs observe`);
  await Bun.sleep(1000);
}

for (const name of fs.readdirSync(dashboards).filter((f) => f.endsWith('.json')).sort()) {
  const dashboard = JSON.parse(fs.readFileSync(path.join(dashboards, name), 'utf8'));
  const res = await fetch(`${grafana}/api/dashboards/db`, {
    method: 'POST',
    headers: { Authorization: auth, 'Content-Type': 'application/json' },
    body: JSON.stringify({ dashboard, overwrite: true }),
  });
  if (!res.ok) throw new Error(`Grafana refused ${name}: ${res.status} ${await res.text()}`);
  console.log(`Loaded ${dashboard.title}: ${grafana}/d/${dashboard.uid}`);
}
console.log(`Grafana: ${grafana} (admin / admin). Explore has Tempo for traces, Prometheus for metrics and Loki for logs.`);

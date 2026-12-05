import fs from 'fs';
import path from 'path';
import { test, expect, payerIP, tunnelHeaders } from '../fixtures/test';
import { checkoutSession, sandboxMerchant, watchForPolicyViolations } from '../fixtures/fidraq';

test('khazina serves on a database migrated by its own step', async ({ request }) => {
  const health = await request.get('/health', { headers: tunnelHeaders() });
  expect(health.status()).toBe(200);

  const login = await request.post('/fidraq.dashboard.auth.v1.AuthService/InitiateAuth', {
    headers: tunnelHeaders(),
    data: { email: 'e2e@example.com' },
  });
  expect(login.status()).toBe(200);
});

test('the tests never hold the gateway credentials, so no trace or report can leak them', () => {
  for (const name of ['KHAZINA_TEST_MPGS_BASE_URL', 'KHAZINA_TEST_MPGS_MERCHANT_ID', 'KHAZINA_TEST_MPGS_API_PASSWORD']) {
    expect(process.env[name], name).toBeUndefined();
  }
});

test('the browser reaches khazina as a public payer, so MPGS does not block it', async ({ page }) => {
  const log = process.env.KHAZINA_TEST_LOG!;
  const from = fs.statSync(log).size;
  const probe = `/payer-check-${crypto.randomUUID()}`;
  await page.goto(probe);

  await expect.poll(() => fs.readFileSync(log, 'utf8').slice(from)).toContain(probe);
  const line = fs.readFileSync(log, 'utf8').slice(from).split('\n').find((l) => l.includes(probe))!;
  expect(JSON.parse(line).remote).toBe(payerIP);
});

test('a stranger who knows the tunnel address reaches nothing', async () => {
  const edgeLog = path.resolve(__dirname, '..', 'logs', 'edge.log');
  const denials = () => fs.readFileSync(edgeLog, 'utf8').split('\n').filter((l) => l.includes(' deny POST /fidraq.dashboard.auth.v1.AuthService/InitiateAuth')).length;
  const before = denials();
  const base = process.env.KHAZINA_TEST_BASE_URL!;
  const { 'bypass-tunnel-reminder': reminder } = tunnelHeaders();

  for (const key of [undefined, 'not-the-key']) {
    const headers: Record<string, string> = { 'bypass-tunnel-reminder': reminder };
    if (key) headers['x-fidraq-e2e-key'] = key;
    expect((await fetch(`${base}/health`, { headers })).status).toBe(404);
    const login = await fetch(`${base}/fidraq.dashboard.auth.v1.AuthService/InitiateAuth`, {
      method: 'POST',
      headers: { ...headers, 'Content-Type': 'application/json' },
      body: JSON.stringify({ email: 'stranger@example.com' }),
    });
    expect(login.status).toBe(404);
  }

  expect(denials() - before).toBe(2);
});

test('the policy watcher itself sees a script the checkout blocks', async ({ page }) => {
  const merchant = await sandboxMerchant();
  const session = await checkoutSession(merchant, '1.000', 'Order 1004');
  const violations = await watchForPolicyViolations(page);

  await page.goto(session.url);
  await page.evaluate(() => {
    const script = document.createElement('script');
    script.src = 'https://scripts.example.com/steal.js';
    document.head.append(script);
  });

  await expect.poll(() => violations.length).toBeGreaterThan(0);
  expect(violations[0]).toContain('script-src');
});

import fs from 'fs';
import path from 'path';
import { test, expect, payerIP, tunnelHeaders } from '../fixtures/test';
import { ApiKeyService } from '@fidraq/proto/fidraq/dashboard/developer/v1/api_keys_pb';
import { apiKey, checkoutSession, dashboard, sandboxMerchant, watchForPolicyViolations } from '../fixtures/fidraq';

test('khazina serves on a database migrated by its own step', async ({ request }) => {
  const health = await request.get('/health', { headers: tunnelHeaders() });
  expect(health.status()).toBe(200);

  const login = await request.post(`${process.env.KHAZINA_TEST_DASHBOARD_URL}/api/fidraq.dashboard.auth.v1.AuthService/StartEmailSignIn`, {
    headers: tunnelHeaders(),
    data: { email: 'e2e@example.com' },
  });
  expect(login.status()).toBe(200);
});

test('the public API host serves no dashboard calls and takes no dashboard session', async ({ request }) => {
  const dashboard = await request.post(new URL('/api/fidraq.dashboard.workspace.v1.WorkspaceService/GetWorkspace', process.env.KHAZINA_TEST_API_URL).href, { headers: tunnelHeaders(), data: {} });
  expect(dashboard.status()).toBe(404);

  const { token } = await sandboxMerchant();
  const payments = await fetch(new URL('/fidraq.payments.v1.PaymentIntentService/ListPaymentIntents', process.env.KHAZINA_TEST_API_URL), {
    method: 'POST',
    headers: { ...tunnelHeaders(), 'Content-Type': 'application/json', Cookie: `__Host-fidraq_session=${token}` },
    body: '{}',
  });
  expect(payments.status).toBe(401);
  expect(await payments.text()).toContain('API_KEY_REQUIRED');
});

test('a key made in the dashboard works on the public API until it is revoked', async () => {
  const m = await sandboxMerchant();
  const { id, secret } = await apiKey(m.token, m.accountId);
  const list = () => fetch(new URL('/fidraq.payments.v1.PaymentIntentService/ListPaymentIntents', process.env.KHAZINA_TEST_API_URL), {
    method: 'POST',
    headers: { ...tunnelHeaders(), 'Content-Type': 'application/json', Authorization: `Bearer ${secret}` },
    body: '{}',
  });
  expect((await list()).status).toBe(200);

  await dashboard(ApiKeyService, m.token).deleteApiKey({ apiKeyId: id });
  const revoked = await list();
  expect(revoked.status).toBe(401);
  expect(await revoked.text()).toContain('API_KEY_INVALID');
});

test('the checkout host serves the checkout and nothing of the API', async ({ request }) => {
  const script = await request.get('/assets/v1/fidraq.js', { headers: tunnelHeaders() });
  expect(script.status()).toBe(200);

  for (const method of ['api/fidraq.dashboard.auth.v1.AuthService/StartEmailSignIn', 'fidraq.dashboard.auth.v1.AuthService/StartEmailSignIn', 'fidraq.payments.v1.PaymentIntentService/ListPaymentIntents']) {
    const res = await request.post(`/${method}`, { headers: tunnelHeaders(), data: {} });
    expect(res.status(), method).toBe(404);
  }
  const files = await request.get(new URL('/assets/v1/fidraq.js', process.env.KHAZINA_TEST_API_URL).href, { headers: tunnelHeaders() });
  expect(files.status(), 'the API host serves no checkout files').toBe(404);
});

test('the tests never hold the gateway credentials, so no trace or report can leak them', () => {
  for (const name of ['KHAZINA_TEST_MPGS_BASE_URL', 'KHAZINA_TEST_MPGS_MERCHANT_ID', 'KHAZINA_TEST_MPGS_API_PASSWORD', 'KHAZINA_TEST_MPGS_NOTIFICATION_SECRET']) {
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
  const denials = () => fs.readFileSync(edgeLog, 'utf8').split('\n').filter((l) => l.includes(' deny POST /api/fidraq.dashboard.auth.v1.AuthService/StartEmailSignIn')).length;
  const before = denials();
  const base = process.env.KHAZINA_TEST_BASE_URL!;
  for (const key of [undefined, 'not-the-key']) {
    const headers: Record<string, string> = {};
    if (key) headers['x-fidraq-e2e-key'] = key;
    expect((await fetch(`${base}/health`, { headers })).status).toBe(404);
    const login = await fetch(`${base}/api/fidraq.dashboard.auth.v1.AuthService/StartEmailSignIn`, {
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

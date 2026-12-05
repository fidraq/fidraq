import fs from 'fs';
import { APIRequestContext, expect, Page } from '@playwright/test';

export const challengeCard = { number: '5123450000000008', month: '01', year: '39', cvc: '100' };
export const declinedCard = { number: '5123456789012346', month: '05', year: '39', cvc: '100' };

export function sandboxGateway() {
  const host = process.env.KHAZINA_TEST_MPGS_BASE_URL?.replace(/^https:\/\//, '').replace(/\/$/, '');
  const merchantId = process.env.KHAZINA_TEST_MPGS_MERCHANT_ID;
  const password = process.env.KHAZINA_TEST_MPGS_API_PASSWORD;
  if (!host || !merchantId || !password) {
    throw new Error('the e2e tests pay through the MPGS sandbox: set KHAZINA_TEST_MPGS_* in mise.local.toml (mise run setup creates it)');
  }
  return { host, merchantId, password };
}

async function call<T>(request: APIRequestContext, method: string, body: object, token?: string): Promise<T> {
  const res = await request.post(`/${method}`, {
    data: body,
    headers: token ? { Authorization: `Bearer ${token}` } : {},
  });
  const text = await res.text();
  expect(res.status(), `${method}: ${text}`).toBe(200);
  return JSON.parse(text) as T;
}

async function signInLink(email: string): Promise<string> {
  const logFile = process.env.KHAZINA_TEST_LOG;
  if (!logFile) {
    throw new Error('KHAZINA_TEST_LOG is not set: global setup writes the backend log there');
  }
  const pattern = new RegExp(`to '${email.replace(/[.+]/g, '\\$&')}'[\\s\\S]*?token=([0-9a-f-]{36})`);
  for (let i = 0; i < 50; i++) {
    const match = fs.readFileSync(logFile, 'utf-8').match(pattern);
    if (match) {
      return match[1];
    }
    await new Promise((resolve) => setTimeout(resolve, 200));
  }
  throw new Error(`no sign-in email for ${email} in the backend log`);
}

export type Merchant = { token: string; accountId: string };

export async function merchantWithSandboxGateway(request: APIRequestContext): Promise<Merchant> {
  const email = `merchant-${Date.now()}@example.com`;
  await call(request, 'fidraq.dashboard.auth.v1.AuthService/InitiateAuth', { email });
  const { accessToken } = await call<{ accessToken: string }>(request, 'fidraq.dashboard.auth.v1.AuthService/CompleteAuth', { token: await signInLink(email) });
  const workspace = await call<{ organizations: { projects: { id: string }[] }[] }>(request, 'fidraq.dashboard.workspace.v1.WorkspaceService/GetWorkspace', {}, accessToken);
  const accountId = workspace.organizations[0].projects[0].id;

  const gateway = sandboxGateway();
  const connected = await call<{ id: string }>(request, 'fidraq.dashboard.gateway.v1.GatewayService/CreateGateway', {
    accountId,
    environment: 'ENVIRONMENT_SANDBOX',
    displayName: 'Credimax sandbox',
    mpgs: { host: gateway.host, merchantId: gateway.merchantId, password: gateway.password },
  }, accessToken);
  await call(request, 'fidraq.dashboard.gateway.v1.GatewayService/ActivateGateway', { gatewayId: connected.id }, accessToken);
  return { token: accessToken, accountId };
}

export async function checkoutSession(request: APIRequestContext, m: Merchant, amount: string, description: string): Promise<{ id: string; url: string }> {
  return call(request, 'fidraq.payments.v1.CheckoutSessionService/CreateCheckoutSession', {
    accountId: m.accountId,
    environment: 'ENVIRONMENT_SANDBOX',
    amount,
    currencyCode: 'BHD',
    description,
    ttl: '3600s',
  }, m.token);
}

export async function paymentLink(request: APIRequestContext, m: Merchant, amount: string, description: string): Promise<{ id: string; url: string }> {
  return call(request, 'fidraq.payments.v1.PaymentLinkService/CreatePaymentLink', {
    accountId: m.accountId,
    environment: 'ENVIRONMENT_SANDBOX',
    amount,
    currencyCode: 'BHD',
    description,
  }, m.token);
}

export async function checkoutStatus(request: APIRequestContext, m: Merchant, sessionId: string): Promise<{ state: string; paymentIntent: { state: string } }> {
  return call(request, 'fidraq.payments.v1.CheckoutSessionService/GetCheckoutSession', { checkoutSessionId: sessionId }, m.token);
}

export async function watchForPolicyViolations(page: Page): Promise<string[]> {
  const violations: string[] = [];
  const ours = new URL(process.env.KHAZINA_TEST_BASE_URL ?? '').origin;
  await page.exposeBinding('reportPolicyViolation', ({ frame }, violation: string) => {
    if (new URL(frame.url()).origin === ours) {
      violations.push(violation);
    }
  });
  await page.addInitScript(() => {
    document.addEventListener('securitypolicyviolation', (event) => {
      if (event.disposition === 'enforce') {
        const report = (window as unknown as { reportPolicyViolation: (violation: string) => void }).reportPolicyViolation;
        report(`${event.effectiveDirective} blocked ${event.blockedURI} on ${event.documentURI}`);
      }
    });
  });
  page.on('pageerror', (error) => violations.push(`page error: ${error.message}`));
  return violations;
}

export async function fillCard(page: Page, card: typeof challengeCard, name: string) {
  const fields: [string, string][] = [
    ['card-number', card.number],
    ['expiry-month', card.month],
    ['expiry-year', card.year],
    ['security-code', card.cvc],
    ['name-on-card', name],
  ];
  for (const [id, value] of fields) {
    const frame = page.locator(`#${id}`).locator('xpath=..').locator('iframe').contentFrame();
    const input = frame.locator('input:not([aria-hidden="true"])');
    await input.click();
    await input.pressSequentially(value, { delay: 20 });
  }
}

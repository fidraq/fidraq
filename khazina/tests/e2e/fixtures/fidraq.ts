import fs from 'fs';
import { expect, Page } from '@playwright/test';
import { tunnelHeaders } from './edge';

export const challengeCard = { number: '5123450000000008', month: '01', year: '39', cvc: '100' };
export const declinedCard = { number: '5123456789012346', month: '05', year: '39', cvc: '100' };

export async function call<T>(method: string, body: object, token?: string): Promise<T> {
  const headers: Record<string, string> = { 'Content-Type': 'application/json', ...tunnelHeaders() };
  if (token) {
    headers.Authorization = `Bearer ${token}`;
  }
  const res = await fetch(new URL(`/${method}`, process.env.KHAZINA_TEST_BASE_URL), { method: 'POST', headers, body: JSON.stringify(body) });
  const text = await res.text();
  if (res.status !== 200) {
    throw new Error(`${method} answered ${res.status}: ${text}`);
  }
  return JSON.parse(text) as T;
}

const sandboxMerchantEmail = 'sandbox-merchant@example.com';

async function oneAtATime<T>(lock: string, work: () => Promise<T>): Promise<T> {
  const deadline = Date.now() + 60000;
  for (;;) {
    try {
      fs.closeSync(fs.openSync(lock, 'wx'));
      break;
    } catch (err) {
      if ((err as NodeJS.ErrnoException).code !== 'EEXIST') throw err;
      if (Date.now() > deadline) throw new Error(`another worker held ${lock} for a minute`);
      await new Promise((resolve) => setTimeout(resolve, 50));
    }
  }
  try {
    return await work();
  } finally {
    fs.rmSync(lock, { force: true });
  }
}

async function signIn(email: string): Promise<string> {
  const logFile = process.env.KHAZINA_TEST_LOG;
  if (!logFile) {
    throw new Error('KHAZINA_TEST_LOG is not set: global setup writes the backend log there');
  }
  return oneAtATime(`${logFile}.sign-in.lock`, () => signInAlone(logFile, email));
}

async function signInAlone(logFile: string, email: string): Promise<string> {
  const before = fs.statSync(logFile).size;
  await call('fidraq.dashboard.auth.v1.AuthService/InitiateAuth', { email });
  const pattern = new RegExp(`to '${email.replace(/[.+]/g, '\\$&')}'[\\s\\S]*?token=([0-9a-f-]{36})`);
  for (let i = 0; i < 50; i++) {
    const match = fs.readFileSync(logFile, 'utf-8').slice(before).match(pattern);
    if (match) {
      const { accessToken } = await call<{ accessToken: string }>('fidraq.dashboard.auth.v1.AuthService/CompleteAuth', { token: match[1] });
      return accessToken;
    }
    await new Promise((resolve) => setTimeout(resolve, 200));
  }
  throw new Error(`no sign-in email for ${email} in the backend log`);
}

export type Merchant = { token: string; accountId: string };

export async function sandboxMerchant(): Promise<Merchant> {
  const token = await signIn(sandboxMerchantEmail);
  const workspace = await call<{ organizations: { projects: { id: string }[] }[] }>('fidraq.dashboard.workspace.v1.WorkspaceService/GetWorkspace', {}, token);
  return { token, accountId: workspace.organizations[0].projects[0].id };
}

export async function checkoutSession(m: Merchant, amount: string, description: string): Promise<{ id: string; url: string }> {
  return call('fidraq.payments.v1.CheckoutSessionService/CreateCheckoutSession', {
    accountId: m.accountId,
    environment: 'ENVIRONMENT_SANDBOX',
    amount,
    currencyCode: 'BHD',
    description,
    ttl: '3600s',
  }, m.token);
}

export async function paymentLink(m: Merchant, amount: string, description: string): Promise<{ id: string; url: string }> {
  return call('fidraq.payments.v1.PaymentLinkService/CreatePaymentLink', {
    accountId: m.accountId,
    environment: 'ENVIRONMENT_SANDBOX',
    amount,
    currencyCode: 'BHD',
    description,
  }, m.token);
}

export async function checkoutStatus(m: Merchant, sessionId: string): Promise<{ state: string; paymentIntent: { state: string } }> {
  return call('fidraq.payments.v1.CheckoutSessionService/GetCheckoutSession', { checkoutSessionId: sessionId }, m.token);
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

export async function cardFormReady(page: Page) {
  const ready = page.locator('[data-pay-form][data-card-ready]');
  const unavailable = page.locator('[data-card-unavailable]:not([hidden])');
  await expect(ready.or(unavailable)).toBeAttached({ timeout: 30000 });
  if (await unavailable.count()) {
    throw new Error('the page gave up on the MPGS card form and told the customer it did not load');
  }
  const narrow = await page.locator('.cell > iframe').evaluateAll((frames) =>
    frames.filter((f) => f.getBoundingClientRect().width < 20).map((f) => f.id),
  );
  expect(narrow, 'every secure card field takes real space in its cell').toEqual([]);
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
    const frame = page.locator(`iframe[id="#${id}"]`).contentFrame();
    const input = frame.locator('input:not([aria-hidden="true"])');
    await input.click();
    await input.pressSequentially(value, { delay: 20 });
  }
}

export async function expectPaid(page: Page, timeout = 60000) {
  const failed = page.locator('[data-screen="failed"]');
  await expect(page.locator('[data-screen="paid"]:not([hidden]), [data-screen="failed"]:not([hidden])')).toBeVisible({ timeout });
  if (await failed.isVisible()) {
    throw new Error(`the payment failed instead of paying: ${await failed.locator('[data-failure]').textContent()}`);
  }
}

import fs from 'fs';
import { expect, FrameLocator, Page } from '@playwright/test';
import { tunnelHeaders } from './edge';

import testCards from '../../../../docs/test-cards.json' with { type: 'json' };

const card = (name: string) => {
  const found = testCards.cards.find((c) => c.name === name);
  if (!found) throw new Error(`docs/test-cards.json has no ${name} card`);
  return { number: found.number, month: found.month, year: found.year, cvc: found.cvc };
};

export const challengeCard = card('challenge');
export const declinedCard = card('declined');
export const frictionlessCard = card('frictionless');

const sessionCookie = '__Host-fidraq_session';
const signInCookie = '__Host-fidraq_sign_in';

function baseFor(method: string, session?: string): string | undefined {
  if (session || method.startsWith('fidraq.dashboard.')) return `${process.env.KHAZINA_TEST_DASHBOARD_URL}/api`;
  return process.env.KHAZINA_TEST_API_URL;
}

async function send(method: string, body: object, cookies: Record<string, string>, session?: string): Promise<Response> {
  const headers: Record<string, string> = { 'Content-Type': 'application/json', ...tunnelHeaders() };
  const pairs = Object.entries(cookies).map(([name, value]) => `${name}=${value}`);
  if (pairs.length > 0) headers.Cookie = pairs.join('; ');
  return fetch(`${baseFor(method, session)}/${method}`, { method: 'POST', headers, body: JSON.stringify(body) });
}

export async function call<T>(method: string, body: object, session?: string): Promise<T> {
  const res = await send(method, body, session ? { [sessionCookie]: session } : {}, session);
  const text = await res.text();
  if (res.status !== 200) {
    throw new Error(`${method} answered ${res.status}: ${text}`);
  }
  return JSON.parse(text) as T;
}

function cookieFrom(res: Response, name: string): string {
  for (const line of res.headers.getSetCookie()) {
    const [pair] = line.split(';');
    const at = pair.indexOf('=');
    if (pair.slice(0, at) === name && at + 1 < pair.length) return pair.slice(at + 1);
  }
  throw new Error(`the answer set no ${name} cookie`);
}

const sandboxMerchantEmail = 'sandbox-merchant@example.com';
const sandboxOrganizationRequest = '3f6c1d2e-8a4b-4c7d-9e1f-5a2b6c8d0e4f';

export async function signIn(email: string): Promise<string> {
  const logFile = process.env.KHAZINA_TEST_LOG;
  if (!logFile) {
    throw new Error('KHAZINA_TEST_LOG is not set: global setup writes the backend log there');
  }
  const before = fs.statSync(logFile).size;
  const started = await send('fidraq.dashboard.auth.v1.AuthService/StartEmailSignIn', { email }, {});
  if (started.status !== 200) throw new Error(`StartEmailSignIn answered ${started.status}: ${await started.text()}`);
  const browser = cookieFrom(started, signInCookie);
  const pattern = new RegExp(`to '${email.replace(/[.+]/g, '\\$&')}', with subject: '[^']*?([0-9]{6})'`);
  for (let i = 0; i < 50; i++) {
    const match = fs.readFileSync(logFile, 'utf-8').slice(before).match(pattern);
    if (match) {
      const verified = await send('fidraq.dashboard.auth.v1.AuthService/VerifyEmailCode', { code: match[1] }, { [signInCookie]: browser });
      if (verified.status !== 200) throw new Error(`VerifyEmailCode answered ${verified.status}: ${await verified.text()}`);
      return cookieFrom(verified, sessionCookie);
    }
    await new Promise((resolve) => setTimeout(resolve, 200));
  }
  throw new Error(`no sign-in email for ${email} in the backend log`);
}

export type Merchant = { token: string; accountId: string; secret: string };

export async function sandboxMerchant(): Promise<Merchant> {
  const token = process.env.KHAZINA_TEST_MERCHANT_SESSION ?? (await signIn(sandboxMerchantEmail));
  process.env.KHAZINA_TEST_MERCHANT_SESSION = token;
  const organization = await call<{ accounts: { id: string }[] }>(
    'fidraq.dashboard.workspace.v1.WorkspaceService/CreateOrganization',
    { displayName: 'Sandbox organization', accountDisplayName: 'Sandbox Merchant', idempotencyKey: sandboxOrganizationRequest },
    token,
  );
  const accountId = organization.accounts[0].id;
  const secret = process.env.KHAZINA_TEST_MERCHANT_KEY ?? (await apiKey(token, accountId)).secret;
  process.env.KHAZINA_TEST_MERCHANT_KEY = secret;
  return { token, accountId, secret };
}

export async function apiKey(token: string, accountId: string): Promise<{ id: string; secret: string }> {
  return call('fidraq.dashboard.developer.v1.ApiKeyService/CreateApiKey', { accountId, environment: 'ENVIRONMENT_TEST', displayName: 'Sandbox shop server' }, token);
}

export async function server<T>(m: Merchant, method: string, body: object): Promise<T> {
  const res = await fetch(`${process.env.KHAZINA_TEST_API_URL}/${method}`, {
    method: 'POST',
    headers: { ...tunnelHeaders(), 'Content-Type': 'application/json', Authorization: `Bearer ${m.secret}` },
    body: JSON.stringify(body),
  });
  const text = await res.text();
  if (res.status !== 200) {
    throw new Error(`${method} answered ${res.status}: ${text}`);
  }
  return JSON.parse(text) as T;
}

export type Session = { id: string; url: string; clientSecret: string; paymentIntent: { id: string } };
export type Mode = 'UI_MODE_HOSTED_PAGE' | 'UI_MODE_EMBEDDED_PAGE' | 'UI_MODE_ELEMENTS';

export async function checkoutSession(m: Merchant, amount: string, description: string, mode: Mode = 'UI_MODE_HOSTED_PAGE', returnUrl = ''): Promise<Session> {
  return server(m, 'fidraq.payments.v1.CheckoutSessionService/CreateCheckoutSession', {
    uiMode: mode,
    amount,
    currencyCode: 'BHD',
    description,
    returnUrl,
    ttl: '3600s',
  }, m.token);
}

export async function paymentMethodDomain(m: Merchant, domainName: string) {
  try {
    await call('fidraq.payments.v1.PaymentMethodDomainService/CreatePaymentMethodDomain', {
      accountId: m.accountId,
      environment: 'ENVIRONMENT_TEST',
      paymentMethodDomain: { domainName },
    }, m.token);
  } catch (err) {
    if (!String(err).includes('DOMAIN_ALREADY_ADDED')) throw err;
  }
}

export async function paymentLink(m: Merchant, amount: string, description: string): Promise<{ id: string; url: string }> {
  return call('fidraq.payments.v1.PaymentLinkService/CreatePaymentLink', {
    accountId: m.accountId,
    environment: 'ENVIRONMENT_TEST',
    amount,
    currencyCode: 'BHD',
    description,
  }, m.token);
}

export async function gatewayUpdates(m: Merchant): Promise<string> {
  const { gateways = [] } = await call<{ gateways?: { notifications?: { state?: string } }[] }>('fidraq.dashboard.gateway.v1.GatewayService/ListGateways', { accountId: m.accountId, environment: 'ENVIRONMENT_TEST' }, m.token);
  return gateways[0]?.notifications?.state ?? '';
}

export async function checkoutStatus(m: Merchant, sessionId: string): Promise<{ state: string; paymentIntent: { state: string } }> {
  return server(m, 'fidraq.payments.v1.CheckoutSessionService/GetCheckoutSession', { checkoutSessionId: sessionId });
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

export function paymentElement(page: Page | FrameLocator): FrameLocator {
  return page.frameLocator('[data-payment-element] iframe, #payment iframe');
}

export async function cardFormReady(page: Page | FrameLocator, element: FrameLocator = paymentElement(page)) {
  const ready = element.locator('body[data-card-ready]');
  const unavailable = element.locator('[data-card-unavailable]:not([hidden])');
  await expect(ready.or(unavailable)).toBeAttached({ timeout: 30000 });
  if (await unavailable.count()) {
    throw new Error('the payment element gave up on the MPGS card form and told the customer it did not load');
  }
  const narrow = await element.locator('.cell > iframe').evaluateAll((frames) =>
    frames.filter((f) => f.getBoundingClientRect().width < 20).map((f) => f.id),
  );
  expect(narrow, 'every secure card field takes real space in its cell').toEqual([]);
}

export function cardField(element: FrameLocator, id: string) {
  return element.frameLocator(`iframe[id="#${id}"]`).locator('input:not([aria-hidden="true"])');
}

export async function fillCard(element: FrameLocator, card: typeof challengeCard) {
  const fields: [string, string][] = [
    ['card-number', card.number],
    ['expiry-month', card.month],
    ['expiry-year', card.year],
    ['security-code', card.cvc],
  ];
  for (const [id, value] of fields) {
    const input = cardField(element, id);
    await input.click();
    await input.pressSequentially(value, { delay: 20 });
  }
}

export function challengeWindow(page: Page | FrameLocator): FrameLocator {
  return page.frameLocator('iframe[src*="/challenge?attempt="]');
}

export async function passChallenge(page: Page | FrameLocator) {
  const bank = challengeWindow(page);
  await expect(bank.locator('#acssubmit')).toBeVisible({ timeout: 60000 });
  await bank.locator('#acssubmit').click();
}

export async function expectPaid(page: Page | FrameLocator, timeout = 60000) {
  const failed = page.locator('[data-screen="failed"]');
  await expect(page.locator('[data-screen="paid"]:not([hidden]), [data-screen="failed"]:not([hidden])')).toBeVisible({ timeout });
  if (await failed.isVisible()) {
    throw new Error(`the payment failed instead of paying: ${await failed.locator('[data-failure]').textContent()}`);
  }
}

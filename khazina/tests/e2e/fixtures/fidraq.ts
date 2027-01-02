import type { DescService } from '@bufbuild/protobuf';
import type { Client } from '@connectrpc/connect';
import { client, reason, restClient, signIn } from '@fidraq/devkit';
import { ApiKeyService, Environment as KeyEnvironment } from '@fidraq/proto/fidraq/dashboard/developer/v1/api_keys_pb';
import { Environment as GatewayEnvironment, GatewayService, Notifications_State } from '@fidraq/proto/fidraq/dashboard/gateway/v1/gateway_pb';
import { WorkspaceService } from '@fidraq/proto/fidraq/dashboard/workspace/v1/workspace_pb';
import { CheckoutSessionService } from '@fidraq/proto/fidraq/payments/v1/checkout_sessions_pb';
import { PaymentIntentService } from '@fidraq/proto/fidraq/payments/v1/payment_intents_pb';
import { PaymentLinkService } from '@fidraq/proto/fidraq/payments/v1/payment_links_pb';
import { PaymentMethodDomainService } from '@fidraq/proto/fidraq/payments/v1/payment_method_domains_pb';
import { Attempt_State, Environment, CheckoutSession_UiMode, type CheckoutSession, type PaymentLink } from '@fidraq/proto/fidraq/payments/v1/types_pb';
import fs from 'fs';
import { expect, Frame, FrameLocator, Page } from '@playwright/test';
import { tunnelHeaders } from './edge';
import { inbox, newCode } from './mail';

import testCards from '../../../../docs/test-cards.json' with { type: 'json' };

const card = (name: string) => {
  const found = testCards.cards.find((c) => c.name === name);
  if (!found) throw new Error(`docs/test-cards.json has no ${name} card`);
  return { number: found.number, month: found.month, year: found.year, cvc: found.cvc };
};

export const challengeCard = card('challenge');
export const declinedCard = card('declined');
export const frictionlessCard = card('frictionless');

export type Merchant = { token: string; accountId: string; secret: string };

function env(name: string): string {
  const value = process.env[name];
  if (!value) throw new Error(`${name} is not set: global setup sets it before any test runs`);
  return value;
}

const dashboardApi = () => `${env('KHAZINA_TEST_DASHBOARD_URL')}/api`;
const publicApi = () => env('KHAZINA_TEST_API_URL');

export function dashboard<S extends DescService>(service: S, session: string): Client<S> {
  return client(service, dashboardApi(), { session, headers: tunnelHeaders });
}

export function api<S extends DescService>(service: S, m: Merchant): Client<S> {
  return restClient(service, publicApi(), { bearer: m.secret, headers: tunnelHeaders });
}

export function logSize(): number {
  return fs.statSync(env('KHAZINA_TEST_LOG')).size;
}

export function logSince(since: number): string {
  return fs.readFileSync(env('KHAZINA_TEST_LOG')).subarray(since).toString('utf-8');
}

async function signInByEmail(email: string): Promise<string> {
  const box = await inbox(email);
  return signIn({ dashboardApi: dashboardApi(), email, headers: tunnelHeaders, code: () => newCode(box) });
}

const sandboxMerchantEmail = 'sandbox-merchant@example.com';
const sandboxOrganizationRequest = '3f6c1d2e-8a4b-4c7d-9e1f-5a2b6c8d0e4f';

export async function sandboxMerchant(): Promise<Merchant> {
  const token = process.env.KHAZINA_TEST_MERCHANT_SESSION ?? (await signInByEmail(sandboxMerchantEmail));
  process.env.KHAZINA_TEST_MERCHANT_SESSION = token;
  const organization = await dashboard(WorkspaceService, token).createOrganization({
    displayName: 'Sandbox organization',
    accountDisplayName: 'Sandbox Merchant',
    idempotencyKey: sandboxOrganizationRequest,
  });
  const accountId = organization.accounts[0].id;
  const secret = process.env.KHAZINA_TEST_MERCHANT_KEY ?? (await apiKey(token, accountId)).secret;
  process.env.KHAZINA_TEST_MERCHANT_KEY = secret;
  return { token, accountId, secret };
}

export async function apiKey(token: string, accountId: string): Promise<{ id: string; secret: string }> {
  const { id, secret } = await dashboard(ApiKeyService, token).createApiKey({ accountId, environment: KeyEnvironment.TEST, displayName: 'Sandbox shop server' });
  return { id, secret };
}

export async function publishableKey(m: Merchant, environment: KeyEnvironment = KeyEnvironment.TEST): Promise<string> {
  const { key } = await dashboard(ApiKeyService, m.token).getPublishableKey({ accountId: m.accountId, environment });
  return key;
}

export async function checkoutSession(m: Merchant, amount: string, description: string, mode: CheckoutSession_UiMode = CheckoutSession_UiMode.HOSTED_PAGE, returnUrl = ''): Promise<CheckoutSession> {
  return api(CheckoutSessionService, m).createCheckoutSession({
    uiMode: mode,
    amount,
    currencyCode: 'BHD',
    description,
    returnUrl,
    ttl: { seconds: 3600n },
  });
}

export async function paymentMethodDomain(m: Merchant, domainName: string) {
  try {
    await dashboard(PaymentMethodDomainService, m.token).createPaymentMethodDomain({ accountId: m.accountId, environment: Environment.TEST, paymentMethodDomain: { domainName } });
  } catch (err) {
    if (reason(err) !== 'DOMAIN_ALREADY_ADDED') throw err;
  }
}

export async function paymentLink(m: Merchant, amount: string, description: string): Promise<PaymentLink> {
  return dashboard(PaymentLinkService, m.token).createPaymentLink({ accountId: m.accountId, environment: Environment.TEST, amount, currencyCode: 'BHD', description });
}

type Shifts = { total: number; observer: PerformanceObserver };

export async function watchLayoutShift(page: Page) {
  await page.addInitScript(() => {
    const shifts = { total: 0, observer: null as unknown as PerformanceObserver };
    const count = (entries: PerformanceEntryList) => {
      for (const entry of entries as (PerformanceEntry & { value: number; hadRecentInput: boolean })[]) {
        if (!entry.hadRecentInput) shifts.total += entry.value;
      }
    };
    shifts.observer = new PerformanceObserver((list) => count(list.getEntries()));
    shifts.observer.observe({ type: 'layout-shift', buffered: true });
    Object.defineProperty(window, 'fidraqShifts', { value: { get total() { count(shifts.observer.takeRecords()); return shifts.total; } } });
  });
}

export async function layoutShift(page: Page | Frame): Promise<number> {
  await page.evaluate(() => document.fonts.ready);
  return page.evaluate(() => (window as unknown as { fidraqShifts: Pick<Shifts, 'total'> }).fidraqShifts.total);
}

export async function turnOffLink(m: Merchant, paymentLinkId: string) {
  await dashboard(PaymentLinkService, m.token).updatePaymentLink({ paymentLinkId, paymentLink: { active: false }, updateMask: { paths: ['active'] } });
}

export async function linkSessions(m: Merchant, paymentLinkId: string): Promise<string[]> {
  const { checkoutSessions } = await api(CheckoutSessionService, m).listCheckoutSessions({ paymentLinkId, pageSize: 100 });
  return checkoutSessions.map((s) => s.id);
}

export async function checkoutStatus(m: Merchant, checkoutSessionId: string): Promise<CheckoutSession> {
  return api(CheckoutSessionService, m).getCheckoutSession({ checkoutSessionId });
}

export async function attemptCount(m: Merchant, checkoutSessionId: string): Promise<number> {
  const paymentIntentId = (await checkoutStatus(m, checkoutSessionId)).paymentIntent?.id;
  if (!paymentIntentId) throw new Error(`checkout ${checkoutSessionId} has no payment`);
  const { attempts } = await api(PaymentIntentService, m).listAttempts({ paymentIntentId });
  return attempts.length;
}

export async function paidAttempt(m: Merchant, checkoutSessionId: string): Promise<{ paymentIntentId: string; gatewayReference: string }> {
  const paymentIntentId = (await checkoutStatus(m, checkoutSessionId)).paymentIntent?.id;
  if (!paymentIntentId) throw new Error(`checkout ${checkoutSessionId} has no payment`);
  const { attempts } = await api(PaymentIntentService, m).listAttempts({ paymentIntentId });
  const paid = attempts.find((a) => a.state === Attempt_State.SUCCEEDED);
  if (!paid) throw new Error(`payment ${paymentIntentId} has no succeeded attempt`);
  return { paymentIntentId, gatewayReference: paid.gatewayReference };
}

export async function watchForPolicyViolations(page: Page): Promise<string[]> {
  const violations: string[] = [];
  const ours = [process.env.KHAZINA_TEST_BASE_URL, process.env.KHAZINA_TEST_DASHBOARD_URL].map((url) => new URL(url ?? '').origin);
  await page.exposeBinding('reportPolicyViolation', ({ frame }, violation: string) => {
    if (ours.includes(new URL(frame.url()).origin)) {
      violations.push(violation);
    }
  });
  await page.addInitScript(() => {
    document.addEventListener('securitypolicyviolation', (event) => {
      if (event.disposition === 'enforce') {
        const report = (window as unknown as { reportPolicyViolation: (violation: string) => void }).reportPolicyViolation;
        report(`${event.effectiveDirective} blocked ${event.blockedURI} on ${location.origin}${location.pathname}`);
      }
    });
  });
  page.on('pageerror', (error) => violations.push(`page error: ${error.message}`));
  return violations;
}

export const looksFocused = '.cell:is(:not([data-cell]):focus-within, [data-focus])';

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

export async function recordCardVerdicts(page: Page) {
  await page.addInitScript(() => {
    if (!location.pathname.endsWith('/element')) return;
    const verdicts: string[] = [];
    let gateway: object | undefined;
    Object.defineProperty(window, 'fidraqCardVerdicts', { value: verdicts });
    Object.defineProperty(window, 'PaymentSession', {
      configurable: true,
      get: () => gateway,
      set(value: object) {
        gateway = new Proxy(value, {
          get(target, key) {
            const member = Reflect.get(target, key);
            if (key !== 'onValidityChange' || typeof member !== 'function') return typeof member === 'function' ? member.bind(target) : member;
            return (fields: string[], callback: (field: string, result: { isValid: boolean; errorReason?: string }) => void) =>
              member.call(target, fields, (field: string, result: { isValid: boolean; errorReason?: string }) => {
                callback(field, result);
                verdicts.push(result.isValid ? `${field} valid` : `${field} invalid ${result.errorReason ?? ''}`.trim());
              });
          },
        });
      },
    });
  });
}

export async function cardVerdicts(element: FrameLocator): Promise<string[]> {
  return element.locator('body').evaluate(() => [...(window as unknown as { fidraqCardVerdicts: string[] }).fidraqCardVerdicts]);
}

export async function gatewayJudged(element: FrameLocator, id: string, verdict: 'valid' | 'invalid') {
  await expect
    .poll(async () => (await cardVerdicts(element)).filter((v) => v.startsWith(`#${id} `)).at(-1)?.split(' ')[1], { message: `the gateway calls ${id} ${verdict}; its sandbox can take a while to check a number`, timeout: 20000 })
    .toBe(verdict);
}

export function typedAs(digits: string) {
  return new RegExp(`^${digits.split('').join(' ?')}$`);
}

export function cardField(element: FrameLocator, id: string) {
  return element.frameLocator(`iframe[id="#${id}"]`).locator('input:not([aria-hidden="true"])');
}

export async function fillDetails(page: Page | FrameLocator, email = 'abualbaqa.alrundi@example.com', name = 'Saleh Al-Rundi') {
  for (const [field, value] of [['email', email], ['name', name]]) {
    const input = paymentElement(page).locator(`input[name="${field}"]:not([data-locked])`);
    if (await input.count()) await input.fill(value);
  }
}

export async function fillCard(element: FrameLocator, card: typeof challengeCard) {
  const fields: [string, string][] = [
    ['card-number', card.number],
    ['expiry-month', card.month],
    ['expiry-year', card.year],
    ['security-code', card.cvc],
  ];
  for (const [id, value] of fields) {
    if (value === '') continue;
    const input = cardField(element, id);
    await input.click();
    await input.pressSequentially(value, { delay: 20 });
    await expect(input, `the ${id} box holds exactly what was typed`).toHaveValue(typedAs(value));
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

export async function answerChallenge(page: Page | FrameLocator, result: string) {
  const bank = challengeWindow(page);
  await expect(bank.locator('#acssubmit')).toBeVisible({ timeout: 60000 });
  await bank.locator('select[name="selectAuthResult"]').selectOption(result);
  await bank.locator('#acssubmit').click();
}

export async function expectPaid(page: Page | FrameLocator, timeout = 60000) {
  const failed = page.locator('[data-screen="failed"]');
  await expect(page.locator('[data-screen="paid"]:not([hidden]), [data-screen="failed"]:not([hidden])')).toBeVisible({ timeout });
  if (await failed.isVisible()) {
    throw new Error(`the payment failed instead of paying: ${await failed.locator('[data-failure]').textContent()}`);
  }
}

export async function gatewayUpdates(m: Merchant): Promise<Notifications_State> {
  const { gateways } = await dashboard(GatewayService, m.token).listGateways({ accountId: m.accountId, environment: GatewayEnvironment.TEST });
  return gateways[0]?.notifications?.state ?? Notifications_State.STATE_UNSPECIFIED;
}

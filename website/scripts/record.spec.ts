import sharp from 'sharp';
import { execFileSync } from 'child_process';
import fs from 'fs';
import http from 'http';
import https from 'https';
import path from 'path';
import { bezel, bezelName, finishes, screen as glass } from '@fidraq/brand/phone';
import { sessionCookie } from '@fidraq/devkit';
import { WorkspaceService } from '@fidraq/proto/fidraq/dashboard/workspace/v1/workspace_pb';
import { Environment } from '@fidraq/proto/fidraq/dashboard/developer/v1/api_keys_pb';
import { WebhookEndpointService } from '@fidraq/proto/fidraq/dashboard/developer/v1/webhooks_pb';
import { GatewayRequestService } from '@fidraq/proto/fidraq/dashboard/gateway/v1/gateway_requests_pb';
import { devices, test, expect, type Browser, type BrowserContext, type Page } from '@playwright/test';
import { dashboard as dashboardUrl } from '../../khazina/tests/e2e/fixtures/dashboard';
import { tunnelHeaders } from '../../khazina/tests/e2e/fixtures/edge';
import { cardFormReady, challengeCard, challengeWindow, dashboard as dashboardApi, declinedCard, expectPaid, fillCard, fillDetails, frictionlessCard, passChallenge, paymentElement, sandboxMerchant, type Merchant } from '../../khazina/tests/e2e/fixtures/fidraq';

type Lang = 'en' | 'ar';
type Theme = 'light' | 'dark';
type Exchange = { sent: string; received?: string };
type Run = { recordTime: string; amount: string; currencyCode: string; toldMs: number; request: Exchange; gateway: Exchange; webhook: Exchange };

const recordingDir = path.resolve(__dirname, '../src/recording');
const shotsDir = path.join(recordingDir, 'shots');
const safariDir = path.resolve(__dirname, '../.record/safari');
const bezelDir = path.resolve(__dirname, '../src/assets/apple-bezels');
const themes: Theme[] = ['light', 'dark'];
const desktop = { width: 1440, height: 900 };
const compact = { width: 1024, height: 1100 };
const iPhone = devices['iPhone 15 Pro'];
const screen = { width: glass.width / iPhone.deviceScaleFactor, height: glass.height / iPhone.deviceScaleFactor };
const island = 62;
const phone = { width: screen.width, height: screen.height - island };
const amount = '15.000';
const currencyCode = 'BHD';
const orders: Record<Lang, { amount: string; currencyCode: string; description: string }> = {
  en: { amount, currencyCode, description: 'Order 1001' },
  ar: { amount, currencyCode, description: 'طلب 1001' },
};
const shop: Record<Lang, string> = { en: 'Gharnata Coffee', ar: 'قهوة غرناطة' };
const langs: Lang[] = ['en', 'ar'];
const payer = { email: 'abualbaqa.alrundi@example.com', name: 'Saleh Al-Rundi' };

function env(name: string): string {
  const value = process.env[name];
  if (!value) throw new Error(`${name} is not set: the e2e global setup sets it before the recording starts`);
  return value;
}

const secrets = [/sk_(test|live)_[A-Za-z0-9]{8,}/, /whsec_[A-Za-z0-9+/=]{8,}/, /\bauthorization"?\s*[:=]/i, /\b(bearer|basic)\s+[A-Za-z0-9+/_=.-]{8,}/i, /password/i];

function safe(text: string, what: string): string {
  const leaked = secrets.find((pattern) => pattern.test(text));
  if (leaked) throw new Error(`${what} holds something that looks like a secret (${leaked.source}), so the recording stops here and writes nothing`);
  return text;
}

function pretty(text: string): string {
  try {
    return JSON.stringify(JSON.parse(text), null, 2);
  } catch {
    return text;
  }
}

async function reach(url: string, init: RequestInit): Promise<Response> {
  for (let tries = 1; ; tries += 1) {
    try {
      return await fetch(url, init);
    } catch (error) {
      if (tries === 4) throw error;
      await new Promise((resolve) => setTimeout(resolve, tries * 1500));
    }
  }
}

async function call(m: Merchant, method: 'GET' | 'POST', route: string, body?: unknown): Promise<{ text: string; json: any }> {
  const res = await reach(`${env('KHAZINA_TEST_API_URL')}${route}`, {
    method,
    headers: { ...tunnelHeaders(), Authorization: `Bearer ${m.secret}`, ...(body ? { 'Content-Type': 'application/json', 'Idempotency-Key': crypto.randomUUID() } : {}) },
    body: body ? JSON.stringify(body) : undefined,
  });
  const text = await res.text();
  if (!res.ok) throw new Error(`${method} ${route} answered ${res.status}: ${text}`);
  return { text, json: JSON.parse(text) };
}

async function open(browser: Browser, lang: Lang, onPhone: boolean, theme: Theme = 'light'): Promise<BrowserContext> {
  const shape = onPhone ? { ...iPhone, viewport: phone } : { viewport: desktop, deviceScaleFactor: 2 };
  const context = await browser.newContext({ ...shape, locale: lang, timezoneId: 'Asia/Riyadh', colorScheme: theme });
  const ours = [new URL(env('KHAZINA_TEST_BASE_URL')).origin, new URL(dashboardUrl()).origin];
  await context.route((url) => ours.includes(url.origin), (route) => route.continue({ headers: { ...route.request().headers(), ...tunnelHeaders() } }));
  return context;
}

async function fullScreen(taken: Buffer): Promise<Buffer> {
  const top = island * iPhone.deviceScaleFactor;
  const { data } = await sharp(taken).extract({ left: 0, top: 0, width: 1, height: 1 }).removeAlpha().raw().toBuffer({ resolveWithObject: true });
  const full = await sharp(taken).extend({ top, background: { r: data[0], g: data[1], b: data[2] } }).png().toBuffer();
  const { width, height } = await sharp(full).metadata();
  expect([width, height], 'a phone picture fills the iPhone 18 Pro screen exactly').toEqual([screen.width * iPhone.deviceScaleFactor, screen.height * iPhone.deviceScaleFactor]);
  return full;
}

async function capture(page: Page, file: string) {
  const taken = await page.screenshot();
  if (page.viewportSize()?.width !== phone.width) return fs.writeFileSync(file, taken);
  fs.writeFileSync(file, await fullScreen(taken));
}

async function shoot(page: Page, name: string, lang: Lang) {
  for (const theme of themes) {
    await page.emulateMedia({ colorScheme: theme });
    await page.waitForTimeout(250);
    await capture(page, path.join(shotsDir, `${name}-${lang}-${theme}.png`));
  }
  await page.emulateMedia({ colorScheme: 'light' });
}

async function shootDashboard(page: Page, name: string, lang: Lang) {
  for (const theme of themes) {
    await page.evaluate((chosen) => localStorage.setItem('fidraq-theme', chosen), theme);
    await page.reload({ waitUntil: 'networkidle' });
    await expect(page.locator('html'), `the dashboard is in ${theme} mode`).toHaveClass(theme === 'dark' ? /dark/ : /^(?!.*dark)/);
    await expect(page.locator('html'), `the dashboard is in ${lang}`).toHaveAttribute('dir', lang === 'ar' ? 'rtl' : 'ltr');
    await capture(page, path.join(shotsDir, `${name}-${lang}-${theme}.png`));
  }
}

async function signIn(context: BrowserContext, merchant: Merchant, lang: Lang): Promise<Page> {
  const home = new URL(dashboardUrl());
  await context.addCookies([{ name: sessionCookie, value: merchant.token, domain: home.hostname, path: '/', secure: true, httpOnly: true, sameSite: 'Lax' }]);
  await context.addCookies([{ name: 'PARAGLIDE_LOCALE', value: lang, domain: home.hostname, path: '/' }]);
  return context.newPage();
}

const simulatorName = 'iPhone 18 Pro';

function simctl(...args: string[]): string {
  return execFileSync('xcrun', ['simctl', ...args], { encoding: 'utf-8', stdio: ['ignore', 'pipe', 'pipe'] });
}

function findSimulator(): string | undefined {
  if (process.env.FIDRAQ_SAFARI !== '1') return undefined;
  try {
    const listed: { devices: Record<string, { name: string; udid: string }[]> } = JSON.parse(simctl('list', 'devices', 'available', '-j'));
    return Object.values(listed.devices).flat().find((device) => device.name === simulatorName)?.udid;
  } catch {
    return undefined;
  }
}

type Door = { origin: string; close: () => Promise<void> };

async function openDoor(): Promise<Door> {
  const target = new URL(env('KHAZINA_TEST_BASE_URL'));
  const server = http.createServer((req, res) => {
    const upstream = https.request({ host: target.hostname, port: 443, method: req.method, path: req.url, headers: { ...req.headers, host: target.host, ...tunnelHeaders() } }, (answer) => {
      res.writeHead(answer.statusCode ?? 502, answer.headers);
      answer.pipe(res);
    });
    upstream.on('error', () => res.destroy());
    req.pipe(upstream);
  });
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
  const address = server.address();
  if (!address || typeof address === 'string') throw new Error('the local helper for Safari did not get a port');
  return { origin: `http://localhost:${address.port}`, close: () => new Promise((resolve) => server.close(() => resolve())) };
}

const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
const ms = (at: { seconds: bigint; nanos: number }) => Number(at.seconds) * 1000 + at.nanos / 1e6;

async function shootInSafari(simulator: string, door: Door, sessionUrl: string, name: string, lang: Lang) {
  const url = new URL(sessionUrl);
  simctl('ui', simulator, 'appearance', 'light');
  simctl('openurl', simulator, `${door.origin}${url.pathname}?lang=${lang}`);
  await wait(9000);
  for (const theme of themes) {
    simctl('ui', simulator, 'appearance', theme);
    await wait(2500);
    simctl('io', simulator, 'screenshot', '--type=png', path.join(safariDir, `${name}-${lang}-${theme}.png`));
  }
}

const reel = { width: 600, stepMs: 80 };
const githubCanvas: Record<Theme, string> = { light: '#ffffff', dark: '#0d1117' };

type Frame = { at: number; data: Buffer };
type Cut = { from: number; to: number; speed: number };

function pick(frames: Frame[], cuts: Cut[]): { frame: Frame; hold: number }[] {
  const picked: { frame: Frame; hold: number }[] = [];
  for (const cut of cuts) {
    for (let at = cut.from; at < cut.to; at += reel.stepMs * cut.speed) {
      const frame = frames.findLast((each) => each.at <= at) ?? frames[0];
      if (!frame) throw new Error('the film of the test payment caught no frames');
      const last = picked.at(-1);
      if (last?.frame === frame) last.hold += reel.stepMs;
      else picked.push({ frame, hold: reel.stepMs });
    }
  }
  return picked;
}

async function inPhone(shot: Buffer, theme: Theme): Promise<Buffer> {
  const corners = Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="${glass.width}" height="${glass.height}"><rect width="${glass.width}" height="${glass.height}" rx="${glass.radius}" fill="#fff"/></svg>`);
  const rounded = await sharp(shot).ensureAlpha().composite([{ input: corners, blend: 'dest-in' }]).png().toBuffer();
  const whole = await sharp({ create: { width: bezel.width, height: bezel.height, channels: 4, background: githubCanvas[theme] } })
    .composite([{ input: rounded, left: glass.left, top: glass.top }, { input: path.join(bezelDir, bezelName(finishes[theme])) }])
    .png()
    .toBuffer();
  return sharp(whole).resize({ width: reel.width, kernel: 'lanczos3' }).png().toBuffer();
}

async function film(browser: Browser, merchant: Merchant, theme: Theme) {
  const context = await open(browser, 'en', true, theme);
  const created = await call(merchant, 'POST', '/v1/checkoutSessions', orders.en);
  const page = await context.newPage();
  await page.goto(`${created.json.url}?lang=en`);
  await expect(page.locator('[data-screen="pay"]')).toBeVisible();
  await cardFormReady(page);
  const frames: Frame[] = [];
  const rolling = { on: true };
  const camera = (async () => {
    while (rolling.on) {
      const at = Date.now();
      frames.push({ at, data: await page.screenshot({ animations: 'allow', caret: 'initial' }) });
    }
  })();
  await page.waitForTimeout(800);
  const start = Date.now();
  const element = paymentElement(page);
  await element.locator('input[name="email"]').pressSequentially(payer.email, { delay: 25 });
  await fillCard(element, challengeCard);
  await element.locator('input[name="name"]').pressSequentially(payer.name, { delay: 25 });
  await page.waitForTimeout(300);
  const pressed = Date.now();
  await page.locator('[data-pay]').click();
  await expect(challengeWindow(page).locator('#acssubmit')).toBeVisible({ timeout: 60000 });
  await page.waitForTimeout(600);
  const bank = Date.now();
  await page.waitForTimeout(900);
  const submitted = Date.now();
  await passChallenge(page);
  await expectPaid(page);
  const paid = Date.now();
  await page.waitForTimeout(2200);
  rolling.on = false;
  await camera;
  await context.close();
  const cuts: Cut[] = [
    { from: start - 400, to: pressed, speed: 1.6 },
    { from: pressed, to: pressed + 640, speed: 1 },
    { from: bank + 300, to: submitted + 240, speed: 1 },
    { from: paid - 80, to: paid + 2000, speed: 1 },
  ];
  const picked = pick(frames, cuts);
  for (const { frame } of picked) {
    const { width, height } = await sharp(frame.data).metadata();
    expect([width, height], 'each frame of the film is a full phone screenshot').toEqual([phone.width * iPhone.deviceScaleFactor, phone.height * iPhone.deviceScaleFactor]);
  }
  const drawn = await Promise.all(picked.map(async ({ frame }) => inPhone(await fullScreen(frame.data), theme)));
  const gif = await sharp(drawn, { join: { animated: true } }).gif({ delay: picked.map(({ hold }) => hold), loop: 0, effort: 10, dither: 0 }).toBuffer();
  fs.writeFileSync(path.join(recordingDir, `test-payment-${theme}.gif`), gif);
}

const earlier = [
  { amount: '4.500', declined: false },
  { amount: '12.750', declined: false },
  { amount: '7.250', declined: true },
  { amount: '22.000', declined: false },
  { amount: '3.900', declined: false },
  { amount: '18.500', declined: false },
  { amount: '9.000', declined: true },
  { amount: '6.250', declined: false },
  { amount: '27.300', declined: false },
  { amount: '11.400', declined: false },
  { amount: '5.750', declined: true },
  { amount: '14.200', declined: false },
  { amount: '8.600', declined: false },
  { amount: '2.750', declined: false },
];

async function payEarlier(browser: Browser, merchant: Merchant) {
  const context = await open(browser, 'en', false);
  for (const [i, order] of earlier.entries()) {
    const created = await call(merchant, 'POST', '/v1/checkoutSessions', { amount: order.amount, currencyCode, description: `Order ${1001 - earlier.length + i}` });
    const page = await context.newPage();
    await page.goto(`${created.json.url}?lang=en`);
    await cardFormReady(page);
    await fillDetails(page, payer.email, payer.name);
    await fillCard(paymentElement(page), order.declined ? declinedCard : frictionlessCard);
    await page.locator('[data-pay]').click();
    if (order.declined) await expect(page.locator('[data-screen="failed"]'), `the bank declines the test card for order ${990 + i}`).toBeVisible({ timeout: 60000 });
    else await expectPaid(page);
    await page.close();
  }
  await context.close();
}

type Paid = { created: { text: string; json: any } };

async function pay(context: BrowserContext, merchant: Merchant, lang: Lang, names: { open: string[]; filled?: string; bank: string[]; paid?: string }, safari?: (sessionUrl: string, name: string) => Promise<void>): Promise<Paid> {
  const created = await call(merchant, 'POST', '/v1/checkoutSessions', orders[lang]);
  const page = await context.newPage();
  await page.goto(`${created.json.url}?lang=${lang}`);
  await expect(page.locator('[data-screen="pay"]')).toBeVisible();
  await expect(page.getByText(shop[lang]).first(), 'the payment page shows the shop name').toBeVisible();
  await cardFormReady(page);
  for (const name of names.open) await shoot(page, name, lang);

  await fillDetails(page, payer.email, payer.name);
  await fillCard(paymentElement(page), challengeCard);
  await page.locator('[data-pay]').focus();
  if (names.filled) await shoot(page, names.filled, lang);

  await page.locator('[data-pay]').click();
  await expect(page.getByRole('dialog')).toBeVisible({ timeout: 60000 });
  await expect(challengeWindow(page).locator('#acssubmit')).toBeVisible({ timeout: 60000 });
  await page.waitForTimeout(1000);
  for (const name of names.bank) await shoot(page, name, lang);

  await passChallenge(page);
  await expect(page.getByRole('dialog')).toBeHidden({ timeout: 60000 });
  await expectPaid(page);
  await page.waitForTimeout(1200);
  if (names.paid) await shoot(page, names.paid, lang);
  await safari?.(created.json.url, 'paid');
  await page.close();
  return { created };
}

const proofKeys = /^(authenticationToken|acsTransactionId|dsTransactionId|threeDSServerTransactionId|accountAuthenticationValue|cavv|ucaf|xid)$/i;

function proofs(value: unknown, parent = ''): string[] {
  if (!value || typeof value !== 'object') return [];
  return Object.entries(value).flatMap(([key, held]) => {
    const proof = proofKeys.test(key) || (parent === '3ds' && key === 'transactionId');
    return proof && typeof held === 'string' ? [held] : proofs(held, key);
  });
}

function masked(text: string, gatewayAnswer: string): string {
  const answer = JSON.parse(gatewayAnswer);
  const ids = [answer.merchant, answer.transaction?.acquirer?.merchantId, answer.transaction?.terminal, ...proofs(answer)].filter((id): id is string => typeof id === 'string' && id.length > 3);
  const hidden = [...new Set(ids)].toSorted((x, y) => y.length - x.length).reduce((all, id) => all.split(id).join('x'.repeat(id.length)), text);
  const hosts: [string, string][] = [
    [new URL(env('KHAZINA_TEST_BASE_URL')).host, 'checkout.fidraq.com'],
    [new URL(env('KHAZINA_TEST_API_URL')).host, 'api.fidraq.com'],
    [new URL(dashboardUrl()).host, 'dashboard.fidraq.com'],
  ];
  const hosted = hosts.reduce((all, [tunnel, home]) => all.split(tunnel).join(home), hidden);
  const left = hosted.match(/e2e-[a-z0-9-]+\.fidraq\.com/);
  if (left) throw new Error(`the recording still names the test tunnel (${left[0]}), so it stops here and writes nothing`);
  return hosted;
}

async function record(browser: Browser, merchant: Merchant, hooks: string, lang: Lang, safari?: (sessionUrl: string, name: string, lang: Lang) => Promise<void>): Promise<{ run: Run; paymentIntentId: string }> {
  await dashboardApi(WorkspaceService, merchant.token).updateAccount({ accountId: merchant.accountId, account: { displayName: shop[lang] }, updateMask: { paths: ['display_name'] } });
  const link = (await call(merchant, 'POST', '/v1/paymentLinks', orders[lang])).json;
  const preview = await reach(`${env('KHAZINA_TEST_BASE_URL')}/l/${link.id}/image.png?lang=${lang}`, { headers: { ...tunnelHeaders(), 'Accept-Language': lang } });
  if (!preview.ok || !preview.headers.get('content-type')?.startsWith('image/png')) throw new Error(`the preview picture of link ${link.id} answered ${preview.status} ${preview.headers.get('content-type')}`);
  fs.writeFileSync(path.join(shotsDir, `link-${lang}.png`), Buffer.from(await preview.arrayBuffer()));

  const wide = await open(browser, lang, false);
  const hand = await open(browser, lang, true);

  await pay(wide, merchant, lang, { open: ['page'], bank: ['bank'] });
  const { created } = await pay(hand, merchant, lang, { open: ['phone', 'reel-1'], filled: 'reel-2', bank: ['reel-3', 'bank-phone'], paid: 'reel-4' }, safari && ((url, name) => safari(url, name, lang)));
  const session = created.json;
  const request: Exchange = {
    sent: ['curl -X POST https://api.fidraq.com/v1/checkoutSessions \\', '  -u "$FIDRAQ_SECRET_KEY:" \\', '  -H "Idempotency-Key: $(uuidgen)" \\', '  -H "Content-Type: application/json" \\', `  -d '${JSON.stringify(orders[lang], null, 2).replace(/\n/g, '\n  ')}'`].join('\n'),
    received: pretty(created.text),
  };

  const paid = (await call(merchant, 'GET', `/v1/checkoutSessions/${session.id}`)).json;
  const paymentIntentId: string = paid.paymentIntent.id;
  expect(paid.paymentIntent.state, 'the recorded payment succeeded').toBe('SUCCEEDED');

  let event: any;
  await expect
    .poll(async () => {
      const { events } = (await call(merchant, 'GET', '/v1/events?pageSize=50')).json;
      event = (events ?? []).find((e: any) => e.type === 'payment_intent.succeeded' && e.paymentIntent?.id === paymentIntentId);
      return Boolean(event);
    }, { message: 'the payment_intent.succeeded event of the recorded payment', timeout: 30000 })
    .toBe(true);

  const { gatewayRequests } = await dashboardApi(GatewayRequestService, merchant.token).listGatewayRequests({ paymentIntentId, pageSize: 50 });
  const sentToBank = (gatewayRequests ?? []).toReversed().find((r) => /"apiOperation"\s*:\s*"PAY"/.test(r.requestBody ?? ''));
  if (!sentToBank?.finishTime) throw new Error(`payment ${paymentIntentId} has no answered PAY request to the gateway among its ${gatewayRequests?.length ?? 0} bank requests`);

  let firstTry: number | undefined;
  await expect
    .poll(async () => {
      const { webhookDeliveries } = await dashboardApi(WebhookEndpointService, merchant.token).listWebhookDeliveries({ webhookEndpointId: hooks });
      const delivery = (webhookDeliveries ?? []).find((d) => d.eventId === event.id && d.attemptCount === 1);
      firstTry = delivery?.lastAttemptTime && ms(delivery.lastAttemptTime);
      return Boolean(firstTry);
    }, { message: 'the first try at sending the webhook of the recorded payment', timeout: 30000 })
    .toBe(true);
  const toldMs = Math.round(firstTry! - ms(sentToBank.finishTime));
  expect(toldMs, "Fidraq tried to send the webhook after the bank's answer to PAY, both on Fidraq's own clock").toBeGreaterThan(0);

  await wide.close();
  await hand.close();
  const run: Run = {
    recordTime: new Date().toISOString(),
    amount,
    currencyCode,
    toldMs,
    request,
    gateway: { sent: pretty(sentToBank.requestBody), received: pretty(sentToBank.responseBody) },
    webhook: { sent: JSON.stringify(event, null, 2) },
  };
  return { run: JSON.parse(masked(JSON.stringify(run), sentToBank.responseBody)), paymentIntentId };
}

async function shootBoards(browser: Browser, merchant: Merchant, lang: Lang, paymentIntentId: string) {
  await dashboardApi(WorkspaceService, merchant.token).updateAccount({ accountId: merchant.accountId, account: { displayName: shop[lang] }, updateMask: { paths: ['display_name'] } });
  const wide = await open(browser, lang, false);
  const hand = await open(browser, lang, true);
  const home = new URL(dashboardUrl()).origin;
  const board = await signIn(wide, merchant, lang);
  await board.goto(`${home}/${merchant.accountId}/test/payments/${paymentIntentId}`, { waitUntil: 'networkidle' });
  await expect(board.getByText(paymentIntentId).first(), 'the dashboard shows the recorded payment').toBeVisible();
  await shootDashboard(board, 'dashboard', lang);
  await board.goto(`${home}/${merchant.accountId}/test/payments`, { waitUntil: 'networkidle' });
  await shootDashboard(board, 'payments', lang);
  await board.goto(`${home}/${merchant.accountId}/test`, { waitUntil: 'networkidle' });
  await expect(board.getByText(orders[lang].description).first(), 'the home page lists the recorded payment among the recent ones').toBeVisible();
  await shootDashboard(board, 'home', lang);
  await board.setViewportSize(compact);
  await shootDashboard(board, 'home-compact', lang);
  await board.setViewportSize(desktop);
  const pocket = await signIn(hand, merchant, lang);
  await pocket.goto(`${home}/${merchant.accountId}/test/payments/${paymentIntentId}`, { waitUntil: 'networkidle' });
  await expect(pocket.getByText(paymentIntentId).first(), 'the dashboard on the phone shows the recorded payment').toBeVisible();
  await shootDashboard(pocket, 'dashboard-phone', lang);

  await wide.close();
  await hand.close();
}

test('record one real test payment in each language for the website', async ({ browser }) => {
  fs.mkdirSync(shotsDir, { recursive: true });
  const simulator = findSimulator();
  const door = simulator ? await openDoor() : undefined;
  let runs: Record<Lang, Run>;
  try {
    if (simulator) {
      try {
        simctl('boot', simulator);
      } catch (error) {
        if (!(error instanceof Error && 'stderr' in error && /current state: Booted/.test(String(error.stderr)))) throw error;
      }
      simctl('bootstatus', simulator, '-b');
      fs.mkdirSync(safariDir, { recursive: true });
      simctl('status_bar', simulator, 'override', '--time', '9:41', '--batteryState', 'charged', '--batteryLevel', '100', '--wifiBars', '3', '--cellularBars', '4');
    }
    const merchant = await sandboxMerchant();
    const { id: hooks } = await dashboardApi(WebhookEndpointService, merchant.token).createWebhookEndpoint({
      accountId: merchant.accountId,
      environment: Environment.TEST,
      webhookEndpoint: { url: 'https://webhooks.invalid/gharnata-coffee', eventTypes: ['payment_intent.succeeded'] },
    });
    const safari = simulator && door ? (url: string, name: string, lang: Lang) => shootInSafari(simulator, door, url, name, lang) : undefined;
    await payEarlier(browser, merchant);
    const recorded = { en: await record(browser, merchant, hooks, 'en', safari), ar: await record(browser, merchant, hooks, 'ar', safari) };
    await dashboardApi(WorkspaceService, merchant.token).updateAccount({ accountId: merchant.accountId, account: { displayName: shop.en }, updateMask: { paths: ['display_name'] } });
    for (const theme of themes) await film(browser, merchant, theme);
    for (const lang of langs) await shootBoards(browser, merchant, lang, recorded[lang].paymentIntentId);
    runs = { en: recorded.en.run, ar: recorded.ar.run };
  } finally {
    await door?.close();
    if (simulator) {
      try {
        simctl('shutdown', simulator);
      } catch {}
    }
  }

  fs.writeFileSync(path.join(recordingDir, 'recording.json'), `${safe(JSON.stringify(runs, null, 2), 'the recording')}\n`);
});

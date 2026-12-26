import { chromium, devices, type Browser, type Request } from '@playwright/test';
import { test, expect } from '../fixtures/test';
import { cardFormReady, checkoutSession, sandboxMerchant } from '../fixtures/fidraq';
import { tunnelHeaders } from '../fixtures/edge';

const loads = 3;
const readyBudgetMs = 12000;
const ourKbBudget = 33;
const ourRequestBudget = 10;

const edgeHeaders = new Set(['nel', 'report-to', 'cf-ray', 'cf-cache-status', 'alt-svc', 'server']);

function edgeHeaderBytes(headers: { name: string; value: string }[]): number {
  return headers.filter((h) => edgeHeaders.has(h.name.toLowerCase())).reduce((a, h) => a + h.name.length + h.value.length + 4, 0);
}

type Seen = { url: URL; type: string; start: number; end: number; bytes: number };

async function slowPhoneLoad(browser: Browser, tunnel: string, url: string) {
  const context = await browser.newContext({ ...devices['Pixel 7'], locale: 'en-US' });
  await context.route((u) => u.origin === tunnel, (route) => route.continue({ headers: { ...route.request().headers(), ...tunnelHeaders() } }));
  const page = await context.newPage();
  const cdp = await context.newCDPSession(page);
  await cdp.send('Network.enable');
  await cdp.send('Network.setCacheDisabled', { cacheDisabled: true });
  await cdp.send('Network.emulateNetworkConditions', { offline: false, latency: 150, downloadThroughput: (1.6 * 1024 * 1024) / 8, uploadThroughput: (750 * 1024) / 8 });
  await cdp.send('Emulation.setCPUThrottlingRate', { rate: 4 });
  const started = new Map<Request, number>();
  const seen: Promise<Seen>[] = [];
  const t0 = Date.now();
  page.on('request', (req) => started.set(req, Date.now() - t0));
  page.on('requestfinished', (req) => {
    const end = Date.now() - t0;
    seen.push(Promise.all([req.sizes(), req.response().then((r) => r?.headersArray() ?? [])]).then(([s, headers]) => ({ url: new URL(req.url()), type: req.resourceType(), start: started.get(req) ?? 0, end, bytes: s.responseBodySize + s.responseHeadersSize - edgeHeaderBytes(headers) })));
  });
  await page.goto(url, { waitUntil: 'commit' });
  await cardFormReady(page);
  const readyMs = Date.now() - t0;
  await page.waitForLoadState('load');
  const requests = await Promise.all(seen);
  await context.close();
  return { readyMs, requests };
}

test('on a slow phone the card form is ready well before Stripe Checkout, and nothing in our part waits in line', async ({ baseURL }, info) => {
  test.setTimeout(loads * 90000);
  const browser = await chromium.launch({ args: ['--disable-features=IsolateOrigins,site-per-process', '--disable-site-isolation-trials'] });
  const tunnel = new URL(baseURL!).origin;
  const merchant = await sandboxMerchant();
  const times: number[] = [];
  try {
    for (let i = 0; i < loads; i++) {
      const session = await checkoutSession(merchant, '1.250', `Speed ${i}`);
      const { readyMs, requests } = await slowPhoneLoad(browser, tunnel, session.url);
      times.push(readyMs);
      const ours = requests.filter((r) => r.url.origin === tunnel);
      const find = (test: (r: Seen) => boolean, name: string) => {
        const found = requests.find(test);
        expect(found, `${name} was requested`).toBeTruthy();
        return found!;
      };
      const script = find((r) => r.url.pathname.endsWith('/session.js'), "the gateway's card script");
      const element = find((r) => r.url.pathname.endsWith('/element'), 'the card frame');
      const elementJs = find((r) => r.url.pathname.endsWith('/element.js'), 'element.js');
      const hostedJs = find((r) => r.url.pathname.endsWith('/hosted.js'), 'hosted.js');
      const view = find((r) => r.url.pathname.endsWith('/GetCheckout'), 'GetCheckout');
      const prepare = find((r) => r.url.pathname.endsWith('/PrepareMethod'), 'PrepareMethod');

      info.annotations.push({ type: 'our-bytes', description: ours.map((r) => `${r.url.pathname} ${r.bytes}`).join(', ') });
      expect(ours.length, 'our own requests').toBeLessThanOrEqual(ourRequestBudget);
      expect(Math.round(ours.reduce((a, r) => a + r.bytes, 0) / 1024), `our own kilobytes: ${ours.map((r) => `${r.url.pathname} ${(r.bytes / 1024).toFixed(1)}`).join(', ')}`).toBeLessThanOrEqual(ourKbBudget);
      expect(element.start, 'the card frame starts with the page, not after its scripts').toBeLessThan(hostedJs.end);
      expect(script.start, "the gateway's script is fetched ahead, before element.js has even arrived").toBeLessThan(elementJs.end);
      expect(prepare.start, 'the element asks both questions at once: the second starts before the first is answered').toBeLessThan(view.end);
      expect(view.start, 'the element asks both questions at once: the second starts before the first is answered').toBeLessThan(prepare.end);
    }
  } finally {
    await browser.close();
  }
  const median = [...times].sort((a, b) => a - b)[Math.floor(times.length / 2)];
  expect(median, 'card form ready on the slow phone, the middle of the loads').toBeLessThan(readyBudgetMs);
  info.annotations.push({ type: 'card-ready-ms', description: times.join(', ') });
});

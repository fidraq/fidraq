import { test as base, expect, type Response } from '@playwright/test';
import { dashboard as dashboardUrl } from './dashboard';
import { edgeAnswerHeader, payerIP, tunnelHeaders } from './edge';

function answeredBy(response: Response): string {
  const headers = response.headers();
  if (headers[edgeAnswerHeader]) return `the e2e edge proxy (${headers[edgeAnswerHeader]})`;
  if (headers['request-id']) return `khazina (request ${headers['request-id']})`;
  if (headers['cf-ray']) return `Cloudflare or cloudflared, before the request reached this machine's edge proxy (ray ${headers['cf-ray']})`;
  return `a server that calls itself ${headers['server'] ?? 'nothing'}, which is neither khazina, the e2e edge proxy nor Cloudflare`;
}

export const test = base.extend({
  context: async ({ context, baseURL }, use, info) => {
    const tunnel = new URL(baseURL!).origin;
    const dashboard = new URL(dashboardUrl()).origin;
    await context.route((url) => url.origin === tunnel || url.origin === dashboard, (route) =>
      route.continue({ headers: { ...route.request().headers(), ...tunnelHeaders() } }),
    );
    const seen: string[] = [];
    const started = Date.now();
    const note = (line: string) => seen.push(`+${((Date.now() - started) / 1000).toFixed(1)}s ${line}`);
    const where = (url: string) => {
      const parsed = new URL(url);
      return parsed.origin === tunnel || parsed.origin === dashboard ? parsed.pathname : `${parsed.host} (outside fidraq)`;
    };
    context.on('page', (page) => {
      const tab = `tab${context.pages().indexOf(page) + 1}`;
      page.on('console', (m) => {
        const from = m.location().url;
        if ((m.type() === 'error' || m.type() === 'warning') && from && [tunnel, dashboard].includes(new URL(from).origin)) {
          note(`${tab} console.${m.type()}: ${m.text()}`);
        }
      });
      page.on('pageerror', (e) => note(`${tab} page error: ${e.message}`));
      page.on('requestfailed', (r) => note(`${tab} request failed: ${r.method()} ${where(r.url())} ${r.failure()?.errorText}`));
      page.on('response', (r) => {
        if (r.status() >= 400) note(`${tab} HTTP ${r.status()}: ${r.request().method()} ${where(r.url())}${r.status() >= 500 ? `, answered by ${answeredBy(r)}` : ''}`);
      });
    });
    await use(context);
    if (info.status !== info.expectedStatus && seen.length > 0) {
      console.log(`\n--- browser diagnostics for "${info.title}" ---\n${seen.join('\n')}\n---`);
    }
  },
});

export { expect, payerIP, tunnelHeaders };

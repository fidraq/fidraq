import fs from 'fs';
import path from 'path';
import testCards from '../../docs/test-cards.json' with { type: 'json' };

const dashboard = `${process.env.DASHBOARD_URL ?? 'http://localhost:5173'}/api`;
const mailpit = process.env.MAILPIT_URL ?? 'http://localhost:8025';
const email = process.env.DEV_EMAIL ?? 'dev@fidraq.test';
const shopPort = Number(process.env.DEV_SHOP_PORT ?? '4242');
const shop = `http://localhost:${shopPort}`;
const api = process.env.API_URL ?? 'http://localhost:8080';
const keyFile = path.resolve(import.meta.dir, '.shop-key');

type Merchant = { token: string; accountId: string };

class CallError extends Error {
  constructor(readonly method: string, readonly status: number, readonly body: string) {
    super(`${method} answered ${status}: ${body}`);
  }
}

const sessionCookie = '__Host-fidraq_session';
const signInCookie = '__Host-fidraq_sign_in';

async function send(method: string, body: object, cookies: Record<string, string>): Promise<Response> {
  const headers: Record<string, string> = { 'Content-Type': 'application/json' };
  const pairs = Object.entries(cookies).map(([name, value]) => `${name}=${value}`);
  if (pairs.length > 0) headers.Cookie = pairs.join('; ');
  return fetch(`${dashboard}/${method}`, { method: 'POST', headers, body: JSON.stringify(body) });
}

async function call<T>(method: string, body: object, session?: string): Promise<T> {
  const res = await send(method, body, session ? { [sessionCookie]: session } : {});
  const text = await res.text();
  if (res.status !== 200) throw new CallError(method, res.status, text);
  return JSON.parse(text) as T;
}

function cookieFrom(res: Response, name: string): string {
  for (const line of res.headers.getSetCookie()) {
    const [pair] = line.split(';');
    const at = pair.indexOf('=');
    if (pair.slice(0, at) === name && at + 1 < pair.length) return pair.slice(at + 1);
  }
  throw new Error(`${dashboard} set no ${name} cookie; is diwan running on DASHBOARD_URL with its /api proxy?`);
}

async function mailpitGet<T>(path: string): Promise<T> {
  const res = await fetch(new URL(path, mailpit));
  if (!res.ok) throw new Error(`Mailpit answered ${res.status} for ${path}; is it running (mise run dev:db)?`);
  return (await res.json()) as T;
}

async function codeFor(after: number): Promise<string | undefined> {
  const found = await mailpitGet<{ messages: { Subject: string; Created: string }[] }>(`/api/v1/search?query=${encodeURIComponent(`to:${email}`)}&limit=1`);
  const latest = found.messages[0];
  if (!latest || Date.parse(latest.Created) < after) return undefined;
  return latest.Subject.match(/([0-9]{6})/)?.[1];
}

const devOrganizationRequest = '7b2e4c9a-1d3f-4e8b-a6c5-2f9d0e1b3a7c';

async function devAccount(token: string): Promise<string> {
  const { organizations = [] } = await call<{ organizations?: { accounts?: { id: string }[] }[] }>('fidraq.dashboard.workspace.v1.WorkspaceService/GetWorkspace', {}, token);
  const existing = organizations.flatMap((o) => o.accounts ?? [])[0];
  if (existing) return existing.id;
  const made = await call<{ accounts: { id: string }[] }>('fidraq.dashboard.workspace.v1.WorkspaceService/CreateOrganization', {
    displayName: 'Dev organization',
    accountDisplayName: 'Dev shop',
    idempotencyKey: devOrganizationRequest,
  }, token);
  console.log('✓ made the Dev organization with its Dev shop account, since this database had none');
  return made.accounts[0].id;
}

async function signIn(): Promise<Merchant> {
  const started = Date.now() - 1000;
  const res = await send('fidraq.dashboard.auth.v1.AuthService/StartEmailSignIn', { email }, {});
  if (res.status !== 200) throw new CallError('StartEmailSignIn', res.status, await res.text());
  const browser = cookieFrom(res, signInCookie);
  for (let i = 0; i < 50; i++) {
    const code = await codeFor(started);
    if (code) {
      const verified = await send('fidraq.dashboard.auth.v1.AuthService/VerifyEmailCode', { code }, { [signInCookie]: browser });
      if (verified.status !== 200) throw new CallError('VerifyEmailCode', verified.status, await verified.text());
      const token = cookieFrom(verified, sessionCookie);
      return { token, accountId: await devAccount(token) };
    }
    await new Promise((resolve) => setTimeout(resolve, 200));
  }
  throw new Error(`no sign-in email for ${email} reached Mailpit at ${mailpit}; is khazina running with EMAILER = "smtp"?`);
}

async function connectGateway(m: Merchant) {
  const { gateways = [] } = await call<{ gateways?: { id: string; active?: boolean }[] }>('fidraq.dashboard.gateway.v1.GatewayService/ListGateways', { accountId: m.accountId, environment: 'ENVIRONMENT_TEST' }, m.token);
  if (gateways.some((g) => g.active)) {
    console.log('✓ the sandbox account already has an active MPGS gateway');
    return;
  }
  const baseUrl = process.env.KHAZINA_TEST_MPGS_BASE_URL;
  const merchantId = process.env.KHAZINA_TEST_MPGS_MERCHANT_ID;
  const password = process.env.KHAZINA_TEST_MPGS_API_PASSWORD;
  if (!baseUrl || !merchantId || !password) {
    throw new Error('set KHAZINA_TEST_MPGS_BASE_URL, KHAZINA_TEST_MPGS_MERCHANT_ID and KHAZINA_TEST_MPGS_API_PASSWORD in mise.local.toml first');
  }
  const gateway = gateways[0] ?? (await call<{ id: string }>('fidraq.dashboard.gateway.v1.GatewayService/CreateGateway', {
    accountId: m.accountId,
    environment: 'ENVIRONMENT_TEST',
    displayName: 'MPGS sandbox',
    mpgs: { host: baseUrl.replace(/^https:\/\//, '').replace(/\/$/, ''), merchantId, password },
  }, m.token));
  await call('fidraq.dashboard.gateway.v1.GatewayService/ActivateGateway', { gatewayId: gateway.id }, m.token);
  console.log('✓ connected and turned on the MPGS sandbox gateway');
  const notificationSecret = process.env.KHAZINA_TEST_MPGS_NOTIFICATION_SECRET;
  if (notificationSecret) {
    await call('fidraq.dashboard.gateway.v1.GatewayService/SetGatewayNotificationSecret', { gatewayId: gateway.id, notificationSecret }, m.token);
    console.log('✓ saved the notification secret, so MPGS can send payment updates once khazina has a public https API address');
  }
}

async function addLocalhost(m: Merchant) {
  try {
    await call('fidraq.payments.v1.PaymentMethodDomainService/CreatePaymentMethodDomain', {
      accountId: m.accountId,
      environment: 'ENVIRONMENT_TEST',
      paymentMethodDomain: { domainName: 'localhost' },
    }, m.token);
    console.log('✓ added localhost as a payment method domain, so the dev shop can embed the checkout');
  } catch (err) {
    if (!(err instanceof CallError && err.body.includes('DOMAIN_ALREADY_ADDED'))) throw err;
    console.log('✓ localhost is already a payment method domain');
  }
}

type Mode = 'UI_MODE_HOSTED_PAGE' | 'UI_MODE_EMBEDDED_PAGE' | 'UI_MODE_ELEMENTS';

async function rest<T>(secret: string, method: string, route: string, body?: object, headers: Record<string, string> = {}): Promise<T> {
  const res = await fetch(new URL(route, api), {
    method,
    headers: { Authorization: `Bearer ${secret}`, ...(body ? { 'Content-Type': 'application/json' } : {}), ...headers },
    body: body ? JSON.stringify(body) : undefined,
  });
  const text = await res.text();
  if (!res.ok) throw new CallError(`${method} ${route}`, res.status, text);
  return JSON.parse(text) as T;
}

async function keyWorks(secret: string): Promise<boolean> {
  try {
    await rest(secret, 'GET', '/v1/checkoutSessions?pageSize=1');
    return true;
  } catch (err) {
    if (err instanceof CallError && err.status === 401) return false;
    throw err;
  }
}

async function shopKey(m: Merchant) {
  if (fs.existsSync(keyFile) && (await keyWorks(fs.readFileSync(keyFile, 'utf8').trim()))) {
    console.log('✓ the dev shop already has a working test secret key');
    return;
  }
  const key = await call<{ secret: string }>('fidraq.dashboard.developer.v1.ApiKeyService/CreateApiKey', {
    accountId: m.accountId,
    environment: 'ENVIRONMENT_TEST',
    displayName: 'Dev shop server',
  }, m.token);
  const fresh = `${keyFile}.${process.pid}`;
  fs.writeFileSync(fresh, `${key.secret}\n`, { mode: 0o600 });
  fs.renameSync(fresh, keyFile);
  console.log(`✓ made a test secret key for the dev shop and saved it in ${path.relative(process.cwd(), keyFile)} (git ignores it)`);
}

function readShopKey(): string {
  if (!fs.existsSync(keyFile)) throw new Error('The dev shop has no secret key yet. Run mise run dev:sandbox first.');
  return fs.readFileSync(keyFile, 'utf8').trim();
}

async function session(secret: string, mode: Mode, description: string, amount: string) {
  const order = {
    uiMode: mode,
    amount,
    currencyCode: 'BHD',
    description,
    ...(mode === 'UI_MODE_HOSTED_PAGE' ? {} : { returnUrl: `${shop}/thanks?session={CHECKOUT_SESSION_ID}` }),
  };
  const attempt = { 'Idempotency-Key': crypto.randomUUID() };
  const create = () => rest<{ id: string; url?: string; clientSecret?: string }>(secret, 'POST', '/v1/checkoutSessions', order, attempt);
  try {
    return await create();
  } catch (err) {
    if (err instanceof CallError && err.status < 500) throw err;
    return create();
  }
}

const sharedCheckout = path.resolve(import.meta.dir, '.checkout-url');
const checkoutBase = fs.existsSync(sharedCheckout) ? fs.readFileSync(sharedCheckout, 'utf8').trim() : (process.env.CHECKOUT_URL ?? process.env.API_URL ?? 'http://localhost:8080');
const publicCheckout = checkoutBase.startsWith('https://');
const spaced = (number: string) => number.replace(/(\d{4})(?=\d)/g, '$1 ');
const cardLines = testCards.cards.map((card) => {
  const result = card.name === 'challenge' && !publicCheckout ? `${card.result.en}, which only finishes on a public https checkout: run mise run dev:public` : card.result.en;
  return `  ${spaced(card.number)}  ${card.month}/${card.year}  CVC ${card.cvc}  ${result}`;
});
const cards = `\nTest cards on the ${testCards.gateway} (any name):\n${cardLines.join('\n')}\n`;

async function setup() {
  const merchant = await signIn();
  await connectGateway(merchant);
  await addLocalhost(merchant);
  await shopKey(merchant);
  const hosted = await session(readShopKey(), 'UI_MODE_HOSTED_PAGE', 'Dev order', '1.250');
  console.log(`\nHosted checkout: ${hosted.url}`);
  console.log(`Dashboard:       ${process.env.DASHBOARD_URL ?? 'http://localhost:5173'} (sign in as ${email}, the link lands in ${mailpit})`);
  console.log(`Dev shop:        mise run dev:shop, then open ${shop} for embedded and elements`);
  console.log(cards);
}

function page(title: string, body: string) {
  return `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>${title}</title>
<style>body{font:16px/1.5 system-ui,sans-serif;margin:0;background:#f6f5f2;color:#1c1917}main{max-width:480px;margin:0 auto;padding:32px 20px}h1{font-size:22px}a{color:#0b6e4f}button{font:inherit;inline-size:100%;margin-top:16px;padding:12px;border:0;border-radius:10px;background:#0b6e4f;color:#fff;cursor:pointer}button:disabled{opacity:.5;cursor:default}.error{color:#b42318}</style>
<main>${body}</main></html>`;
}

async function serveShop() {
  const secret = readShopKey();
  if (!(await keyWorks(secret))) throw new Error('The dev shop key no longer works, maybe after mise run dev:reset. Run mise run dev:sandbox to make a new one.');
  const sdk = new URL('/v1/fidraq.js', checkoutBase).href;

  Bun.serve({
    port: shopPort,
    async fetch(req) {
      const url = new URL(req.url);
      const html = (body: string) => new Response(body, { headers: { 'Content-Type': 'text/html; charset=utf-8' } });
      if (url.pathname === '/') {
        return html(page('Dev shop', `<h1>Dev shop</h1><p>A pretend merchant site on localhost, using fidraq.js the way a real shop would.</p>
<p><a href="/embedded">Embedded checkout</a> — the whole checkout inside this page.</p>
<p><a href="/elements">Elements</a> — this page owns the layout and the pay button; fidraq.js only adds the card fields.</p>`));
      }
      if (url.pathname === '/thanks') {
        return html(page('Thanks', `<h1>Thanks for your order</h1><p>The checkout sent you back here with session <code>${(url.searchParams.get('session') ?? '').replace(/[^\w]/g, '')}</code>.</p><p><a href="/">Back to the shop</a></p>`));
      }
      if (url.pathname === '/embedded') {
        const s = await session(secret, 'UI_MODE_EMBEDDED_PAGE', 'Dev shop order', '6.000');
        return html(page('Embedded checkout', `<h1>Checkout</h1><div id="checkout"></div>
<script src="${sdk}"></script>
<script>
Fidraq().initEmbeddedCheckout({ clientSecret: ${JSON.stringify(s.clientSecret)} }).then((c) => c.mount('#checkout'))
</script>`));
      }
      if (url.pathname === '/elements') {
        const s = await session(secret, 'UI_MODE_ELEMENTS', 'Dev shop basket', '4.500');
        return html(page('Elements', `<h1>Your basket</h1><p>One coffee grinder, 4.500 BHD</p>
<div id="payment"></div><button id="pay" disabled>Pay 4.500 BHD</button><p class="error" id="error"></p>
<script src="${sdk}"></script>
<script>
(async () => {
  const checkout = await Fidraq().initCheckout({ clientSecret: ${JSON.stringify(s.clientSecret)}, appearance: { variables: { colorPrimary: '#0b6e4f', borderRadius: '10px' } } })
  const pay = document.getElementById('pay')
  const error = document.getElementById('error')
  checkout.on('change', (e) => { pay.disabled = e.status !== 'open'; error.textContent = e.error?.message ?? '' })
  checkout.createPaymentElement().mount('#payment')
  pay.addEventListener('click', async () => {
    pay.disabled = true
    const result = await checkout.confirm()
    if (result.type === 'error') { error.textContent = result.error.message; pay.disabled = false }
  })
})()
</script>`));
      }
      return new Response('Not found', { status: 404 });
    },
    error(err) {
      return new Response(page('Error', `<h1>The dev shop hit a problem</h1><p class="error">${String(err.message).replace(/[<&]/g, '')}</p>`), { status: 500, headers: { 'Content-Type': 'text/html; charset=utf-8' } });
    },
  });
  console.log(`Dev shop on ${shop}`);
  console.log(cards);
}

const command = process.argv[2] ?? 'setup';
if (command === 'shop') {
  await serveShop();
} else if (command === 'setup') {
  await setup();
} else {
  console.error(`unknown command ${command}: use setup or shop`);
  process.exit(2);
}

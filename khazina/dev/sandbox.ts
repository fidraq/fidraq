import fs from 'fs';
import path from 'path';

const api = process.env.VITE_API_URL ?? 'http://localhost:8080';
const mailpit = process.env.MAILPIT_URL ?? 'http://localhost:8025';
const email = process.env.DEV_EMAIL ?? 'dev@fidraq.test';
const shopPort = Number(process.env.DEV_SHOP_PORT ?? '4242');
const shop = `http://localhost:${shopPort}`;

type Merchant = { token: string; accountId: string };

class CallError extends Error {
  constructor(readonly method: string, readonly status: number, readonly body: string) {
    super(`${method} answered ${status}: ${body}`);
  }
}

async function call<T>(method: string, body: object, token?: string): Promise<T> {
  const headers: Record<string, string> = { 'Content-Type': 'application/json' };
  if (token) headers.Authorization = `Bearer ${token}`;
  const res = await fetch(new URL(`/${method}`, api), { method: 'POST', headers, body: JSON.stringify(body) });
  const text = await res.text();
  if (res.status !== 200) throw new CallError(method, res.status, text);
  return JSON.parse(text) as T;
}

async function mailpitGet<T>(path: string): Promise<T> {
  const res = await fetch(new URL(path, mailpit));
  if (!res.ok) throw new Error(`Mailpit answered ${res.status} for ${path}; is it running (mise run dev:db)?`);
  return (await res.json()) as T;
}

async function mailFor(after: number): Promise<string | undefined> {
  const found = await mailpitGet<{ messages: { ID: string; Created: string }[] }>(`/api/v1/search?query=${encodeURIComponent(`to:${email}`)}&limit=1`);
  const latest = found.messages[0];
  if (!latest || Date.parse(latest.Created) < after) return undefined;
  const message = await mailpitGet<{ Text: string }>(`/api/v1/message/${latest.ID}`);
  return message.Text.match(/token=([0-9a-f-]{36})/)?.[1];
}

async function signIn(): Promise<Merchant> {
  const started = Date.now() - 1000;
  await call('fidraq.dashboard.auth.v1.AuthService/InitiateAuth', { email });
  for (let i = 0; i < 50; i++) {
    const token = await mailFor(started);
    if (token) {
      const { accessToken } = await call<{ accessToken: string }>('fidraq.dashboard.auth.v1.AuthService/CompleteAuth', { token });
      const workspace = await call<{ organizations: { projects: { id: string }[] }[] }>('fidraq.dashboard.workspace.v1.WorkspaceService/GetWorkspace', {}, accessToken);
      return { token: accessToken, accountId: workspace.organizations[0].projects[0].id };
    }
    await new Promise((resolve) => setTimeout(resolve, 200));
  }
  throw new Error(`no sign-in email for ${email} reached Mailpit at ${mailpit}; is khazina running with EMAILER = "smtp"?`);
}

async function connectGateway(m: Merchant) {
  const { gateways = [] } = await call<{ gateways?: { id: string; active?: boolean }[] }>('fidraq.dashboard.gateway.v1.GatewayService/ListGateways', { accountId: m.accountId, environment: 'ENVIRONMENT_SANDBOX' }, m.token);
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
    environment: 'ENVIRONMENT_SANDBOX',
    displayName: 'MPGS sandbox',
    mpgs: { host: baseUrl.replace(/^https:\/\//, '').replace(/\/$/, ''), merchantId, password },
  }, m.token));
  await call('fidraq.dashboard.gateway.v1.GatewayService/ActivateGateway', { gatewayId: gateway.id }, m.token);
  console.log('✓ connected and turned on the MPGS sandbox gateway');
}

async function addLocalhost(m: Merchant) {
  try {
    await call('fidraq.payments.v1.PaymentMethodDomainService/CreatePaymentMethodDomain', {
      accountId: m.accountId,
      environment: 'ENVIRONMENT_SANDBOX',
      paymentMethodDomain: { domainName: 'localhost' },
    }, m.token);
    console.log('✓ added localhost as a payment method domain, so the dev shop can embed the checkout');
  } catch (err) {
    if (!(err instanceof CallError && err.body.includes('DOMAIN_ALREADY_ADDED'))) throw err;
    console.log('✓ localhost is already a payment method domain');
  }
}

type Mode = 'UI_MODE_HOSTED_PAGE' | 'UI_MODE_EMBEDDED_PAGE' | 'UI_MODE_ELEMENTS';

async function session(m: Merchant, mode: Mode, description: string, amount: string) {
  return call<{ id: string; url?: string; clientSecret?: string }>('fidraq.payments.v1.CheckoutSessionService/CreateCheckoutSession', {
    accountId: m.accountId,
    environment: 'ENVIRONMENT_SANDBOX',
    uiMode: mode,
    amount,
    currencyCode: 'BHD',
    description,
    returnUrl: mode === 'UI_MODE_HOSTED_PAGE' ? '' : `${shop}/thanks?session={CHECKOUT_SESSION_ID}`,
  }, m.token);
}

const sharedCheckout = path.resolve(import.meta.dir, '.checkout-url');
const checkoutBase = fs.existsSync(sharedCheckout) ? fs.readFileSync(sharedCheckout, 'utf8').trim() : (process.env.CHECKOUT_URL ?? api);
const publicCheckout = checkoutBase.startsWith('https://');
const challengeLine = publicCheckout
  ? '  5123 4500 0000 0008  01/39  asks for 3-D Secure, then pays'
  : '  5123 4500 0000 0008  01/39  asks for 3-D Secure, which only finishes on a public https checkout: run mise run dev:public';
const cards = `
Test cards (any name, CVC 100):
${challengeLine}
  5123 4567 8901 2346  01/39  pays without a challenge
  5123 4567 8901 2346  05/39  declined
`;

async function setup() {
  const merchant = await signIn();
  await connectGateway(merchant);
  await addLocalhost(merchant);
  const hosted = await session(merchant, 'UI_MODE_HOSTED_PAGE', 'Dev order', '1.250');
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
  let merchant: Merchant | null = null;
  const fresh = async <T>(work: (m: Merchant) => Promise<T>): Promise<T> => {
    merchant ??= await signIn();
    try {
      return await work(merchant);
    } catch (err) {
      if (!(err instanceof CallError && err.status === 401)) throw err;
      merchant = await signIn();
      return work(merchant);
    }
  };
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
        const s = await fresh((m) => session(m, 'UI_MODE_EMBEDDED_PAGE', 'Dev shop order', '6.000'));
        return html(page('Embedded checkout', `<h1>Checkout</h1><div id="checkout"></div>
<script src="${sdk}"></script>
<script>
Fidraq().initEmbeddedCheckout({ clientSecret: ${JSON.stringify(s.clientSecret)} }).then((c) => c.mount('#checkout'))
</script>`));
      }
      if (url.pathname === '/elements') {
        const s = await fresh((m) => session(m, 'UI_MODE_ELEMENTS', 'Dev shop basket', '4.500'));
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

import fs from 'fs';
import path from 'path';
import { client, reason, signIn } from '@fidraq/devkit';
import { ApiKeyService, Environment as KeyEnvironment } from '@fidraq/proto/fidraq/dashboard/developer/v1/api_keys_pb';
import { Environment as GatewayEnvironment, GatewayService } from '@fidraq/proto/fidraq/dashboard/gateway/v1/gateway_pb';
import { WorkspaceService } from '@fidraq/proto/fidraq/dashboard/workspace/v1/workspace_pb';
import { PaymentMethodDomainService } from '@fidraq/proto/fidraq/payments/v1/payment_method_domains_pb';
import { Environment } from '@fidraq/proto/fidraq/payments/v1/types_pb';
import testCards from '../../docs/test-cards.json' with { type: 'json' };

const dashboardUrl = process.env.DASHBOARD_URL ?? 'http://localhost:5173';
const dashboardApi = `${dashboardUrl}/api`;
const mailpit = process.env.MAILPIT_URL ?? 'http://localhost:8025';
const email = process.env.DEV_EMAIL ?? 'dev@fidraq.test';
const shopPort = Number(process.env.DEV_SHOP_PORT ?? '4242');
const shop = `http://localhost:${shopPort}`;
const api = process.env.API_URL ?? 'http://localhost:8080';
const keyFile = path.resolve(import.meta.dir, '.shop-key');
const publishableKeyFile = path.resolve(import.meta.dir, '.shop-publishable-key');

type Merchant = { session: string; accountId: string };

class CallError extends Error {
  constructor(readonly method: string, readonly status: number, readonly body: string) {
    super(`${method} answered ${status}: ${body}`);
  }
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

async function devAccount(session: string): Promise<string> {
  const workspace = client(WorkspaceService, dashboardApi, { session });
  const { organizations } = await workspace.getWorkspace({});
  const existing = organizations.flatMap((o) => o.accounts)[0];
  if (existing) return existing.id;
  const made = await workspace.createOrganization({ displayName: 'Dev organization', accountDisplayName: 'Dev shop', idempotencyKey: devOrganizationRequest });
  console.log('✓ made the Dev organization with its Dev shop account, since this database had none');
  return made.accounts[0].id;
}

async function signInAsDev(): Promise<Merchant> {
  const after = Date.now() - 1000;
  let session: string;
  try {
    session = await signIn({ dashboardApi, email, code: () => codeFor(after) });
  } catch (err) {
    throw new Error(`could not sign in as ${email} through ${dashboardUrl}: ${String(err)}. Is mise run dev running, so the code reaches Mailpit at ${mailpit}?`);
  }
  return { session, accountId: await devAccount(session) };
}

async function connectGateway(m: Merchant) {
  const gatewayService = client(GatewayService, dashboardApi, { session: m.session });
  const { gateways } = await gatewayService.listGateways({ accountId: m.accountId, environment: GatewayEnvironment.TEST });
  if (gateways.some((g) => g.routedCurrencyCodes.length > 0)) {
    console.log('✓ the dev account already has an MPGS gateway taking payments');
    return;
  }
  const baseUrl = process.env.KHAZINA_TEST_MPGS_BASE_URL;
  const merchantId = process.env.KHAZINA_TEST_MPGS_MERCHANT_ID;
  const password = process.env.KHAZINA_TEST_MPGS_API_PASSWORD;
  if (!baseUrl || !merchantId || !password) {
    throw new Error('set KHAZINA_TEST_MPGS_BASE_URL, KHAZINA_TEST_MPGS_MERCHANT_ID and KHAZINA_TEST_MPGS_API_PASSWORD in mise.local.toml first');
  }
  const gateway = gateways[0] ?? (await gatewayService.createGateway({
    accountId: m.accountId,
    environment: GatewayEnvironment.TEST,
    displayName: 'MPGS sandbox',
    credentials: { case: 'mpgs', value: { host: baseUrl.replace(/^https:\/\//, '').replace(/\/$/, ''), merchantId, password } },
  }));
  await gatewayService.activateGateway({ gatewayId: gateway.id });
  console.log('✓ connected and turned on the MPGS sandbox gateway');
  const notificationSecret = process.env.KHAZINA_TEST_MPGS_NOTIFICATION_SECRET;
  if (notificationSecret) {
    await gatewayService.setGatewayNotificationSecret({ gatewayId: gateway.id, notificationSecret });
    console.log('✓ saved the notification secret, so MPGS can send payment updates once khazina has a public https API address');
  }
}

async function addLocalhost(m: Merchant) {
  try {
    await client(PaymentMethodDomainService, dashboardApi, { session: m.session }).createPaymentMethodDomain({
      accountId: m.accountId,
      environment: Environment.TEST,
      paymentMethodDomain: { domainName: 'localhost' },
    });
    console.log('✓ added localhost as a payment method domain, so the dev shop can embed the checkout');
  } catch (err) {
    if (reason(err) !== 'DOMAIN_ALREADY_ADDED') throw err;
    console.log('✓ localhost is already a payment method domain');
  }
}

type Mode = 'HOSTED_PAGE' | 'EMBEDDED_PAGE' | 'ELEMENTS';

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
  const key = await client(ApiKeyService, dashboardApi, { session: m.session }).createApiKey({
    accountId: m.accountId,
    environment: KeyEnvironment.TEST,
    displayName: 'Dev shop server',
  });
  const fresh = `${keyFile}.${process.pid}`;
  fs.writeFileSync(fresh, `${key.secret}\n`, { mode: 0o600 });
  fs.renameSync(fresh, keyFile);
  console.log(`✓ made a test secret key for the dev shop and saved it in ${path.relative(process.cwd(), keyFile)} (git ignores it)`);
}

async function shopPublishableKey(m: Merchant) {
  const { key } = await client(ApiKeyService, dashboardApi, { session: m.session }).getPublishableKey({ accountId: m.accountId, environment: KeyEnvironment.TEST });
  const fresh = `${publishableKeyFile}.${process.pid}`;
  fs.writeFileSync(fresh, `${key}\n`);
  fs.renameSync(fresh, publishableKeyFile);
  console.log(`✓ saved the dev account's test publishable key in ${path.relative(process.cwd(), publishableKeyFile)} for fidraq.js in the dev shop`);
}

function readShopPublishableKey(): string {
  if (!fs.existsSync(publishableKeyFile)) throw new Error('The dev shop has no publishable key yet. Run mise run dev:seed first.');
  return fs.readFileSync(publishableKeyFile, 'utf8').trim();
}

function readShopKey(): string {
  if (!fs.existsSync(keyFile)) throw new Error('The dev shop has no secret key yet. Run mise run dev:seed first.');
  return fs.readFileSync(keyFile, 'utf8').trim();
}

async function session(secret: string, mode: Mode, description: string, amount: string) {
  const order = {
    uiMode: mode,
    amount,
    currencyCode: 'BHD',
    description,
    ...(mode === 'HOSTED_PAGE' ? {} : { returnUrl: `${shop}/thanks?session={CHECKOUT_SESSION_ID}` }),
    ...(mode === 'ELEMENTS' ? { customerDetails: { name: 'Saleh Al-Rundi', email: 'abualbaqa.alrundi@example.com' } } : {}),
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
  const merchant = await signInAsDev();
  await connectGateway(merchant);
  await addLocalhost(merchant);
  await shopKey(merchant);
  await shopPublishableKey(merchant);
  const hosted = await session(readShopKey(), 'HOSTED_PAGE', 'Dev order', '1.250');
  console.log(`\nHosted checkout: ${hosted.url}`);
  console.log(`Dashboard:       ${dashboardUrl} (sign in as ${email}, the link lands in ${mailpit})`);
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
  if (!(await keyWorks(secret))) throw new Error('The dev shop key no longer works, maybe after mise run dev:reset. Run mise run dev:seed to make a new one.');
  const publishableKey = JSON.stringify(readShopPublishableKey());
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
        const s = await session(secret, 'EMBEDDED_PAGE', 'Dev shop order', '6.000');
        return html(page('Embedded checkout', `<h1>Checkout</h1><div id="checkout"></div>
<script src="${sdk}"></script>
<script>
Fidraq(${publishableKey}).initEmbeddedCheckout({ clientSecret: ${JSON.stringify(s.clientSecret)} }).then((c) => c.mount('#checkout'))
</script>`));
      }
      if (url.pathname === '/elements') {
        const s = await session(secret, 'ELEMENTS', 'Dev shop basket', '4.500');
        return html(page('Elements', `<h1>Your basket</h1><p>One coffee grinder, 4.500 BHD</p>
<div id="payment"></div><button id="pay" disabled>Pay 4.500 BHD</button><p class="error" id="error"></p>
<script src="${sdk}"></script>
<script>
(async () => {
  const checkout = await Fidraq(${publishableKey}).initCheckout({ clientSecret: ${JSON.stringify(s.clientSecret)}, appearance: { variables: { colorPrimary: '#0b6e4f', borderRadius: '10px' } } })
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

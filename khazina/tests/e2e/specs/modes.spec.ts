import { Page } from '@playwright/test';
import { CheckoutSession_State, UiMode } from '@fidraq/proto/fidraq/payments/v1/types_pb';
import { test, expect } from '../fixtures/test';
import {
  cardFormReady,
  challengeCard,
  checkoutSession,
  checkoutStatus,
  expectPaid,
  fillCard,
  fillDetails,
  frictionlessCard,
  passChallenge,
  paymentMethodDomain,
  sandboxMerchant,
  watchForPolicyViolations,
} from '../fixtures/fidraq';

const shop = 'https://shop.example';
const stranger = 'https://stranger.example';

function sdk(baseURL: string) {
  return new URL('/v1/fidraq.js', baseURL).href;
}

async function serveShop(page: Page, origin: string, body: string) {
  await page.route(`${origin}/**`, (route) => {
    const url = new URL(route.request().url());
    const html = url.pathname === '/thanks' ? `<!doctype html><title>Thanks</title><h1 id="thanks">Thanks for your order</h1>` : body;
    return route.fulfill({ contentType: 'text/html; charset=utf-8', body: html });
  });
}

function elementsPage(baseURL: string, clientSecret: string) {
  return `<!doctype html><meta charset="utf-8"><title>Shop</title>
<h1>Your basket</h1>
<div id="payment" style="max-width: 420px"></div>
<button id="pay" disabled>Pay now</button>
<p id="status"></p><p id="error"></p>
<script src="${sdk(baseURL)}"></script>
<script>
(async () => {
  const fidraq = Fidraq({ locale: 'en' })
  const checkout = await fidraq.initCheckout({ clientSecret: ${JSON.stringify(clientSecret)}, appearance: { variables: { colorPrimary: '#0b6e4f', borderRadius: '10px' } } })
  checkout.on('change', (e) => { document.getElementById('status').textContent = e.status; document.getElementById('pay').disabled = e.status !== 'open' })
  const element = checkout.createPaymentElement()
  element.on('loaderror', (e) => { document.getElementById('error').textContent = e.error.code })
  element.mount('#payment')
  document.getElementById('pay').addEventListener('click', async () => {
    const result = await checkout.confirm({ customer: { name: 'Faisal Ahmed', email: 'faisal@example.com' } })
    if (result.type === 'error') document.getElementById('error').textContent = result.error.code
  })
})()
</script>`;
}

function embeddedPage(baseURL: string, clientSecret: string) {
  return `<!doctype html><meta charset="utf-8"><title>Shop</title>
<h1>Checkout</h1>
<div id="checkout"></div>
<script src="${sdk(baseURL)}"></script>
<script>
(async () => {
  const fidraq = Fidraq({ locale: 'en' })
  const embedded = await fidraq.initEmbeddedCheckout({ clientSecret: ${JSON.stringify(clientSecret)} })
  embedded.mount('#checkout')
})()
</script>`;
}

test('a merchant builds their own page with fidraq.js elements and the customer pays through 3-D Secure', async ({ page, baseURL }, info) => {
  const merchant = await sandboxMerchant();
  await paymentMethodDomain(merchant, 'shop.example');
  const session = await checkoutSession(merchant, '4.500', 'Order 4001', UiMode.ELEMENTS, `${shop}/thanks?session={CHECKOUT_SESSION_ID}`);
  expect(session.url).toBeFalsy();
  const violations = await watchForPolicyViolations(page);
  await serveShop(page, shop, elementsPage(baseURL!, session.clientSecret));

  await page.goto(`${shop}/basket`);
  await cardFormReady(page);
  await expect(page.locator('#status')).toHaveText('open');
  await page.screenshot({ path: info.outputPath('elements.png'), fullPage: true });

  await fillCard(page.frameLocator('#payment iframe'), challengeCard);
  await page.locator('#pay').click();
  await expect(page.getByRole('dialog')).toBeVisible({ timeout: 60000 });
  await page.screenshot({ path: info.outputPath('elements-challenge.png') });
  await passChallenge(page);

  await expect(page).toHaveURL(`${shop}/thanks?session=${session.id}`, { timeout: 60000 });
  const paid = await checkoutStatus(merchant, session.id);
  expect(paid.state).toBe(CheckoutSession_State.COMPLETE);
  expect(violations).toEqual([]);
});

test('a merchant embeds the checkout, 3-D Secure opens over their page and the customer lands on their return page', async ({ page, baseURL }, info) => {
  const merchant = await sandboxMerchant();
  await paymentMethodDomain(merchant, 'shop.example');
  const session = await checkoutSession(merchant, '6.000', 'Order 5001', UiMode.EMBEDDED_PAGE, `${shop}/thanks?session={CHECKOUT_SESSION_ID}`);
  const violations = await watchForPolicyViolations(page);
  await serveShop(page, shop, embeddedPage(baseURL!, session.clientSecret));

  await page.goto(`${shop}/checkout`);
  const embedded = page.frameLocator('#checkout iframe');
  await expect(embedded.getByText('Order 5001')).toBeVisible({ timeout: 30000 });
  await cardFormReady(embedded);
  await page.screenshot({ path: info.outputPath('embedded.png'), fullPage: true });

  await fillDetails(embedded);
  await fillCard(embedded.frameLocator('[data-payment-element] iframe'), challengeCard);
  await embedded.locator('[data-pay]').click();
  await expect(page.getByRole('dialog'), 'the bank opens over the merchant page, not squeezed inside the embedded frame').toBeVisible({ timeout: 60000 });
  await expect(embedded.getByRole('dialog')).toHaveCount(0);
  await page.screenshot({ path: info.outputPath('embedded-challenge.png') });
  await passChallenge(page);

  await expect(page).toHaveURL(`${shop}/thanks?session=${session.id}`, { timeout: 60000 });
  const paid = await checkoutStatus(merchant, session.id);
  expect(paid.state).toBe(CheckoutSession_State.COMPLETE);
  expect(violations).toEqual([]);
});

test('confirm before the element is ready answers instead of hanging, and the element comes back after unmount or destroy', async ({ page, baseURL }) => {
  const merchant = await sandboxMerchant();
  await paymentMethodDomain(merchant, 'shop.example');
  const session = await checkoutSession(merchant, '1.000', 'Order 4002', UiMode.ELEMENTS, `${shop}/thanks`);
  await serveShop(page, shop, `<!doctype html><meta charset="utf-8"><div id="payment"></div><p id="early"></p><button id="again">Again</button><button id="fresh">Fresh</button>
<script src="${sdk(baseURL!)}"></script>
<script>
(async () => {
  const checkout = await Fidraq({ locale: 'en' }).initCheckout({ clientSecret: ${JSON.stringify(session.clientSecret)} })
  let element = checkout.createPaymentElement()
  element.mount('#payment')
  const result = await checkout.confirm()
  document.getElementById('early').textContent = result.type + ':' + (result.error?.code ?? '')
  document.getElementById('again').addEventListener('click', () => { element.unmount(); element.mount('#payment') })
  document.getElementById('fresh').addEventListener('click', () => { element.destroy(); element = checkout.createPaymentElement(); element.mount('#payment') })
})()
</script>`);

  await page.goto(`${shop}/early`);
  await expect(page.locator('#early'), 'the queued confirm runs once the element is ready and finds the card empty').toHaveText('error:card_invalid', { timeout: 40000 });
  await page.locator('#again').click();
  await expect(page.locator('#payment iframe')).toHaveCount(1);
  await cardFormReady(page);
  await page.locator('#fresh').click();
  await expect(page.locator('#payment iframe')).toHaveCount(1);
  await cardFormReady(page);
  expect((await checkoutStatus(merchant, session.id)).state).toBe(CheckoutSession_State.OPEN);
});

test('a site the merchant never added cannot show their checkout, even with the client secret', async ({ page, baseURL }) => {
  const merchant = await sandboxMerchant();
  await paymentMethodDomain(merchant, 'shop.example');
  const session = await checkoutSession(merchant, '1.000', 'Order 6001', UiMode.ELEMENTS, `${shop}/thanks`);
  const refusals: string[] = [];
  page.on('console', (m) => {
    if (m.text().includes('frame-ancestors')) refusals.push(m.text());
  });
  await serveShop(page, stranger, elementsPage(baseURL!, session.clientSecret));

  await page.goto(`${stranger}/basket`);

  await expect.poll(() => refusals.length, { timeout: 30000 }).toBeGreaterThan(0);
  await expect(page.frameLocator('#payment iframe').locator('body[data-card-ready]')).not.toBeAttached();
  await expect(page.locator('#pay')).toBeDisabled();
  await expect(page.locator('#error'), 'the merchant hears that the element could not load').toHaveText('element_not_ready', { timeout: 40000 });
  const open = await checkoutStatus(merchant, session.id);
  expect(open.state).toBe(CheckoutSession_State.OPEN);
});

test('the hosted page cannot be framed by anyone', async ({ page }) => {
  const merchant = await sandboxMerchant();
  const session = await checkoutSession(merchant, '1.000', 'Order 6002');
  const refusals: string[] = [];
  page.on('console', (m) => {
    if (m.text().includes('frame-ancestors')) refusals.push(m.text());
  });
  await serveShop(page, shop, `<!doctype html><iframe src="${session.url}"></iframe>`);

  await page.goto(`${shop}/frame`);

  await expect.poll(() => refusals.length, { timeout: 30000 }).toBeGreaterThan(0);
  await expect(page.frameLocator('iframe').locator('[data-screen="pay"]')).not.toBeAttached();
});

test('the payment element keeps working when the hosted checkout shows it in Arabic on a phone', async ({ page }, info) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const merchant = await sandboxMerchant();
  const session = await checkoutSession(merchant, '7.250', 'طلب 7001');
  await page.goto(`${session.url}?lang=ar`);
  await cardFormReady(page);
  await fillDetails(page);
  await fillCard(page.frameLocator('[data-payment-element] iframe'), frictionlessCard);
  await page.locator('[data-pay]').click();
  await expectPaid(page);
  await expect(page.locator('.status-close')).toBeVisible();
  await page.screenshot({ path: info.outputPath('paid-ar-phone.png'), fullPage: true });
});

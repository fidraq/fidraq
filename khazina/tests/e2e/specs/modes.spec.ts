import { Page } from '@playwright/test';
import { Environment as KeyEnvironment } from '@fidraq/proto/fidraq/dashboard/developer/v1/api_keys_pb';
import { CheckoutSessionService } from '@fidraq/proto/fidraq/payments/v1/checkout_sessions_pb';
import { PaymentIntentService } from '@fidraq/proto/fidraq/payments/v1/payment_intents_pb';
import { CheckoutSession_State, CustomerFields_Requirement, CheckoutSession_UiMode } from '@fidraq/proto/fidraq/payments/v1/types_pb';
import { test, expect } from '../fixtures/test';
import {
  api,
  cardField,
  cardFormReady,
  challengeCard,
  checkoutSession,
  checkoutStatus,
  expectPaid,
  fillCard,
  fillDetails,
  frictionlessCard,
  layoutShift,
  passChallenge,
  paymentElement,
  paymentMethodDomain,
  publishableKey,
  sandboxMerchant,
  typedAs,
  watchForPolicyViolations,
  watchLayoutShift,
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

function elementsPage(baseURL: string, key: string, clientSecret: string, customer = '{}') {
  return `<!doctype html><meta charset="utf-8"><title>Shop</title>
<h1>Your basket</h1>
<div id="payment" style="max-width: 420px"></div>
<button id="pay" disabled>Pay now</button>
<p id="status"></p><p id="error"></p><p id="complete"></p><p id="focus"></p>
<script src="${sdk(baseURL)}"></script>
<script>
(async () => {
  const fidraq = Fidraq(${JSON.stringify(key)}, { locale: 'en' })
  const checkout = await fidraq.initCheckout({ clientSecret: ${JSON.stringify(clientSecret)}, appearance: { variables: { colorPrimary: '#0b6e4f', borderRadius: '10px' } } })
  checkout.on('change', (e) => { document.getElementById('status').textContent = e.status; document.getElementById('pay').disabled = e.status !== 'open' })
  const element = checkout.createPaymentElement()
  element.on('loaderror', (e) => { document.getElementById('error').textContent = e.error.code })
  element.on('change', (e) => { document.getElementById('complete').textContent = String(e.complete) })
  element.on('focus', () => { document.getElementById('focus').textContent += 'focus ' })
  element.on('blur', () => { document.getElementById('focus').textContent += 'blur ' })
  element.mount('#payment')
  document.getElementById('pay').addEventListener('click', async () => {
    try {
      const result = await checkout.confirm({ customerDetails: ${customer} })
      if (result.type === 'error') document.getElementById('error').textContent = result.error.code + ':' + (result.error.field ?? '')
    } catch (e) {
      document.getElementById('error').textContent = e.name + ':' + e.code + ':' + e.message
    }
  })
})()
</script>`;
}

function embeddedPage(baseURL: string, key: string, clientSecret: string) {
  return `<!doctype html><meta charset="utf-8"><title>Shop</title>
<h1>Checkout</h1>
<div id="checkout" style="min-block-size: 640px"></div>
<p>Questions about your order? Write to us.</p>
<script src="${sdk(baseURL)}"></script>
<script>
(async () => {
  const fidraq = Fidraq(${JSON.stringify(key)}, { locale: new URLSearchParams(location.search).get('lang') || 'en' })
  const embedded = await fidraq.initEmbeddedCheckout({ clientSecret: ${JSON.stringify(clientSecret)} })
  embedded.mount('#checkout')
})()
</script>`;
}

test('a merchant builds their own page with fidraq.js elements, the element asks the name and email itself, and the customer pays through 3-D Secure', async ({ page, baseURL }, info) => {
  const merchant = await sandboxMerchant();
  await paymentMethodDomain(merchant, 'shop.example');
  const session = await checkoutSession(merchant, '4.500', 'Order 4001', CheckoutSession_UiMode.ELEMENTS, `${shop}/thanks?session={CHECKOUT_SESSION_ID}`);
  expect(session.url).toBeFalsy();
  const violations = await watchForPolicyViolations(page);
  await serveShop(page, shop, elementsPage(baseURL!, await publishableKey(merchant), session.clientSecret));

  await page.goto(`${shop}/basket`);
  await cardFormReady(page);
  await expect(page.locator('#status')).toHaveText('open');
  const element = paymentElement(page);
  await expect(element.getByLabel('Email'), 'with no customer_fields the element asks the email, as Stripe Checkout does').toBeVisible();
  await expect(element.getByLabel('Name on card')).toBeVisible();
  await expect(element.locator('input[name="phone"]'), 'and not the phone').toHaveCount(0);
  await page.screenshot({ path: info.outputPath('elements.png'), fullPage: true });

  await fillCard(element, challengeCard);
  await element.locator('input[name="name"]').click();
  await expect(page.locator('#focus'), 'the element says focus once as the cursor comes in, and nothing while it moves between its own boxes').toHaveText('focus');
  await expect(page.locator('#complete'), 'a whole card is not enough while the details the element shows are empty').toHaveText('false');
  await page.locator('#pay').click();
  await expect(page.locator('#error'), 'the element checks its own details first').toHaveText('customer_invalid:email');
  await expect(element.locator('[data-error-for="email"]')).toHaveText('Enter your email.');
  await expect(element.locator('input[name="email"]')).toBeFocused();
  await expect(page.locator('#focus'), 'blur once the cursor leaves for Pay, and focus again when the element puts it in the email').toHaveText('focus blur focus');
  await fillDetails(page);
  await expect(page.locator('#complete')).toHaveText('true');
  await page.locator('#pay').click();
  await expect(page.getByRole('dialog')).toBeVisible({ timeout: 60000 });
  await page.screenshot({ path: info.outputPath('elements-challenge.png') });
  await passChallenge(page);

  await expect(page).toHaveURL(`${shop}/thanks?session=${session.id}`, { timeout: 60000 });
  const paid = await checkoutStatus(merchant, session.id);
  expect(paid.state).toBe(CheckoutSession_State.COMPLETE);
  const intent = await api(PaymentIntentService, merchant).getPaymentIntent({ paymentIntentId: paid.paymentIntent!.id });
  expect(intent.customerDetails?.email).toBe('abualbaqa.alrundi@example.com');
  expect(intent.customerDetails?.name).toBe('Saleh Al-Rundi');
  expect(violations).toEqual([]);
});

test('a click on a card box before the card form is ready puts the cursor there once it is, unless the customer has moved on', async ({ page, baseURL }) => {
  const merchant = await sandboxMerchant();
  await paymentMethodDomain(merchant, 'shop.example');
  const session = await checkoutSession(merchant, '4.500', 'Order 4002', CheckoutSession_UiMode.ELEMENTS, `${shop}/thanks?session={CHECKOUT_SESSION_ID}`);
  await serveShop(page, shop, elementsPage(baseURL!, await publishableKey(merchant), session.clientSecret));
  const element = paymentElement(page);
  const email = element.locator('input[name="email"]');
  const lit = element.locator('[data-cell][data-focus]');
  let holding = true;
  const held: Array<() => void> = [];
  await page.route('**/form/version/*/merchant/*/session.js', async (route) => {
    if (holding) await new Promise<void>((resolve) => held.push(resolve));
    await route.continue();
  });
  const started = async () => {
    await expect.poll(() => held.length, { message: "the gateway's card form script is held" }).toBeGreaterThan(0);
    await expect.poll(() => element.locator('body').evaluate(() => document.readyState), { message: "the element's own script has run" }).not.toBe('loading');
  };
  const release = () => {
    holding = false;
    held.splice(0).forEach((resume) => resume());
  };

  await page.goto(`${shop}/basket`, { waitUntil: 'commit' });
  await started();
  await expect(element.locator('.cells[data-loading]'), 'the card form is still loading').toBeAttached();
  await element.locator('#card-number').click();
  await email.click();
  await page.keyboard.type('abualbaqa.alrundi@example.com');
  release();
  await cardFormReady(page);
  await page.keyboard.type('.sa');
  await expect(email, 'the customer moved on to the email, so the card form arriving leaves the cursor there').toBeFocused();
  await expect(email, 'and every key lands in the email').toHaveValue('abualbaqa.alrundi@example.com.sa');
  await expect(lit, 'no card box takes the cursor').toHaveCount(0);

  holding = true;
  await page.reload({ waitUntil: 'commit' });
  await started();
  await expect(element.locator('.cells[data-loading]')).toBeAttached();
  await element.locator('#card-number').click();
  release();
  await cardFormReady(page);
  await expect(lit, 'the card number the customer clicked gets the cursor once the card form is ready').toHaveAttribute('data-focus', 'number');
  await page.keyboard.type(frictionlessCard.number);
  await expect(cardField(element, 'card-number')).toHaveValue(typedAs(frictionlessCard.number));
});

test('a merchant who asks the details on their own page turns the fields off and passes them to confirm', async ({ page, baseURL }) => {
  const merchant = await sandboxMerchant();
  await paymentMethodDomain(merchant, 'shop.example');
  const session = await api(CheckoutSessionService, merchant).createCheckoutSession({
    uiMode: CheckoutSession_UiMode.ELEMENTS,
    amount: '2.250',
    currencyCode: 'BHD',
    description: 'Order 4003',
    returnUrl: `${shop}/thanks?session={CHECKOUT_SESSION_ID}`,
    ttl: { seconds: 3600n },
    customerFields: { name: CustomerFields_Requirement.OFF, email: CustomerFields_Requirement.OFF },
  });
  await serveShop(page, shop, elementsPage(baseURL!, await publishableKey(merchant), session.clientSecret, `{ name: 'Saleh Al-Rundi', email: 'abualbaqa.alrundi@example.com', phone: '+966 50 123 4567' }`));

  await page.goto(`${shop}/basket`);
  await cardFormReady(page);
  const element = paymentElement(page);
  await expect(element.locator('input[name]'), 'with every field off the element is the card alone').toHaveCount(0);
  await fillCard(element, frictionlessCard);
  await expect(page.locator('#complete')).toHaveText('true');
  await page.locator('#pay').click();

  await expect(page).toHaveURL(`${shop}/thanks?session=${session.id}`, { timeout: 60000 });
  const paid = await checkoutStatus(merchant, session.id);
  const intent = await api(PaymentIntentService, merchant).getPaymentIntent({ paymentIntentId: paid.paymentIntent!.id });
  expect(intent.customerDetails?.name).toBe('Saleh Al-Rundi');
  expect(intent.customerDetails?.email).toBe('abualbaqa.alrundi@example.com');
  expect(intent.customerDetails?.phone, 'a phone the element does not show still goes through confirm').toBe('+966501234567');
});

test('confirm with a detail the element already asks for is a usage error, not a quiet choice between the two', async ({ page, baseURL }) => {
  const merchant = await sandboxMerchant();
  await paymentMethodDomain(merchant, 'shop.example');
  const session = await checkoutSession(merchant, '1.750', 'Order 4004', CheckoutSession_UiMode.ELEMENTS, `${shop}/thanks`);
  await serveShop(page, shop, elementsPage(baseURL!, await publishableKey(merchant), session.clientSecret, `{ email: 'abualbaqa.alrundi@example.com' }`));

  await page.goto(`${shop}/basket`);
  await cardFormReady(page);
  await fillCard(paymentElement(page), frictionlessCard);
  await page.locator('#pay').click();
  await expect(page.locator('#error')).toHaveText(/^FidraqUsageError:customer_field_in_element:confirm\(\) was given customerDetails\.email, but the payment element already asks the customer for it\./);
  expect((await checkoutStatus(merchant, session.id)).state, 'nothing was sent to the bank').toBe(CheckoutSession_State.OPEN);
});

test('a merchant embeds the checkout, 3-D Secure opens over their page and the customer lands on their return page', async ({ page, baseURL }, info) => {
  const merchant = await sandboxMerchant();
  await paymentMethodDomain(merchant, 'shop.example');
  const session = await checkoutSession(merchant, '6.000', 'Order 5001', CheckoutSession_UiMode.EMBEDDED_PAGE, `${shop}/thanks?session={CHECKOUT_SESSION_ID}`);
  const violations = await watchForPolicyViolations(page);
  await serveShop(page, shop, embeddedPage(baseURL!, await publishableKey(merchant), session.clientSecret));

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

test('the embedded checkout and the merchant page around it never move while the card form loads', async ({ page, baseURL }) => {
  test.setTimeout(240000);
  const merchant = await sandboxMerchant();
  await paymentMethodDomain(merchant, 'shop.example');
  const session = await checkoutSession(merchant, '6.000', 'Order 5002', CheckoutSession_UiMode.EMBEDDED_PAGE, `${shop}/thanks`);
  await serveShop(page, shop, embeddedPage(baseURL!, await publishableKey(merchant), session.clientSecret));
  await watchLayoutShift(page);
  const measured: string[] = [];
  for (const [device, width, height] of [['phone', 390, 844], ['desktop', 1440, 900]] as const) {
    for (const [lang, scheme] of [['en', 'light'], ['ar', 'dark']] as const) {
      await page.setViewportSize({ width, height });
      await page.emulateMedia({ colorScheme: scheme });
      await page.goto(`${shop}/checkout?lang=${lang}`);
      const embedded = page.frameLocator('#checkout iframe');
      await cardFormReady(embedded);
      await expect(embedded.locator('[data-pay]')).toBeEnabled();
      await expect(embedded.locator('.element-placeholder'), 'the card form took the placeholder\'s place').toHaveCount(0);
      const frame = page.locator('#checkout iframe');
      const inside = (await (await frame.elementHandle())!.contentFrame())!;
      await inside.evaluate(() => document.fonts.ready);
      const drawn = () => inside.evaluate(() => Math.ceil(document.documentElement.getBoundingClientRect().height));
      await expect.poll(async () => (await frame.evaluate((f: HTMLIFrameElement) => f.offsetHeight)) - (await drawn()), 'the merchant page gave the frame the height the checkout asked for').toBe(0);
      const framed = await layoutShift(inside);
      const around = await layoutShift(page);
      measured.push(`${device} ${lang} ${scheme}: embedded ${framed.toFixed(4)}, merchant page ${around.toFixed(4)}`);
      expect(framed, `the embedded checkout on a ${device} in ${lang} is drawn styled and at its final size from its first frame`).toBeLessThan(0.01);
      expect(around, `the merchant page on a ${device} in ${lang} barely moves when the frame takes the checkout's height`).toBeLessThan(0.01);
    }
  }
  console.log(`layout shift while the embedded card form loads\n${measured.join('\n')}`);
});

test('confirm before the element is ready answers instead of hanging, and the element comes back after unmount or destroy', async ({ page, baseURL }) => {
  const merchant = await sandboxMerchant();
  await paymentMethodDomain(merchant, 'shop.example');
  const session = await checkoutSession(merchant, '1.000', 'Order 4002', CheckoutSession_UiMode.ELEMENTS, `${shop}/thanks`);
  const key = await publishableKey(merchant);
  await serveShop(page, shop, `<!doctype html><meta charset="utf-8"><div id="payment"></div><p id="early"></p><button id="again">Again</button><button id="fresh">Fresh</button>
<script src="${sdk(baseURL!)}"></script>
<script>
(async () => {
  const checkout = await Fidraq(${JSON.stringify(key)}, { locale: 'en' }).initCheckout({ clientSecret: ${JSON.stringify(session.clientSecret)} })
  let element = checkout.createPaymentElement()
  element.mount('#payment')
  const result = await checkout.confirm()
  document.getElementById('early').textContent = result.type + ':' + (result.error?.code ?? '')
  document.getElementById('again').addEventListener('click', () => { element.unmount(); element.mount('#payment') })
  document.getElementById('fresh').addEventListener('click', () => { element.destroy(); element = checkout.createPaymentElement(); element.mount('#payment') })
})()
</script>`);

  await page.goto(`${shop}/early`);
  await expect(page.locator('#early'), 'the queued confirm runs once the element is ready and finds the details it asks for empty').toHaveText('error:customer_invalid', { timeout: 40000 });
  await page.locator('#again').click();
  await expect(page.locator('#payment iframe')).toHaveCount(1);
  await cardFormReady(page);
  await page.locator('#fresh').click();
  await expect(page.locator('#payment iframe')).toHaveCount(1);
  await cardFormReady(page);
  expect((await checkoutStatus(merchant, session.id)).state).toBe(CheckoutSession_State.OPEN);
});

test('a live publishable key cannot open a test session, in elements or embedded, and the test key pays', async ({ page, baseURL }) => {
  const merchant = await sandboxMerchant();
  await paymentMethodDomain(merchant, 'shop.example');
  const [testKey, liveKey] = await Promise.all([publishableKey(merchant), publishableKey(merchant, KeyEnvironment.LIVE)]);
  expect(testKey).toMatch(/^pk_test_[0-9A-Za-z]{28}$/);
  expect(liveKey).toMatch(/^pk_live_[0-9A-Za-z]{28}$/);
  const wrongMode = 'The publishable key is in one mode and the checkout session is in the other. Use the test key (pk_test_) with test sessions and the live key (pk_live_) with live sessions.';
  const session = await checkoutSession(merchant, '3.250', 'Order 6101', CheckoutSession_UiMode.ELEMENTS, `${shop}/thanks?session={CHECKOUT_SESSION_ID}`);
  const warnings: string[] = [];
  page.on('console', (m) => {
    if (m.type() === 'warning' && m.text().startsWith('Fidraq')) warnings.push(m.text());
  });

  await serveShop(page, shop, `<!doctype html><meta charset="utf-8"><div id="payment"></div><p id="loaderror"></p><p id="confirm"></p>
<script src="${sdk(baseURL!)}"></script>
<script>
(async () => {
  const checkout = await Fidraq(${JSON.stringify(liveKey)}, { locale: 'en' }).initCheckout({ clientSecret: ${JSON.stringify(session.clientSecret)} })
  const element = checkout.createPaymentElement()
  element.on('loaderror', async (e) => {
    document.getElementById('loaderror').textContent = e.error.code + ': ' + e.error.message
    const result = await checkout.confirm()
    document.getElementById('confirm').textContent = result.type + ':' + (result.error?.code ?? '')
  })
  element.mount('#payment')
})()
</script>`);
  await page.goto(`${shop}/basket`);
  await expect(page.locator('#loaderror'), 'the merchant hears which mistake it is on the first load').toHaveText(`publishable_key_wrong_mode: ${wrongMode}`, { timeout: 30000 });
  await expect(page.locator('#confirm'), 'confirm answers with the same error instead of hanging').toHaveText('error:publishable_key_wrong_mode');
  await expect.poll(() => warnings, 'and the developer reads it in the console').toContain(`Fidraq (publishable_key_wrong_mode): ${wrongMode}`);
  await expect(page.frameLocator('#payment iframe').locator('body')).toBeHidden();

  const embeddedSession = await checkoutSession(merchant, '3.250', 'Order 6102', CheckoutSession_UiMode.EMBEDDED_PAGE, `${shop}/thanks?session={CHECKOUT_SESSION_ID}`);
  warnings.length = 0;
  await page.unroute(`${shop}/**`);
  await serveShop(page, shop, embeddedPage(baseURL!, liveKey, embeddedSession.clientSecret));
  await page.goto(`${shop}/checkout`);
  const embedded = page.frameLocator('#checkout iframe');
  await expect(embedded.locator('[data-banner]'), 'the embedded page says it inside its frame').toHaveText(wrongMode, { timeout: 30000 });
  await expect.poll(() => warnings, 'and fidraq.js on the merchant page writes it to the console').toContain(`Fidraq (publishable_key_wrong_mode): ${wrongMode}`);

  await page.unroute(`${shop}/**`);
  await serveShop(page, shop, `<!doctype html><meta charset="utf-8"><p id="thrown"></p><script src="${sdk(baseURL!)}"></script>
<script>
const tried = []
for (const key of [undefined, { locale: 'en' }, 'pk_staging_abc', ${JSON.stringify(session.id)}, 'sk_test_abc', ${JSON.stringify(testKey + ' ')}, ${JSON.stringify(testKey + '\u200f')}]) {
  try { Fidraq(key); tried.push('ok') } catch (e) { tried.push(e.name + ':' + e.code) }
}
document.getElementById('thrown').textContent = tried.join(' ')
</script>`);
  await page.goto(`${shop}/keyless`);
  await expect(page.locator('#thrown'), 'a missing or malformed key is a usage error before anything loads').toHaveText(Array(7).fill('FidraqUsageError:invalid_publishable_key').join(' '));

  await page.unroute(`${shop}/**`);
  await serveShop(page, shop, elementsPage(baseURL!, testKey, session.clientSecret));
  await page.goto(`${shop}/basket`);
  await cardFormReady(page);
  await expect(page.locator('#status')).toHaveText('open');
  const element = paymentElement(page);
  await fillDetails(page);
  await fillCard(element, frictionlessCard);
  await page.locator('#pay').click();
  await expect(page).toHaveURL(`${shop}/thanks?session=${session.id}`, { timeout: 60000 });
  expect((await checkoutStatus(merchant, session.id)).state).toBe(CheckoutSession_State.COMPLETE);
});

test('a site the merchant never added cannot show their checkout, even with the client secret', async ({ page, baseURL }) => {
  const merchant = await sandboxMerchant();
  await paymentMethodDomain(merchant, 'shop.example');
  const session = await checkoutSession(merchant, '1.000', 'Order 6001', CheckoutSession_UiMode.ELEMENTS, `${shop}/thanks`);
  const refusals: string[] = [];
  page.on('console', (m) => {
    if (m.text().includes('frame-ancestors')) refusals.push(m.text());
  });
  await serveShop(page, stranger, elementsPage(baseURL!, await publishableKey(merchant), session.clientSecret));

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

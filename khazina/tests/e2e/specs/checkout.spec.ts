import { chromium, devices, type Page } from '@playwright/test';
import { CheckoutSession_State, PaymentIntent_State, CheckoutSession_UiMode } from '@fidraq/proto/fidraq/payments/v1/types_pb';
import { Notifications_State } from '@fidraq/proto/fidraq/dashboard/gateway/v1/gateway_pb';
import { test, expect } from '../fixtures/test';
import { tunnelHeaders } from '../fixtures/edge';
import {
  attemptCount,
  cardField,
  cardFormReady,
  challengeCard,
  challengeWindow,
  checkoutSession,
  checkoutStatus,
  declinedCard,
  expectPaid,
  failChallenge,
  fillCard,
  fillDetails,
  frictionlessCard,
  gatewayUpdates,
  layoutShift,
  looksFocused,
  linkSessions,
  passChallenge,
  paymentElement,
  paymentLink,
  sandboxMerchant,
  turnOffLink,
  watchForPolicyViolations,
  watchLayoutShift,
} from '../fixtures/fidraq';

test('a customer pays a checkout with a 3-D Secure card through the MPGS sandbox', async ({ page }, info) => {
  test.setTimeout(420000);
  const merchant = await sandboxMerchant();
  const session = await checkoutSession(merchant, '1.250', 'Order 1001');
  const violations = await watchForPolicyViolations(page);

  await page.goto(session.url);
  await expect(page.locator('[data-screen="pay"]')).toBeVisible();
  await expect(page.getByText('Order 1001')).toBeVisible();
  await cardFormReady(page);
  await page.screenshot({ path: info.outputPath('checkout-en.png'), fullPage: true });

  await fillDetails(page);

  await fillCard(paymentElement(page), challengeCard);
  const deviceChecks: { at: number; data: string | null }[] = [];
  page.on('request', (req) => {
    if (req.method() === 'POST' && req.frame().name().startsWith('fidraq-device-')) {
      deviceChecks.push({ at: Date.now(), data: new URLSearchParams(req.postData() ?? '').get('threeDSMethodData') });
    }
  });
  const pressed = Date.now();
  await page.locator('[data-pay]').click();

  await expect(page.getByRole('dialog')).toBeVisible({ timeout: 60000 });
  const bankShown = Date.now();
  expect(deviceChecks.length, 'the card issuer looked at the browser before the bank page').toBeGreaterThanOrEqual(1);
  expect(deviceChecks[0].data, 'the device check carries the data MPGS gave').toBeTruthy();
  await expect(paymentElement(page).locator('iframe.device-check'), 'the hidden frame is gone once the check is over').toHaveCount(0);
  info.annotations.push({ type: 'pay-to-bank-page-ms', description: String(bankShown - pressed) });
  await expect(challengeWindow(page).locator('#acssubmit')).toBeVisible({ timeout: 60000 });
  await page.screenshot({ path: info.outputPath('challenge-en.png') });
  await passChallenge(page);
  await expect(page.getByRole('dialog')).toBeHidden({ timeout: 60000 });

  await expectPaid(page);
  await page.screenshot({ path: info.outputPath('paid-en.png'), fullPage: true });
  const paid = await checkoutStatus(merchant, session.id);
  expect(paid.state).toBe(CheckoutSession_State.COMPLETE);
  expect(paid.paymentIntent?.state).toBe(PaymentIntent_State.SUCCEEDED);
  const paidAt = Date.now();
  await expect.poll(() => gatewayUpdates(merchant), { message: 'MPGS sends its payment updates to the public API address', timeout: 240000, intervals: [2000] }).toBe(Notifications_State.RECEIVING);
  info.annotations.push({ type: 'mpgs-update-delay', description: `${Math.round((Date.now() - paidAt) / 1000)}s after the payment page showed paid` });

  await page.reload();
  await expect(page.locator('[data-screen="paid"]')).toBeVisible();
  expect(violations).toEqual([]);
});

test('a customer opens a payment link in Arabic and gets its card form on that same page, which a reload keeps', async ({ page }, info) => {
  const merchant = await sandboxMerchant();
  const link = await paymentLink(merchant, '5.000', 'اشتراك النادي الشهري');
  const violations = await watchForPolicyViolations(page);
  const loads: string[] = [];
  page.on('request', (request) => {
    if (request.isNavigationRequest() && request.frame() === page.mainFrame()) loads.push(request.url());
  });

  await page.goto(`${link.url}?lang=ar`);
  await expect(page.locator('html')).toHaveAttribute('dir', 'rtl');
  await expect(page.getByText('اشتراك النادي الشهري')).toBeVisible();
  await expect(page.locator('[data-pay-label]')).toHaveText('ادفع \u20685.000 د.ب.\u200f\u2069');

  await expect(page, 'once the page opens its checkout, the address is that checkout, in the same language').toHaveURL(/\/c\/cs_[^?]+\?lang=ar$/);
  const sessionId = new URL(page.url()).pathname.split('/')[2];
  await cardFormReady(page);
  await expect(page.locator('[data-pay]'), 'Pay is ready with the card form').toBeEnabled();
  expect(loads, 'the browser loaded one page; the checkout came to it').toEqual([`${link.url}?lang=ar`]);
  expect(await linkSessions(merchant, link.id), 'one visit, one checkout').toEqual([sessionId]);
  await expect(paymentElement(page).getByLabel('البريد الإلكتروني'), "the link's details are asked inside the payment element").toBeVisible();
  await expect(paymentElement(page).getByLabel('الاسم على البطاقة')).toBeVisible();
  await expect(paymentElement(page).locator('html')).toHaveAttribute('dir', 'rtl');
  await page.screenshot({ path: info.outputPath('link-ar.png'), fullPage: true });
  await expect(page.locator('footer a.language'), 'switching the language stays on this checkout').toHaveAttribute('href', `/c/${sessionId}?lang=en`);

  await page.reload();
  await expect(page).toHaveURL(new RegExp(`/c/${sessionId}\\?lang=ar$`));
  await cardFormReady(page);
  expect(await linkSessions(merchant, link.id), 'a reload stays on the same checkout').toEqual([sessionId]);
  expect(violations).toEqual([]);
});

test('the first screen of a link and of a checkout never moves while the card form loads', async ({ page }) => {
  test.setTimeout(240000);
  const merchant = await sandboxMerchant();
  const link = await paymentLink(merchant, '6.000', 'Order 1013');
  const session = await checkoutSession(merchant, '6.000', 'Order 1014');
  await watchLayoutShift(page);
  const measured: string[] = [];
  for (const [name, url] of [['link', link.url], ['checkout', session.url]]) {
    for (const [device, width, height] of [['phone', 390, 844], ['desktop', 1440, 900]] as const) {
      for (const [lang, scheme] of [['en', 'light'], ['ar', 'dark']] as const) {
        await page.setViewportSize({ width, height });
        await page.emulateMedia({ colorScheme: scheme });
        await page.goto(`${url}?lang=${lang}`);
        await cardFormReady(page);
        await expect(page.locator('[data-pay]')).toBeEnabled();
        await expect(page.locator('.element-placeholder'), 'the card form took the placeholder\'s place').toHaveCount(0);
        const shift = await layoutShift(page);
        measured.push(`${name} ${device} ${lang} ${scheme}: ${shift.toFixed(4)}`);
        expect(shift, `${name} on a ${device} in ${lang}: the page is drawn at its final size before the card form arrives`).toBeLessThan(0.01);
      }
    }
  }
  console.log(`layout shift while the card form loads\n${measured.join('\n')}`);
});

test.describe('on a phone', () => {
  const { defaultBrowserType: _, ...phone } = devices['iPhone 15 Pro'];
  test.use(phone);

  test('only the card box with the cursor looks focused, and none once the cursor leaves the card', async ({ page }) => {
    const merchant = await sandboxMerchant();
    const session = await checkoutSession(merchant, '2.000', 'Order 1015');
    const focused = paymentElement(page).locator(looksFocused);

    await page.goto(session.url);
    await cardFormReady(page);
    await fillDetails(page);
    await fillCard(paymentElement(page), frictionlessCard);
    await expect(focused, 'the security code has the cursor, and only it looks focused').toHaveCount(1);
    await expect(focused).toHaveClass(/\bcvc\b/);
    await page.locator('[data-pay]').focus();

    await expect(focused, 'with the cursor on Pay, no card box looks focused').toHaveCount(0);
  });

  test('only the box with the cursor looks focused as it moves between the card and the name on card', async ({ page }) => {
    await cursorMovesBetweenCardAndName(page, 'Order 1016');
  });
});

test('on a laptop, only the box with the cursor looks focused as it moves between the card and the name on card', async ({ page }) => {
  await cursorMovesBetweenCardAndName(page, 'Order 1017');
});

async function cursorMovesBetweenCardAndName(page: Page, description: string) {
  const merchant = await sandboxMerchant();
  const session = await checkoutSession(merchant, '2.000', description);
  const element = paymentElement(page);
  const name = element.locator('input[name="name"]');
  const onlyLooksFocused = async (box: string, why: string) => {
    await expect(element.locator(looksFocused), why).toHaveCount(1);
    await expect(element.locator(`${looksFocused}:has(${box})`), why).toHaveCount(1);
  };
  const lit = element.locator('[data-cell][data-focus]');

  await page.goto(session.url);
  await cardFormReady(page);
  await cardField(element, 'card-number').click();
  await page.keyboard.type(frictionlessCard.number, { delay: 20 });
  await expect(lit, 'a full card number moves on to the expiry').toHaveAttribute('data-focus', 'expiryMonth', { timeout: 20000 });
  await expect(cardField(element, 'expiry-month'), 'the caret is inside the box before the next key').toBeFocused();
  await page.keyboard.type(frictionlessCard.month, { delay: 20 });
  await expect(lit).toHaveAttribute('data-focus', 'expiryYear');
  await expect(cardField(element, 'expiry-year'), 'the caret is inside the box before the next key').toBeFocused();
  await page.keyboard.type(frictionlessCard.year, { delay: 20 });
  await expect(lit).toHaveAttribute('data-focus', 'securityCode');
  await expect(cardField(element, 'security-code'), 'the caret is inside the box before the next key').toBeFocused();
  await page.keyboard.type(frictionlessCard.cvc, { delay: 20 });
  await expect(cardField(element, 'security-code')).toHaveValue(frictionlessCard.cvc);
  await onlyLooksFocused('iframe[id="#security-code"]', 'the security code has the cursor, and only it looks focused');

  await page.keyboard.press('Tab');
  await expect(name, 'Tab leaves the security code for the name on card').toBeFocused();
  await expect(lit, 'no card box looks focused once Tab moves the cursor to the name').toHaveCount(0);
  await onlyLooksFocused('input[name="name"]', 'only the name box looks focused');

  await name.press('Backspace');
  await expect(lit, 'Backspace in the empty name goes back into the security code').toHaveAttribute('data-focus', 'securityCode');
  await onlyLooksFocused('iframe[id="#security-code"]', 'the name box no longer looks focused');

  await name.click();
  await expect(name, 'a click moves the cursor to the name on card').toBeFocused();
  await expect(lit, 'no card box looks focused once a click moves the cursor to the name').toHaveCount(0);
  await onlyLooksFocused('input[name="name"]', 'only the name box looks focused');

  await cardField(element, 'card-number').click();
  await expect(lit, 'a click back into the card number lights only the number').toHaveAttribute('data-focus', 'number');
  await onlyLooksFocused('iframe[id="#card-number"]', 'the name box no longer looks focused');
}

test('a link turned off while its page was loading says so on the page and opens nothing', async ({ page }) => {
  const merchant = await sandboxMerchant();
  const link = await paymentLink(merchant, '4.000', 'Order 1012');
  let release = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  await page.route(`${link.url}`, async (route) => {
    if (route.request().method() === 'POST') await held;
    await route.fallback();
  });

  await page.goto(link.url);
  await expect(page.getByText('Order 1012')).toBeVisible();
  await turnOffLink(merchant, link.id);
  release();

  await expect(page.locator('[data-banner]'), "the server's own words for a link that was turned off").toHaveText('This payment link is not active.');
  await expect(page.locator('[data-pay]'), 'nothing to pay with, so Pay stays off').toBeDisabled();
  expect(new URL(page.url()).pathname).toBe(new URL(link.url).pathname);
  await expect(paymentElement(page).locator('body')).toHaveCount(0);
  expect(await linkSessions(merchant, link.id)).toEqual([]);
});

test('a chat app fetching a payment link for its preview opens no checkout', async () => {
  const merchant = await sandboxMerchant();
  const link = await paymentLink(merchant, '3.000', 'Najdi dates, 1 kg');

  const preview = await fetch(link.url, { headers: { ...tunnelHeaders(), 'User-Agent': 'WhatsApp/2.24.1 A' } });

  expect(preview.status).toBe(200);
  const body = await preview.text();
  expect(body, 'the preview still gets the title and picture').toContain('<meta property="og:title"');
  expect(body).toContain('<meta property="og:image"');
  expect(await linkSessions(merchant, link.id), 'fetching the page runs no script, so nothing opens').toEqual([]);
});

test("the checkout footer links the operator's own terms and privacy pages, in the page's language", async ({ page, request }) => {
  const merchant = await sandboxMerchant();
  const session = await checkoutSession(merchant, '1.000', 'Order 1010');

  for (const [lang, terms, privacy, prefix] of [['en', 'Terms', 'Privacy', ''], ['ar', 'الشروط', 'الخصوصية', '/ar']]) {
    await page.goto(`${session.url}?lang=${lang}`);
    const footer = page.locator('footer');
    await expect(footer.getByRole('link', { name: terms }), `the ${lang} page links the ${lang} terms`).toHaveAttribute('href', `https://shop.example${prefix}/legal/terms/`);
    await expect(footer.getByRole('link', { name: privacy })).toHaveAttribute('href', `https://shop.example${prefix}/legal/privacy/`);
    await expect(footer.locator('a[href*="fidraq.com"]'), "a self-hosted checkout never shows Fidraq's own terms").toHaveCount(0);
  }

  const link = await paymentLink(merchant, '2.000', 'Order 1011');
  for (const url of [link.url, new URL('/c/cs_0000000000000000000000', session.url).href]) {
    await page.goto(url);
    await expect(page.locator('footer a.legal'), url).toHaveCount(2);
    await expect(page.locator('footer').getByRole('link', { name: 'Terms' })).toHaveAttribute('href', 'https://shop.example/legal/terms/');
  }

  const config = await request.get(`${process.env.KHAZINA_TEST_DASHBOARD_URL}/config.js`, { headers: tunnelHeaders() });
  expect(await config.text(), 'the dashboard gets the same links for its sign-in page').toContain('terms: { en: "https://shop.example/legal/terms/", ar: "https://shop.example/ar/legal/terms/" }, privacy: { en: "https://shop.example/legal/privacy/", ar: "https://shop.example/ar/legal/privacy/" }');
});

test('a declined card says why and lets the customer try again', async ({ page }) => {
  const merchant = await sandboxMerchant();
  const session = await checkoutSession(merchant, '2.000', 'Order 1002');
  const violations = await watchForPolicyViolations(page);

  await page.goto(session.url);
  await cardFormReady(page);
  await fillDetails(page);
  await fillCard(paymentElement(page), declinedCard);
  await page.locator('[data-pay]').click();

  await expect(page.locator('[data-screen="failed"]')).toBeVisible({ timeout: 60000 });
  await expect(page.locator('[data-failure]')).not.toBeEmpty();
  await page.locator('[data-screen="failed"] [data-retry]').click();
  await expect(page.locator('[data-screen="pay"]')).toBeVisible();
  await expect(page.locator('[data-pay]')).toBeEnabled();
  const open = await checkoutStatus(merchant, session.id);
  expect(open.state).toBe(CheckoutSession_State.OPEN);

  await page.locator('[data-pay]').click();
  await expect(page.locator('[data-screen="failed"]'), 'the card still on the page goes to the bank again, security code included').toBeVisible({ timeout: 60000 });
  expect(await attemptCount(merchant, session.id)).toBe(2);
  expect(violations).toEqual([]);
});

test('a customer who fails the bank check is told so and can pay on a second try', async ({ page }) => {
  const merchant = await sandboxMerchant();
  const session = await checkoutSession(merchant, '2.500', 'Order 1005');
  const violations = await watchForPolicyViolations(page);

  await page.goto(session.url);
  await cardFormReady(page);
  await fillDetails(page);
  await fillCard(paymentElement(page), challengeCard);
  await page.locator('[data-pay]').click();
  await failChallenge(page);

  await expect(page.locator('[data-screen="failed"]')).toBeVisible({ timeout: 60000 });
  await expect(page.locator('[data-failure]')).not.toBeEmpty();
  expect((await checkoutStatus(merchant, session.id)).state, 'a failed bank check leaves the checkout open').toBe(CheckoutSession_State.OPEN);

  await page.locator('[data-screen="failed"] [data-retry]').click();
  await expect(page.locator('[data-pay]')).toBeEnabled();
  await page.locator('[data-pay]').click();
  await passChallenge(page);
  await expectPaid(page);
  expect((await checkoutStatus(merchant, session.id)).state).toBe(CheckoutSession_State.COMPLETE);
  expect(violations).toEqual([]);
});

test('a second tab sees the payment in progress and takes over after the first cancels', async ({ context }) => {
  const merchant = await sandboxMerchant();
  const session = await checkoutSession(merchant, '3.000', 'Order 1003');
  const first = await context.newPage();
  const second = await context.newPage();
  const firstViolations = await watchForPolicyViolations(first);
  const secondViolations = await watchForPolicyViolations(second);

  await first.goto(session.url);
  await cardFormReady(first);
  await fillDetails(first);
  await fillCard(paymentElement(first), challengeCard);
  await first.locator('[data-pay]').click();
  await expect(challengeWindow(first).locator('#acssubmit')).toBeVisible({ timeout: 60000 });

  await second.goto(session.url);
  await expect(second.locator('[data-screen="in_progress"]')).toBeVisible({ timeout: 30000 });
  await expect(paymentElement(second).locator('body[data-card-ready]')).toBeAttached({ timeout: 30000 });
  await expect(second.locator('[data-screen="in_progress"]'), 'the card form finishing behind the notice does not pull the second tab back to paying').toBeVisible();

  await first.getByRole('dialog').getByRole('button').click();
  await expect(first.getByRole('dialog')).toBeHidden();
  await expect(first.locator('[data-screen="pay"]')).toBeVisible({ timeout: 30000 });
  await expect(first.locator('[data-banner]')).toBeVisible();
  await expect(second.locator('[data-screen="pay"]')).toBeVisible({ timeout: 30000 });
  await expect(second.locator('[data-payment-element]'), 'the card form comes back with the pay screen').toBeVisible();
  await cardFormReady(second);
  expect([...firstViolations, ...secondViolations]).toEqual([]);
});

test('the card form fits a phone screen in both languages, load after load', async ({ page }, info) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const merchant = await sandboxMerchant();
  const session = await checkoutSession(merchant, '12.500', 'Order 2001');
  const join = session.url.includes('?') ? '&' : '?';

  for (const lang of ['en', 'ar', 'en', 'ar']) {
    await page.goto(`${session.url}${join}lang=${lang}`);
    await cardFormReady(page);
    const element = paymentElement(page);
    const width = await element.locator('[data-cell="number"]').evaluate((cell) => cell.getBoundingClientRect().width);
    expect(width).toBeLessThanOrEqual(390);
    const month = await element.locator('iframe[id="#expiry-month"]').evaluate((f) => f.getBoundingClientRect().width);
    expect(month, 'MM has room for two digits').toBeGreaterThanOrEqual(32);
    await page.screenshot({ path: info.outputPath(`phone-${lang}.png`), fullPage: true });
  }
});

test('the card fields light up, move on by themselves and say what is wrong', async ({ page }) => {
  const merchant = await sandboxMerchant();
  const session = await checkoutSession(merchant, '1.000', 'Order 3001');
  await page.goto(session.url);
  await cardFormReady(page);
  const element = paymentElement(page);

  const numberCell = element.locator('[data-cell="number"]');
  const number = cardField(element, 'card-number');
  await number.click();
  await expect(numberCell).toHaveAttribute('data-focus', 'number');
  await number.pressSequentially('4111 1111 1111 1112', { delay: 20 });

  const month = cardField(element, 'expiry-month');
  await month.click();
  await expect(numberCell).not.toHaveAttribute('data-focus');
  await expect(numberCell, "the gateway's own server decides whether the number is real, and its sandbox can take a while").toHaveAttribute('data-invalid', '', { timeout: 20000 });
  await expect(numberCell.locator('.error-mark'), 'a red mark takes the place of the card logos').toBeVisible();
  await expect(numberCell.locator('.brands')).toBeHidden();
  await expect(element.locator('[data-error-for="number"]')).toBeVisible();
  const digits = await element.locator('#card-number').evaluate((input) => (input as HTMLElement).style.color);
  expect(digits, 'the digits themselves turn red').not.toBe('');

  await month.pressSequentially('1', { delay: 20 });
  await expect(element.locator('[data-cell~="expiryMonth"]')).toHaveAttribute('data-focus', 'expiryMonth');
  await month.pressSequentially('2', { delay: 20 });
  await expect(element.locator('[data-cell~="expiryYear"]')).toHaveAttribute('data-focus', 'expiryYear', { timeout: 5000 });
  await expect(cardField(element, 'expiry-year'), 'the caret is inside the box before the next key').toBeFocused();
  await page.keyboard.type('39', { delay: 20 });
  const code = element.locator('[data-cell~="securityCode"]');
  await expect(code, 'a full date moves on to the security code').toHaveAttribute('data-focus', 'securityCode', { timeout: 5000 });
  await expect(cardField(element, 'security-code'), 'the caret is inside the box before the next key').toBeFocused();
  await page.keyboard.type('123', { delay: 20 });
  await expect(code, 'the cursor stays in the security code: the gateway cannot say when it is complete').toHaveAttribute('data-focus', 'securityCode');
  await expect(element.locator('input[name="name"]')).toHaveValue('');
});

test("the cursor stays in the security code when the gateway's own focus check runs just as the date is completed", async ({ page }) => {
  await page.addInitScript(() => {
    if (!location.pathname.endsWith('/element')) return;
    const checks: Array<() => void> = [];
    const every = window.setInterval.bind(window);
    const held = window as unknown as { holdFocusChecks: boolean; runFocusChecks: () => void };
    held.holdFocusChecks = false;
    held.runFocusChecks = () => checks.forEach((check) => check());
    window.setInterval = ((run: () => void, ms?: number) => {
      if (!String(run).includes('send("focus")')) return every(run, ms);
      checks.push(run);
      return every(() => {
        if (!held.holdFocusChecks) run();
      }, ms);
    }) as typeof window.setInterval;
  });
  const merchant = await sandboxMerchant();
  const session = await checkoutSession(merchant, '1.000', 'Order 3011');
  await page.goto(session.url);
  await cardFormReady(page);
  const element = paymentElement(page);
  const watched = await element.locator('body').evaluate(() => {
    const held = window as unknown as { holdFocusChecks: boolean; runFocusChecks: () => void; PaymentSession: { setFocus: (field: string) => void } };
    const gateway = held.PaymentSession;
    const setFocus = gateway.setFocus;
    gateway.setFocus = (field) => {
      setFocus.call(gateway, field);
      if (held.holdFocusChecks && field === 'card.securityCode') held.runFocusChecks();
    };
    return gateway.setFocus !== setFocus;
  });
  expect(watched, "the test runs the gateway's focus check right after the page asks for the security code").toBe(true);

  const month = cardField(element, 'expiry-month');
  await month.click();
  await month.pressSequentially('1', { delay: 20 });
  await expect(element.locator('[data-cell~="expiryMonth"]')).toHaveAttribute('data-focus', 'expiryMonth');
  await element.locator('body').evaluate(() => {
    (window as unknown as { holdFocusChecks: boolean }).holdFocusChecks = true;
  });
  await month.pressSequentially('2', { delay: 20 });
  await expect(element.locator('[data-cell~="expiryYear"]')).toHaveAttribute('data-focus', 'expiryYear', { timeout: 5000 });
  await expect(cardField(element, 'expiry-year'), 'the caret is inside the box before the next key').toBeFocused();
  await page.keyboard.type('39', { delay: 20 });
  const code = element.locator('[data-cell~="securityCode"]');
  await expect(code).toHaveAttribute('data-focus', 'securityCode', { timeout: 5000 });
  await expect(cardField(element, 'security-code'), 'the caret is inside the box before the next key').toBeFocused();
  await page.keyboard.type('123', { delay: 20 });
  await expect(cardField(element, 'security-code'), 'the code lands in its own box, not over the year').toHaveValue('123');
  await expect(cardField(element, 'expiry-year')).toHaveValue('39');
  await expect(code).toHaveAttribute('data-focus', 'securityCode');
});

test('Escape closes the bank window and cancels the attempt, so the customer can pay again', async ({ page }) => {
  const merchant = await sandboxMerchant();
  const session = await checkoutSession(merchant, '1.500', 'Order 3002');
  await page.goto(session.url);
  await cardFormReady(page);
  await fillDetails(page);
  await fillCard(paymentElement(page), challengeCard);
  await page.locator('[data-pay]').click();
  await expect(challengeWindow(page).locator('#acssubmit')).toBeVisible({ timeout: 60000 });

  await page.keyboard.press('Escape');

  await expect(page.getByRole('dialog')).toBeHidden();
  await expect(page.locator('[data-screen="pay"]')).toBeVisible({ timeout: 30000 });
  await expect(page.locator('[data-pay]')).toBeEnabled({ timeout: 30000 });
  expect((await checkoutStatus(merchant, session.id)).state).toBe(CheckoutSession_State.OPEN);

  await page.locator('[data-pay]').click();
  await passChallenge(page);
  await expectPaid(page);
  expect((await checkoutStatus(merchant, session.id)).state).toBe(CheckoutSession_State.COMPLETE);
});

test('a correct card typed fast never flashes red while the bank checks the number, and it pays', async ({ page }) => {
  const merchant = await sandboxMerchant();
  const session = await checkoutSession(merchant, '1.250', 'Order 3003');
  await page.goto(session.url);
  await cardFormReady(page);
  const element = paymentElement(page);
  await element.locator('[data-cell~="number"]').evaluate((cell) => {
    const top = window.parent as unknown as { sawRed: boolean };
    top.sawRed = false;
    new MutationObserver(() => {
      if (cell.hasAttribute('data-invalid')) top.sawRed = true;
    }).observe(cell, { attributes: true, attributeFilter: ['data-invalid'] });
  });
  await fillDetails(page);

  for (const [id, value] of [['card-number', frictionlessCard.number], ['expiry-month', frictionlessCard.month], ['expiry-year', frictionlessCard.year], ['security-code', frictionlessCard.cvc]]) {
    const input = cardField(element, id);
    await input.click();
    await input.pressSequentially(value, { delay: 10 });
  }
  await page.locator('[data-pay]').click();
  await expectPaid(page);

  expect(await page.evaluate(() => (window as unknown as { sawRed: boolean }).sawRed), 'the number never turned red on its way to a successful payment').toBe(false);
});

test('after paying on the hosted page the customer lands back on the shop with the session id', async ({ page }) => {
  const merchant = await sandboxMerchant();
  const session = await checkoutSession(merchant, '1.250', 'Order 4004', CheckoutSession_UiMode.HOSTED_PAGE, 'https://shop.example/orders/{CHECKOUT_SESSION_ID}');
  const landing = `https://shop.example/orders/${session.id}`;
  await page.route('https://shop.example/**', (route) => route.fulfill({ contentType: 'text/html', body: '<!doctype html><title>Order 4004</title><p>Thank you</p>' }));

  await page.goto(session.url);
  await expect(page.getByRole('link', { name: /^Back to .?Sandbox Merchant.?$/ })).toHaveAttribute('href', landing);
  await cardFormReady(page);
  await fillDetails(page);
  await fillCard(paymentElement(page), frictionlessCard);
  await page.locator('[data-pay]').click();

  await page.waitForURL(landing, { timeout: 60000 });
  await expect(page.getByText('Thank you')).toBeVisible();
  const paid = await checkoutStatus(merchant, session.id);
  expect(paid.paymentIntent?.state, 'the shop checks the session with its key before trusting the visit').toBe(PaymentIntent_State.SUCCEEDED);

  await page.goBack();
  await expect(page, 'Back leaves the shop instead of bouncing through the checkout again').not.toHaveURL(landing);
  await expect(page).not.toHaveURL(session.url);

  await page.goto(session.url);
  await expect(page.locator('[data-screen="paid"]')).toBeVisible();
  await page.waitForTimeout(3000);
  await expect(page, 'a paid checkout opened later stays put and offers the way back').toHaveURL(session.url);
  await expect(page.getByRole('link', { name: /^Back to .?Sandbox Merchant.?$/ })).toHaveAttribute('href', landing);
});

test('the details boxes speak up only on leave or pay, and the card moves on by itself', async ({ page }) => {
  const merchant = await sandboxMerchant();
  const session = await checkoutSession(merchant, '1.500', 'Order 1010');
  await page.goto(session.url);
  await cardFormReady(page);
  const element = paymentElement(page);
  const email = element.locator('input[name="email"]');
  const emailError = element.locator('[data-error-for="email"]');
  const name = element.locator('input[name="name"]');

  await email.pressSequentially('abualbaqa.alrundi@example', { delay: 40 });
  await expect(emailError, 'nothing while the customer is still typing').toBeHidden();
  await name.focus();
  await expect(emailError).toHaveText('Check the email, like abualbaqa.alrundi@example.com.');
  await email.press('End');
  await email.pressSequentially('.com', { delay: 40 });
  await expect(emailError, 'gone the moment it is right').toBeHidden();

  await email.fill('');
  await page.locator('[data-pay]').click({ force: true });
  await expect(emailError).toHaveText('Enter your email.');
  await expect(element.locator('[data-error-for="name"]')).toHaveText('Enter the name on the card.');
  await expect(email).toBeFocused();

  await cardField(element, 'card-number').pressSequentially(frictionlessCard.number, { delay: 80 });
  await expect(element.locator('[data-cell~="expiryMonth"][data-focus="expiryMonth"]'), 'a full card number moves on to the expiry').toBeAttached();

  await name.focus();
  await name.press('Backspace');
  await expect(element.locator('[data-cell~="securityCode"][data-focus="securityCode"]'), 'Backspace in the empty name goes back into the card').toBeAttached();
  expect((await checkoutStatus(merchant, session.id)).state).toBe(CheckoutSession_State.OPEN);
});

test('Pay without the security code asks for it at the field in both languages and starts no payment', async ({ page }) => {
  const merchant = await sandboxMerchant();
  const session = await checkoutSession(merchant, '1.250', 'Order 1030');
  const join = session.url.includes('?') ? '&' : '?';
  const started: string[] = [];
  page.on('request', (req) => {
    if (req.url().endsWith('/CreateAttempt')) started.push(req.url());
  });
  const element = paymentElement(page);
  const error = element.locator('[data-error-for="cvc"]');

  for (const [lang, message] of [['ar', 'أدخل رمز الأمان المكوّن من 3 أو 4 أرقام على بطاقتك.'], ['en', 'Enter the 3 or 4 digit security code from your card.']]) {
    await page.goto(`${session.url}${join}lang=${lang}`);
    await cardFormReady(page);
    await fillDetails(page);
    await fillCard(element, { ...frictionlessCard, cvc: '' });
    await page.locator('[data-pay]').click();

    await expect(error, `the ${lang} page says what is missing under the card`).toHaveText(message);
    await expect(element.locator('[data-cell~="securityCode"][data-invalid]'), 'the security code box is marked').toBeAttached();
    await expect(element.locator('[data-cell~="securityCode"][data-focus="securityCode"]'), 'the cursor moves into the security code').toBeAttached();
    await expect(page.locator('[data-pay]'), 'Pay is ready for the next press').toBeEnabled();
    await expect(page.locator('[data-screen="pay"]')).toBeVisible();
  }
  expect(started, 'nothing was sent to pay while the code was missing').toEqual([]);
  expect(await attemptCount(merchant, session.id), 'and the payment has no attempt').toBe(0);

  await page.keyboard.type(frictionlessCard.cvc, { delay: 40 });
  await expect(cardField(element, 'security-code'), 'typing lands in the security code without another click').toHaveValue(frictionlessCard.cvc);
  await expect(error, 'the message goes once a code is typed').toBeHidden();
  await page.locator('[data-pay]').click();
  await expectPaid(page);
  expect(await attemptCount(merchant, session.id)).toBe(1);
});

test("one tap on the card number fills the saved card into the gateway's fields and the name on card into ours, and it pays", async ({ baseURL }) => {
  const browser = await chromium.launch({ channel: 'chromium' });
  try {
    const context = await browser.newContext();
    const tunnel = new URL(baseURL!).origin;
    await context.route((u) => u.origin === tunnel, (route) => route.continue({ headers: { ...route.request().headers(), ...tunnelHeaders() } }));
    const page = await context.newPage();
    const merchant = await sandboxMerchant();
    const session = await checkoutSession(merchant, '1.250', 'Order 1020');
    await page.goto(session.url);
    await cardFormReady(page);
    const number = cardField(paymentElement(page), 'card-number');
    await number.click();

    const gatewayFrame = page.frames().find((frame) => frame.url().includes('/role/number/'));
    expect(gatewayFrame, "the gateway's card number frame").toBeTruthy();
    const cdp = await context.newCDPSession(gatewayFrame!);
    const { frameTree } = await cdp.send('Page.getFrameTree');
    const { root } = await cdp.send('DOM.getDocument');
    const { nodeId } = await cdp.send('DOM.querySelector', { nodeId: root.nodeId, selector: 'input#number' });
    const { node } = await cdp.send('DOM.describeNode', { nodeId });
    await cdp.send('Autofill.trigger', {
      fieldId: node.backendNodeId,
      frameId: frameTree.frame.id,
      card: { number: frictionlessCard.number, name: 'Saleh Al-Rundi', expiryMonth: frictionlessCard.month, expiryYear: `20${frictionlessCard.year}`, cvc: frictionlessCard.cvc },
    });

    await expect(paymentElement(page).locator('input[name="name"]'), 'the name on card is in our element, a different origin from the card number, and still fills').toHaveValue('Saleh Al-Rundi');
    await expect(number).toHaveValue(/^[\d ]+$/);
    await expect(cardField(paymentElement(page), 'security-code'), 'the security code sits in its own gateway frame and fills a moment after the number').toHaveValue(frictionlessCard.cvc);
    await paymentElement(page).locator('input[name="email"]').fill('abualbaqa.alrundi@example.com');
    await page.locator('[data-pay]').click();
    await expectPaid(page);
  } finally {
    await browser.close();
  }
});

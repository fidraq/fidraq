import { chromium } from '@playwright/test';
import { CheckoutSession_State, PaymentIntent_State, UiMode } from '@fidraq/proto/fidraq/payments/v1/types_pb';
import { Notifications_State } from '@fidraq/proto/fidraq/dashboard/gateway/v1/gateway_pb';
import { test, expect } from '../fixtures/test';
import { tunnelHeaders } from '../fixtures/edge';
import {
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
  passChallenge,
  paymentElement,
  paymentLink,
  sandboxMerchant,
  watchForPolicyViolations,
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

test('a customer opens a payment link in Arabic and lands on its checkout', async ({ page }, info) => {
  const merchant = await sandboxMerchant();
  const link = await paymentLink(merchant, '5', 'اشتراك النادي الشهري');
  const violations = await watchForPolicyViolations(page);

  await page.goto(`${link.url}?lang=ar`);
  await expect(page.locator('html')).toHaveAttribute('dir', 'rtl');
  await expect(page.getByText('اشتراك النادي الشهري')).toBeVisible();
  await page.screenshot({ path: info.outputPath('link-ar.png'), fullPage: true });

  await page.locator('input[name="name"]').fill('فيصل أحمد');
  await page.locator('input[name="contact"]').fill('+966 55 000 0000');
  await page.locator('form.pay button[type="submit"]').click();

  await expect(page).toHaveURL(/\/c\/cs_[^?]+\?lang=ar$/);
  await expect(page.locator('html')).toHaveAttribute('lang', 'ar');
  await expect(page.locator('input[name="name"]')).toHaveValue('فيصل أحمد');
  await cardFormReady(page);
  await expect(paymentElement(page).locator('html')).toHaveAttribute('dir', 'rtl');
  await page.screenshot({ path: info.outputPath('checkout-ar.png'), fullPage: true });
  expect(violations).toEqual([]);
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
  await page.keyboard.type('39', { delay: 20 });
  const code = element.locator('[data-cell~="securityCode"]');
  await expect(code, 'a full date moves on to the security code').toHaveAttribute('data-focus', 'securityCode', { timeout: 5000 });
  await page.keyboard.type('123', { delay: 20 });
  await expect(code, 'the cursor stays in the security code: the gateway cannot say when it is complete').toHaveAttribute('data-focus', 'securityCode');
  await expect(page.locator('input[name="name"]')).toHaveValue('');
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

  await fillDetails(page);

  await fillCard(paymentElement(page), frictionlessCard);
  await page.locator('[data-pay]').click();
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
  const session = await checkoutSession(merchant, '1.250', 'Order 4004', UiMode.HOSTED_PAGE, 'https://shop.example/orders/{CHECKOUT_SESSION_ID}');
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
  const contact = page.locator('input[name="contact"]');
  const contactError = page.locator('[data-error-for="contact"]');
  const name = page.locator('input[name="name"]');

  await contact.pressSequentially('faisal@example', { delay: 40 });
  await expect(contactError, 'nothing while the customer is still typing').toBeHidden();
  await name.focus();
  await expect(contactError).toHaveText('Check the email, like faisal@example.com.');
  await contact.press('End');
  await contact.pressSequentially('.com', { delay: 40 });
  await expect(contactError, 'gone the moment it is right').toBeHidden();

  await contact.fill('050 12');
  await name.focus();
  await expect(contactError).toHaveText('Check the number and its country code, like +966 50 123 4567.');
  await contact.fill('+966 50 123 4567');
  await expect(contactError, 'a full Saudi number is right').toBeHidden();
  await contact.fill('00966501234567');
  await name.focus();
  await expect(contactError, 'so is the same number dialled with 00').toBeHidden();

  await contact.fill('');
  await page.locator('[data-pay]').click({ force: true });
  await expect(contactError).toHaveText('Enter an email or a phone number.');
  await expect(page.locator('[data-error-for="name"]')).toHaveText('Enter the name on the card.');
  await expect(contact).toBeFocused();

  const element = paymentElement(page);
  await cardField(element, 'card-number').pressSequentially(frictionlessCard.number, { delay: 80 });
  await expect(element.locator('[data-cell~="expiryMonth"][data-focus="expiryMonth"]'), 'a full card number moves on to the expiry').toBeAttached();

  await name.focus();
  await name.press('Backspace');
  await expect(element.locator('[data-cell~="securityCode"][data-focus="securityCode"]'), 'Backspace in the empty name goes back into the card').toBeAttached();
  expect((await checkoutStatus(merchant, session.id)).state).toBe(CheckoutSession_State.OPEN);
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
      card: { number: frictionlessCard.number, name: 'Faisal Alqahtani', expiryMonth: frictionlessCard.month, expiryYear: `20${frictionlessCard.year}`, cvc: frictionlessCard.cvc },
    });

    await expect(page.locator('input[name="name"]'), 'the name on card is on our page, a different origin from the card number, and still fills').toHaveValue('Faisal Alqahtani');
    await expect(number).toHaveValue(/^[\d ]+$/);
    await page.locator('input[name="contact"]').fill('faisal@example.com');
    await page.locator('[data-pay]').click();
    await expectPaid(page);
  } finally {
    await browser.close();
  }
});

test("the server has the last word on the phone number, and its answer lands under the box in the customer's language", async ({ page }) => {
  const merchant = await sandboxMerchant();
  const session = await checkoutSession(merchant, '1.250', 'Order 1021');
  await page.goto(`${session.url}?lang=ar`);
  await cardFormReady(page);
  await fillDetails(page, '123456');
  await fillCard(paymentElement(page), frictionlessCard);
  await page.locator('[data-pay]').click();
  const contact = page.locator('input[name="contact"]');
  await expect(page.locator('[data-error-for="contact"]'), 'six digits pass the quick check in the page, but no Bahraini number is that short').toHaveText('رقم الهاتف غير صحيح. اكتبه مع رمز الدولة، مثل \u200e+966 50 123 4567.');
  await expect(contact).toBeFocused();
  await expect(page.locator('[data-banner]')).toBeHidden();
  await page.locator('input[name="name"]').focus();
  await expect(page.locator('[data-error-for="contact"]'), "leaving the box keeps the server's answer until the number changes").toContainText('رقم الهاتف غير صحيح');
  expect((await checkoutStatus(merchant, session.id)).state).toBe(CheckoutSession_State.OPEN);

  await contact.fill('+973 3600 1234');
  await page.locator('[data-pay]').click();
  await expectPaid(page);
});

import { test, expect } from '../fixtures/test';
import { cardFormReady, challengeCard, checkoutSession, declinedCard, checkoutStatus, expectPaid, fillCard, sandboxMerchant, paymentLink, watchForPolicyViolations } from '../fixtures/fidraq';

test('a customer pays a checkout with a 3-D Secure card through the MPGS sandbox', async ({ page }, info) => {
  const merchant = await sandboxMerchant();
  const session = await checkoutSession(merchant, '1.250', 'Order 1001');
  const violations = await watchForPolicyViolations(page);

  await page.goto(session.url);
  await expect(page.locator('[data-screen="pay"]')).toBeVisible();
  await expect(page.getByText('Order 1001')).toBeVisible();
  await cardFormReady(page);
  await page.screenshot({ path: info.outputPath('checkout-en.png'), fullPage: true });

  await fillCard(page, challengeCard, 'Sara Ahmed');
  await page.locator('[data-pay]').click();

  const challenge = page.frameLocator('[data-challenge] iframe');
  await expect(challenge.locator('#acssubmit')).toBeVisible({ timeout: 60000 });
  await challenge.locator('#acssubmit').scrollIntoViewIfNeeded();
  await page.screenshot({ path: info.outputPath('challenge-en.png'), fullPage: true });
  await challenge.locator('#acssubmit').click();

  await expectPaid(page);
  await page.screenshot({ path: info.outputPath('paid-en.png'), fullPage: true });
  const paid = await checkoutStatus(merchant, session.id);
  expect(paid.state).toBe('STATE_COMPLETE');
  expect(paid.paymentIntent.state).toBe('STATE_SUCCEEDED');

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

  await page.locator('input[name="name"]').fill('سارة أحمد');
  await page.locator('input[name="phone"]').fill('+973 3600 0000');
  await page.locator('form.pay button[type="submit"]').click();

  await expect(page).toHaveURL(/\/c\/cs_[^?]+\?lang=ar$/);
  await expect(page.locator('html')).toHaveAttribute('lang', 'ar');
  await expect(page.locator('input[name="name"]')).toHaveValue('سارة أحمد');
  await cardFormReady(page);
  await page.screenshot({ path: info.outputPath('checkout-ar.png'), fullPage: true });
  expect(violations).toEqual([]);
});

test('a declined card says why and lets the customer try again', async ({ page }) => {
  const merchant = await sandboxMerchant();
  const session = await checkoutSession(merchant, '2.000', 'Order 1002');
  const violations = await watchForPolicyViolations(page);

  await page.goto(session.url);
  await cardFormReady(page);
  await fillCard(page, declinedCard, 'Sara Ahmed');
  await page.locator('[data-pay]').click();

  await expect(page.locator('[data-screen="failed"]')).toBeVisible({ timeout: 60000 });
  await expect(page.locator('[data-failure]')).not.toBeEmpty();
  await page.locator('[data-screen="failed"] [data-retry]').click();
  await expect(page.locator('[data-screen="pay"]')).toBeVisible();
  await cardFormReady(page);
  const open = await checkoutStatus(merchant, session.id);
  expect(open.state).toBe('STATE_OPEN');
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
  await fillCard(first, challengeCard, 'Sara Ahmed');
  await first.locator('[data-pay]').click();
  await expect(first.frameLocator('[data-challenge] iframe').locator('#acssubmit')).toBeVisible({ timeout: 60000 });
  await expect(first.locator('[data-restart]')).toBeHidden();

  await second.goto(session.url);
  await expect(second.locator('[data-screen="in_progress"]')).toBeVisible();

  await first.locator('[data-screen="challenge"] [data-cancel]').click();
  await expect(first.locator('[data-screen="ended"]')).toBeVisible({ timeout: 30000 });
  await expect(second.locator('[data-screen="pay"]')).toBeVisible({ timeout: 30000 });
  await cardFormReady(second);
  expect([...firstViolations, ...secondViolations]).toEqual([]);
});

test('the card form fits a phone screen in both languages, load after load', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const merchant = await sandboxMerchant();
  const session = await checkoutSession(merchant, '12.500', 'Order 2001');
  const join = session.url.includes('?') ? '&' : '?';

  for (const lang of ['en', 'ar', 'en', 'ar']) {
    await page.goto(`${session.url}${join}lang=${lang}`);
    await cardFormReady(page);
    const width = await page.locator('[data-cell="number"]').evaluate((cell) => cell.getBoundingClientRect().width);
    expect(width).toBeLessThanOrEqual(390);
  }
});

test('the card fields light up on focus and a mistyped number says so when the customer moves on', async ({ page }) => {
  const merchant = await sandboxMerchant();
  const session = await checkoutSession(merchant, '1.000', 'Order 3001');
  await page.goto(session.url);
  await cardFormReady(page);

  const numberCell = page.locator('[data-cell="number"]');
  const number = page.locator('iframe[id="#card-number"]').contentFrame().locator('input:not([aria-hidden="true"])');
  await number.click();
  await expect(numberCell).toHaveAttribute('data-focus', '');
  await number.pressSequentially('4111 1111 1111 1112', { delay: 20 });

  const month = page.locator('iframe[id="#expiry-month"]').contentFrame().locator('input:not([aria-hidden="true"])');
  await month.click();
  await expect(numberCell).not.toHaveAttribute('data-focus', '');
  await expect(numberCell).toHaveAttribute('data-invalid', '');
  await expect(page.locator('[data-error-for="cardNumber"]')).toBeVisible();
});

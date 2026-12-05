import { test, expect } from '@playwright/test';
import { challengeCard, checkoutSession, declinedCard, checkoutStatus, fillCard, merchantWithSandboxGateway, paymentLink, watchForPolicyViolations } from '../fixtures/fidraq';

test('a customer pays a checkout with a 3-D Secure card through the MPGS sandbox', async ({ page, request }, info) => {
  const merchant = await merchantWithSandboxGateway(request);
  const session = await checkoutSession(request, merchant, '1.250', 'Order 1001');
  const violations = await watchForPolicyViolations(page);

  await page.goto(session.url);
  await expect(page.locator('[data-screen="pay"]')).toBeVisible();
  await expect(page.getByText('Order 1001')).toBeVisible();
  await expect(page.locator('[data-card-fields]')).toBeVisible({ timeout: 30000 });
  await page.screenshot({ path: info.outputPath('checkout-en.png'), fullPage: true });

  await fillCard(page, challengeCard, 'Sara Ahmed');
  await page.locator('[data-pay]').click();

  const challenge = page.frameLocator('[data-challenge] iframe');
  await expect(challenge.locator('#acssubmit')).toBeVisible({ timeout: 60000 });
  await challenge.locator('#acssubmit').scrollIntoViewIfNeeded();
  await page.screenshot({ path: info.outputPath('challenge-en.png'), fullPage: true });
  await challenge.locator('#acssubmit').click();

  await expect(page.locator('[data-screen="paid"]')).toBeVisible({ timeout: 60000 });
  await page.screenshot({ path: info.outputPath('paid-en.png'), fullPage: true });
  const paid = await checkoutStatus(request, merchant, session.id);
  expect(paid.state).toBe('STATE_COMPLETE');
  expect(paid.paymentIntent.state).toBe('STATE_SUCCEEDED');

  await page.reload();
  await expect(page.locator('[data-screen="paid"]')).toBeVisible();
  expect(violations).toEqual([]);
});

test('a customer opens a payment link in Arabic and lands on its checkout', async ({ page, request }, info) => {
  const merchant = await merchantWithSandboxGateway(request);
  const link = await paymentLink(request, merchant, '5', 'اشتراك النادي الشهري');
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
  await expect(page.locator('[data-card-fields]')).toBeVisible({ timeout: 30000 });
  await page.screenshot({ path: info.outputPath('checkout-ar.png'), fullPage: true });
  expect(violations).toEqual([]);
});

test('a declined card says why and lets the customer try again', async ({ page, request }) => {
  const merchant = await merchantWithSandboxGateway(request);
  const session = await checkoutSession(request, merchant, '2.000', 'Order 1002');
  const violations = await watchForPolicyViolations(page);

  await page.goto(session.url);
  await expect(page.locator('[data-card-fields]')).toBeVisible({ timeout: 30000 });
  await fillCard(page, declinedCard, 'Sara Ahmed');
  await page.locator('[data-pay]').click();

  await expect(page.locator('[data-screen="failed"]')).toBeVisible({ timeout: 60000 });
  await expect(page.locator('[data-failure]')).not.toBeEmpty();
  await page.locator('[data-screen="failed"] [data-retry]').click();
  await expect(page.locator('[data-screen="pay"]')).toBeVisible();
  await expect(page.locator('[data-card-fields]')).toBeVisible({ timeout: 30000 });
  const open = await checkoutStatus(request, merchant, session.id);
  expect(open.state).toBe('STATE_OPEN');
  expect(violations).toEqual([]);
});

test('a second tab sees the payment in progress and takes over after the first cancels', async ({ context, request }) => {
  const merchant = await merchantWithSandboxGateway(request);
  const session = await checkoutSession(request, merchant, '3.000', 'Order 1003');
  const first = await context.newPage();
  const second = await context.newPage();
  const firstViolations = await watchForPolicyViolations(first);
  const secondViolations = await watchForPolicyViolations(second);

  await first.goto(session.url);
  await expect(first.locator('[data-card-fields]')).toBeVisible({ timeout: 30000 });
  await fillCard(first, challengeCard, 'Sara Ahmed');
  await first.locator('[data-pay]').click();
  await expect(first.frameLocator('[data-challenge] iframe').locator('#acssubmit')).toBeVisible({ timeout: 60000 });
  await expect(first.locator('[data-restart]')).toBeHidden();

  await second.goto(session.url);
  await expect(second.locator('[data-screen="in_progress"]')).toBeVisible();

  await first.locator('[data-screen="challenge"] [data-cancel]').click();
  await expect(first.locator('[data-screen="ended"]')).toBeVisible({ timeout: 30000 });
  await expect(second.locator('[data-screen="pay"]')).toBeVisible({ timeout: 30000 });
  await expect(second.locator('[data-card-fields]')).toBeVisible({ timeout: 30000 });
  expect([...firstViolations, ...secondViolations]).toEqual([]);
});

test('the policy watcher itself sees a script the checkout blocks', async ({ page, request }) => {
  const merchant = await merchantWithSandboxGateway(request);
  const session = await checkoutSession(request, merchant, '1.000', 'Order 1004');
  const violations = await watchForPolicyViolations(page);

  await page.goto(session.url);
  await page.evaluate(() => {
    const script = document.createElement('script');
    script.src = 'https://scripts.example.com/steal.js';
    document.head.append(script);
  });

  await expect.poll(() => violations.length).toBeGreaterThan(0);
  expect(violations[0]).toContain('script-src');
});

import { randomUUID } from 'crypto';
import type { Page } from '@playwright/test';
import { test, expect } from '../fixtures/test';
import { cardFormReady, expectPaid, fillCard, fillDetails, frictionlessCard, paidAttempt, paymentElement, publishableKey, sandboxMerchant, watchForPolicyViolations } from '../fixtures/fidraq';
import { copy, dashboard, expectHome, signInThroughDashboard } from '../fixtures/dashboard';

const sandboxMerchantEmail = 'sandbox-merchant@example.com';

async function box(page: Page, selector: string) {
  const found = await page.locator(selector).first().boundingBox();
  if (!found) throw new Error(`${selector} is not on the page`);
  return found;
}

test('a merchant sells through a payment link and sees the payment in the dashboard, in English and Arabic', async ({ page, context }) => {
  const merchant = await sandboxMerchant();
  const t = copy('en');
  const violations = await watchForPolicyViolations(page);
  await signInThroughDashboard(page, 'en', sandboxMerchantEmail);
  await expectHome(page, 'en');
  const testMode = `${dashboard()}/${merchant.accountId}/test`;
  const item = `Saudi coffee, 250 g, batch ${randomUUID().slice(0, 8)}`;

  await page.goto(`${testMode}/settings/gateways`);
  await expect(page.getByText('Credimax sandbox')).toBeVisible();
  await expect(page.getByText(t('gateway_active')).first()).toBeVisible();

  await page.goto(`${testMode}/links/new`);
  await page.getByLabel(t('link_what')).fill(item);
  await page.getByLabel(t('link_price')).fill('1.250');
  await page.getByRole('button', { name: t('link_create_submit') }).click();
  await page.waitForURL((url) => /\/links\/[^/]+$/.test(url.pathname) && !url.pathname.endsWith('/links/new'));
  const open = page.locator('a[target="_blank"][href*="/l/"]:not([href$="/l/preview"])').first();
  await expect(open).toBeVisible();
  const linkUrl = (await open.getAttribute('href'))!;

  const shopper = await context.newPage();
  await shopper.goto(linkUrl);
  await expect(shopper.getByText(item)).toBeVisible();
  await expect(shopper).toHaveURL(/\/c\/cs_/);
  await cardFormReady(shopper);
  await fillDetails(shopper);
  await fillCard(paymentElement(shopper), frictionlessCard);
  await expect(paymentElement(shopper).locator('.cell[data-focus]'), 'only the box with the cursor looks focused').toHaveCount(1);
  await shopper.locator('[data-pay]').focus();
  await expect(paymentElement(shopper).locator('.cell[data-focus]'), 'with the cursor on Pay, no card box looks focused').toHaveCount(0);
  await shopper.locator('[data-pay]').click();
  await expectPaid(shopper);
  const checkoutSessionId = new URL(shopper.url()).pathname.split('/')[2];
  await shopper.close();
  const paid = await paidAttempt(merchant, checkoutSessionId);
  expect(paid.gatewayReference, 'MPGS knows the payment by a reference Fidraq chose').not.toBe('');

  await page.goto(`${testMode}/payments`);
  const row = page.getByRole('row').filter({ hasText: item });
  await expect(row).toHaveCount(1);
  await row.click();
  await expect(page).toHaveURL(new RegExp(`/payments/${paid.paymentIntentId}$`));
  await expect(page.getByText(t('payment_bank_reference'))).toBeVisible();
  await expect(page.getByText(t('payment_refund_in_bank'))).toBeVisible();
  await expect(page.locator('dd .font-mono').filter({ hasText: new RegExp(`^${paid.gatewayReference}$`) })).toBeVisible();
  await expect(page.getByRole('heading', { name: t('payment_requests') })).toBeVisible();
  const sent = page.getByRole('button', { expanded: false }).filter({ hasText: /PUT \/api\/rest\// });
  await expect(sent.first(), 'the calls to the bank for this payment are listed').toBeVisible();
  for (let left = await sent.count(); left > 0; left--) await sent.first().click();
  await expect(page.locator('pre').filter({ hasText: /"apiOperation"\s*:\s*"PAY"/ }).first(), 'opening a request shows what was sent to the bank').toBeVisible();

  await page.goto(`${testMode}/developers/api-keys`);
  await expect(page.getByRole('heading', { name: t('api_keys_publishable_title') })).toBeVisible();
  await expect(page.getByText(t('api_keys_publishable_note'))).toBeVisible();
  await expect(page.locator('code').filter({ hasText: /^pk_/ }), 'the page shows the key fidraq.js takes for this account in test mode').toHaveText(await publishableKey(merchant));
  await expect(page.getByRole('button', { name: t('api_keys_publishable_copy') })).toBeVisible();
  await page.getByRole('button', { name: t('api_key_create') }).first().click();
  await page.getByLabel(t('api_key_name')).fill('Gharnata Coffee server');
  await page.getByRole('dialog').getByRole('button', { name: t('api_key_create') }).click();
  await expect(page.getByRole('dialog').getByText(/sk_test_/)).toBeVisible();
  await page.getByRole('button', { name: t('api_key_done') }).click();
  await page.getByRole('button', { name: t('api_key_revoke_label', { name: 'Gharnata Coffee server' }) }).click();
  await page.getByRole('alertdialog').getByRole('button', { name: t('api_key_revoke') }).click();
  await expect(page.getByText(t('api_key_revoked', { name: 'Gharnata Coffee server' }))).toBeVisible();
  await expect(page.getByRole('cell', { name: 'Gharnata Coffee server' })).toHaveCount(0);

  await page.goto(testMode);
  await page.getByRole('button', { name: /Sandbox Merchant/ }).first().click();
  await page.getByRole('menuitem', { name: t('language_switch') }).click();
  await expectHome(page, 'ar');

  const end = await box(page, 'figure path.stroke-chart-today');
  const dot = await box(page, 'figure span.bg-chart-today.size-2\\.5');
  const line = await page.locator('figure path.stroke-chart-today').evaluate((path: SVGPathElement) => {
    const svg = path.ownerSVGElement!;
    const last = path.getPointAtLength(path.getTotalLength());
    const point = svg.createSVGPoint();
    point.x = last.x;
    point.y = last.y;
    const screen = point.matrixTransform(path.getScreenCTM()!);
    return { x: screen.x, y: screen.y };
  });
  expect(end.width, 'today has a line to end in').toBeGreaterThan(0);
  expect(Math.abs(dot.x + dot.width / 2 - line.x), 'the dot sits on the end of today\'s line').toBeLessThan(2);
  expect(Math.abs(dot.y + dot.height / 2 - line.y)).toBeLessThan(2);

  const ar = copy('ar');
  await page.goto(`${testMode}/developers/webhooks`);
  await page.getByRole('button', { name: ar('webhook_add') }).first().click();
  const rows = await page.getByRole('dialog').locator('label:has(code)').evaluateAll((labels) =>
    labels.map((label) => {
      const code = label.querySelector('code')!;
      const range = document.createRange();
      range.selectNodeContents(code);
      const text = range.getBoundingClientRect();
      const box = label.querySelector('[role="checkbox"]')!.getBoundingClientRect();
      return { event: code.textContent, gap: Math.round(box.x - (text.x + text.width)) };
    }),
  );
  expect(rows.length, 'the dialog lists the events').toBeGreaterThan(3);
  const far = rows.filter(({ gap }) => gap < 0 || gap >= 24);
  expect(far, 'in Arabic every event name sits just left of its checkbox').toEqual([]);
  await page.evaluate(() => fetch('https://shop.example/collect').catch(() => undefined));
  await expect.poll(() => violations, 'every dashboard screen on the way worked inside its content security policy: the only thing refused is the call made just now').toHaveLength(1);
  expect(violations[0]).toContain('connect-src blocked https://shop.example/collect');
});

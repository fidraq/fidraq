import type { Page } from '@playwright/test';
import { CheckoutSessionService } from '@fidraq/proto/fidraq/payments/v1/checkout_sessions_pb';
import { PaymentIntentService } from '@fidraq/proto/fidraq/payments/v1/payment_intents_pb';
import { CheckoutSession_State, CustomerFields_Requirement, UiMode } from '@fidraq/proto/fidraq/payments/v1/types_pb';
import { test, expect } from '../fixtures/test';
import { api, cardFormReady, checkoutStatus, expectPaid, fillCard, frictionlessCard, paymentElement, sandboxMerchant, watchForPolicyViolations, type Merchant } from '../fixtures/fidraq';

async function phoneSession(m: Merchant, description: string, phone = '') {
  return api(CheckoutSessionService, m).createCheckoutSession({
    uiMode: UiMode.HOSTED_PAGE,
    amount: '2.500',
    currencyCode: 'BHD',
    description,
    ttl: { seconds: 3600n },
    customer: phone ? { phone } : undefined,
    customerFields: { phone: CustomerFields_Requirement.REQUIRED, email: CustomerFields_Requirement.OFF },
  });
}

function withLang(url: string, lang: string) {
  return `${url}${url.includes('?') ? '&' : '?'}lang=${lang}`;
}

const country = (page: Page) => page.locator('select[name="phone_country"]');
const number = (page: Page) => page.locator('input[name="phone"]');
const dial = (page: Page) => page.locator('[data-phone-country] [data-code]');
const flag = (page: Page) => page.locator('[data-phone-country] [data-flag]');

async function pickerReady(page: Page) {
  await expect(country(page).locator('option')).not.toHaveCount(1, { timeout: 30000 });
  await expect(flag(page)).toBeVisible();
}

async function flagShows(page: Page, region: string) {
  await expect(flag(page)).toHaveAttribute('src', new RegExp(`/assets/flags/[0-9a-f]{12}/${region.toLowerCase()}\\.png$`));
  await expect.poll(() => flag(page).evaluate((img: HTMLImageElement) => img.complete && img.naturalWidth)).toBe(60);
}

test("the phone box starts at the currency's country, names every country in the customer's language and loads one flag after the card form", async ({ page }) => {
  const merchant = await sandboxMerchant();
  const session = await phoneSession(merchant, 'Order 5001');
  const violations = await watchForPolicyViolations(page);
  const flags: { url: string; at: number }[] = [];
  let loaded = 0;
  page.on('load', () => (loaded = Date.now()));
  page.on('request', (r) => r.url().includes('/assets/flags/') && flags.push({ url: r.url(), at: Date.now() }));

  await page.goto(session.url);
  await cardFormReady(page);
  await pickerReady(page);
  await expect(country(page)).toHaveValue('BH');
  await expect(dial(page)).toHaveText('+973');
  await flagShows(page, 'BH');
  expect(flags.map((f) => new URL(f.url).pathname.split('/').pop()), 'only the chosen country\'s flag is fetched').toEqual(['bh.png']);
  expect(flags[0]!.at, 'the flag waits until the page and its card form have loaded').toBeGreaterThanOrEqual(loaded);
  await expect(country(page)).toHaveAccessibleName('Country code');
  await expect(flag(page)).toHaveAttribute('alt', '');
  const options = await country(page).locator('option').allTextContents();
  expect(options.length).toBeGreaterThan(240);
  expect(options).toContain('Bahrain (⁦+973⁩)');
  expect(options).toContain('Saudi Arabia (⁦+966⁩)');
  expect(options.indexOf('Bahrain (⁦+973⁩)')).toBeLessThan(options.indexOf('Saudi Arabia (⁦+966⁩)'));

  await page.goto(withLang(session.url, 'ar'));
  await pickerReady(page);
  await expect(country(page)).toHaveAccessibleName('رمز الدولة');
  await expect(country(page).locator('option:checked')).toHaveText('البحرين (⁦+973⁩)');
  const arabic = await country(page).locator('option').allTextContents();
  expect(arabic).toContain('المملكة العربية السعودية (⁦+966⁩)');
  expect(arabic.every((text) => !/[٠-٩]/.test(text)), 'dial codes stay in western digits').toBe(true);
  expect(violations).toEqual([]);
});

test('typing or pasting a number with its country code moves the picker to that country, shared codes included', async ({ page }) => {
  const merchant = await sandboxMerchant();
  const session = await phoneSession(merchant, 'Order 5002');
  await page.goto(session.url);
  await pickerReady(page);

  await number(page).pressSequentially('+966 50 123 4567');
  await expect(country(page)).toHaveValue('SA');
  await expect(dial(page)).toHaveText('+966');
  await flagShows(page, 'SA');

  const cases: [string, string, string][] = [
    ['‎+971 50 123 4567', 'AE', 'a number copied with direction marks'],
    ['٠٠٩٦٨ ٩٢١٢ ٣٤٥٦', 'OM', 'Arabic digits and 00 instead of +'],
    ['+1 242 555 0123', 'BS', 'the Bahamas share +1 and are told apart by their area code'],
    ['+1 416 555 0123', 'US', '+1 with nothing to tell the countries apart goes to its main country'],
    ['+7 701 234 5678', 'KZ', 'Kazakhstan shares +7 with Russia and starts with 7'],
    ['+7 912 345 6789', 'RU', 'the rest of +7 is Russia'],
    ['+44 1481 123456', 'GB', 'Guernsey cannot be told from Britain by its first digits, so +44 goes to Britain'],
    ['+800 1234 5678', 'GB', 'a code no country uses leaves the picker where it was'],
  ];
  for (const [typed, region, why] of cases) {
    await number(page).fill(typed);
    await expect(country(page), why).toHaveValue(region);
  }

  await country(page).focus();
  await country(page).selectOption('CA');
  await expect(dial(page)).toHaveText('+1');
  await number(page).fill('+1 416 555 0123');
  await expect(country(page), 'a country the customer picked themselves stays when the code they type is the same').toHaveValue('CA');
  await number(page).fill('+1 242 555 0123');
  await expect(country(page), 'unless the digits say which country it is').toHaveValue('BS');

  await number(page).fill('+1 212 555 0123');
  await country(page).evaluate((select: HTMLSelectElement) => {
    select.value = 'AS';
    select.dispatchEvent(new Event('change', { bubbles: true }));
  });
  await expect(country(page), 'a browser filling the code box with the first +1 it finds does not beat the number').toHaveValue('US');
});

test('a local number is sent with the chosen country code, and the server reads it in that country', async ({ page }) => {
  const merchant = await sandboxMerchant();
  const session = await phoneSession(merchant, 'Order 5003');
  await page.goto(session.url);
  await cardFormReady(page);
  await pickerReady(page);

  await country(page).focus();
  await country(page).selectOption('SA');
  await number(page).fill('050 123 4567');
  await page.locator('input[name="name"]').fill('Faisal Alqahtani');
  await fillCard(paymentElement(page), frictionlessCard);
  await page.locator('[data-pay]').click();
  await expectPaid(page);

  const paid = await checkoutStatus(merchant, session.id);
  const intent = await api(PaymentIntentService, merchant).getPaymentIntent({ paymentIntentId: paid.paymentIntent!.id });
  expect(intent.payer?.phone, 'a Saudi number on a dinar checkout stays Saudi because the customer picked Saudi Arabia').toBe('+966501234567');
});

test('a phone the merchant already gave shows its own country, and neither can be changed', async ({ page }) => {
  const merchant = await sandboxMerchant();
  const session = await phoneSession(merchant, 'Order 5004', '+966501234567');
  await page.goto(withLang(session.url, 'ar'));
  await cardFormReady(page);
  await expect(country(page)).toBeDisabled();
  await expect(country(page)).toHaveValue('SA');
  await expect(dial(page)).toHaveText('+966');
  await expect(number(page)).toHaveValue('50 123 4567');
  await expect(number(page)).toHaveAttribute('readonly', '');
  await flagShows(page, 'SA');
});

test("the server's answer on a wrong phone lands under the phone box in the customer's language", async ({ page }) => {
  const merchant = await sandboxMerchant();
  const session = await phoneSession(merchant, 'Order 5005');
  await page.goto(withLang(session.url, 'ar'));
  await cardFormReady(page);
  await pickerReady(page);

  await number(page).fill('123456');
  await page.locator('input[name="name"]').fill('Faisal Alqahtani');
  await fillCard(paymentElement(page), frictionlessCard);
  await page.locator('[data-pay]').click();
  await expect(page.locator('[data-error-for="phone"]'), 'six digits pass the quick check, but no Bahraini number is that short').toContainText('رقم الهاتف غير صحيح');
  await expect(number(page)).toBeFocused();
  await expect(page.locator('[data-banner]')).toBeHidden();
  expect((await checkoutStatus(merchant, session.id)).state).toBe(CheckoutSession_State.OPEN);

  await number(page).fill('3600 1234');
  await page.locator('[data-pay]').click();
  await expectPaid(page);
});

test('the phone box reads left to right in both languages, in light and dark, on a phone and a laptop', async ({ page }, info) => {
  const merchant = await sandboxMerchant();
  const session = await phoneSession(merchant, 'Order 5006');
  for (const [width, height, device] of [[390, 844, 'phone'], [1440, 900, 'desktop']] as const) {
    await page.setViewportSize({ width, height });
    for (const lang of ['en', 'ar']) {
      for (const scheme of ['light', 'dark'] as const) {
        await page.emulateMedia({ colorScheme: scheme });
        await page.goto(withLang(session.url, lang));
        await cardFormReady(page);
        await pickerReady(page);
        const box = await page.locator('.cell.phone').boundingBox();
        const code = await dial(page).boundingBox();
        const input = await number(page).boundingBox();
        expect(code!.x, `${lang}: the dial code sits before the number, as the number is read`).toBeLessThan(input!.x);
        expect(box!.x + box!.width, `${lang} ${device}: the phone box fits the screen`).toBeLessThanOrEqual(width);
        await page.screenshot({ path: info.outputPath(`phone-${lang}-${scheme}-${device}.png`), fullPage: true });
        await country(page).focus();
        await page.locator('.field:has(.cell.phone)').screenshot({ path: info.outputPath(`phone-${lang}-${scheme}-${device}-focused.png`) });
        await number(page).fill('+966 50 123 4567');
        await expect(country(page)).toHaveValue('SA');
        await flagShows(page, 'SA');
        await page.locator('.field:has(.cell.phone)').screenshot({ path: info.outputPath(`phone-${lang}-${scheme}-${device}-switched.png`) });
      }
    }
  }
});

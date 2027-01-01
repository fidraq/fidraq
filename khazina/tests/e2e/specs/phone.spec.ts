import type { Page } from '@playwright/test';
import { CheckoutSessionService } from '@fidraq/proto/fidraq/payments/v1/checkout_sessions_pb';
import { PaymentIntentService } from '@fidraq/proto/fidraq/payments/v1/payment_intents_pb';
import { CheckoutSession_State, CustomerFields_Requirement, CheckoutSession_UiMode } from '@fidraq/proto/fidraq/payments/v1/types_pb';
import { test, expect } from '../fixtures/test';
import { api, cardFormReady, checkoutStatus, expectPaid, fillCard, frictionlessCard, paymentElement, sandboxMerchant, watchForPolicyViolations, type Merchant } from '../fixtures/fidraq';

async function phoneSession(m: Merchant, description: string, phone = '') {
  return api(CheckoutSessionService, m).createCheckoutSession({
    uiMode: CheckoutSession_UiMode.HOSTED_PAGE,
    amount: '2.500',
    currencyCode: 'BHD',
    description,
    ttl: { seconds: 3600n },
    customerDetails: phone ? { phone } : undefined,
    customerFields: { phone: CustomerFields_Requirement.REQUIRED, email: CustomerFields_Requirement.OFF },
  });
}

function withLang(url: string, lang: string) {
  return `${url}${url.includes('?') ? '&' : '?'}lang=${lang}`;
}

const country = (page: Page) => paymentElement(page).locator('select[name="phone_country"]');
const number = (page: Page) => paymentElement(page).locator('input[name="phone"]');
const dial = (page: Page) => paymentElement(page).locator('[data-phone-country] [data-code]');
const flag = (page: Page) => paymentElement(page).locator('[data-phone-country] [data-flag]');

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

test('a country code typed or pasted into the number moves into the picker and leaves the national number, shared codes included', async ({ page }) => {
  const merchant = await sandboxMerchant();
  const session = await phoneSession(merchant, 'Order 5002');
  await page.goto(session.url);
  await pickerReady(page);

  await number(page).pressSequentially('+966 50 123 4567');
  await expect(country(page)).toHaveValue('SA');
  await expect(dial(page)).toHaveText('+966');
  await expect(number(page), 'typed digit by digit, the code leaves the box as soon as it is whole').toHaveValue('50 123 4567');
  await flagShows(page, 'SA');

  const cases: [string, string, string, string][] = [
    ['‎+971 50 123 4567', 'AE', '50 123 4567', 'a number copied with direction marks'],
    ['٠٠٩٦٨ ٩٢١٢ ٣٤٥٦', 'OM', '٩٢١٢ ٣٤٥٦', 'Arabic digits and 00 instead of +'],
    ['+1 242 555 0123', 'BS', '242 555 0123', 'the Bahamas share +1 and are told apart by their area code'],
    ['+1 416 555 0123', 'CA', '416 555 0123', 'a Toronto number is Canadian, as the server reads it'],
    ['+1 212 555 0123', 'US', '212 555 0123', 'a New York number is American'],
    ['+7 701 234 5678', 'KZ', '701 234 5678', 'Kazakhstan shares +7 with Russia and starts with 7'],
    ['+7 912 345 6789', 'RU', '912 345 6789', 'the rest of +7 is Russia'],
    ['+44 1481 256789', 'GG', '1481 256789', 'a Guernsey number is told from a British one the way the server tells them'],
    ['+7 800 123 4567', 'RU', '800 123 4567', 'a Russian freephone keeps its leading 8, as the server reads it'],
    ['+44 20 7123 4567', 'GB', '20 7123 4567', 'a London number is British'],
    ['+800 1234 5678', 'GB', '+800 1234 5678', 'a code no country uses stays in the box and leaves the picker where it was'],
  ];
  for (const [typed, region, left, why] of cases) {
    await number(page).fill(typed);
    await expect(country(page), why).toHaveValue(region);
    await expect(number(page), why).toHaveValue(left);
  }

  await number(page).fill('');
  await country(page).selectOption('CA');
  await number(page).fill('+1 2');
  await expect(country(page), 'while the number is still being typed, the country the customer picked stays').toHaveValue('CA');
  await number(page).pressSequentially('12 555 0123');
  await expect(country(page), 'once the number is whole, the picker shows the country the server will read').toHaveValue('US');
  await country(page).selectOption('CA');
  await expect(country(page), 'picking another country for a whole number goes back to the one the number belongs to').toHaveValue('US');
  await number(page).fill('');
  await country(page).selectOption('CA');
  await number(page).pressSequentially('416 555 0123');
  await expect(country(page), 'a local number typed under a shared code moves to its own country too').toHaveValue('CA');

  await number(page).fill('');
  await country(page).selectOption('GB');
  await number(page).pressSequentially('01481 256789');
  await expect(country(page), 'a number written with its trunk 0 is read without it, as the server reads it').toHaveValue('GG');

  await number(page).fill('');
  await country(page).selectOption('SA');
  await number(page).pressSequentially('501234567');
  await number(page).evaluate((input: HTMLInputElement) => input.setSelectionRange(0, 0));
  await number(page).press('+');
  await expect(number(page), 'a + typed in front of a number already there does not eat its first digits as a country code').toHaveValue('+501234567');
  await expect(country(page)).toHaveValue('SA');

  await number(page).fill('');
  await country(page).evaluate((select: HTMLSelectElement) => {
    select.value = 'AS';
    select.dispatchEvent(new Event('change', { bubbles: true }));
  });
  await number(page).evaluate((input: HTMLInputElement) => {
    input.value = '+12125550123';
    input.dispatchEvent(new Event('input', { bubbles: true }));
  });
  await expect(country(page), 'autofill: a browser filling the code box with the first +1 it finds and the number in full lands on the number\'s country').toHaveValue('US');
  await expect(number(page)).toHaveValue('2125550123');
});

test('the country the customer saw is the country the server stores', async ({ page }) => {
  const merchant = await sandboxMerchant();
  const session = await phoneSession(merchant, 'Order 5007');
  await page.goto(session.url);
  await cardFormReady(page);
  await pickerReady(page);

  await number(page).fill('+1 416 555 0123');
  await expect(country(page)).toHaveValue('CA');
  await paymentElement(page).locator('input[name="name"]').fill('Faisal Alqahtani');
  await fillCard(paymentElement(page), frictionlessCard);
  await page.locator('[data-pay]').click();
  await expectPaid(page);

  const paid = await checkoutStatus(merchant, session.id);
  const intent = await api(PaymentIntentService, merchant).getPaymentIntent({ paymentIntentId: paid.paymentIntent!.id });
  expect(intent.customerDetails?.phone).toBe('+14165550123');

  const again = await phoneSession(merchant, 'Order 5008', intent.customerDetails!.phone);
  await page.goto(again.url);
  await expect(country(page), 'the server, reading the stored number on its own, names the same country the customer saw').toHaveValue('CA');
  await expect(number(page), 'shown the way Canada writes it').toHaveValue('416-555-0123');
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
  await paymentElement(page).locator('input[name="name"]').fill('Faisal Alqahtani');
  await fillCard(paymentElement(page), frictionlessCard);
  await page.locator('[data-pay]').click();
  await expectPaid(page);

  const paid = await checkoutStatus(merchant, session.id);
  const intent = await api(PaymentIntentService, merchant).getPaymentIntent({ paymentIntentId: paid.paymentIntent!.id });
  expect(intent.customerDetails?.phone, 'a Saudi number on a dinar checkout stays Saudi because the customer picked Saudi Arabia').toBe('+966501234567');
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
  await paymentElement(page).locator('input[name="name"]').fill('Faisal Alqahtani');
  await fillCard(paymentElement(page), frictionlessCard);
  await page.locator('[data-pay]').click();
  await expect(paymentElement(page).locator('[data-error-for="phone"]'), 'six digits pass the quick check, but no Bahraini number is that short').toContainText('رقم الهاتف غير صحيح');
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
        const box = await paymentElement(page).locator('.cell.phone').boundingBox();
        const code = await dial(page).boundingBox();
        const input = await number(page).boundingBox();
        expect(code!.x, `${lang}: the dial code sits before the number, as the number is read`).toBeLessThan(input!.x);
        expect(box!.x + box!.width, `${lang} ${device}: the phone box fits the screen`).toBeLessThanOrEqual(width);
        await page.screenshot({ path: info.outputPath(`phone-${lang}-${scheme}-${device}.png`), fullPage: true });
        await country(page).focus();
        await paymentElement(page).locator('.field:has(.cell.phone)').screenshot({ path: info.outputPath(`phone-${lang}-${scheme}-${device}-focused.png`) });
        await number(page).fill('+966 50 123 4567');
        await expect(country(page)).toHaveValue('SA');
        await flagShows(page, 'SA');
        await paymentElement(page).locator('.field:has(.cell.phone)').screenshot({ path: info.outputPath(`phone-${lang}-${scheme}-${device}-switched.png`) });
      }
    }
  }
});

import type { FrameLocator, Page } from '@playwright/test';
import { GatewayRequestService } from '@fidraq/proto/fidraq/dashboard/gateway/v1/gateway_requests_pb';
import { PaymentIntentService } from '@fidraq/proto/fidraq/payments/v1/payment_intents_pb';
import { Attempt_State, Authentication_Method, Authentication_Result, CheckoutSession_State, CheckoutSession_UiMode, type Attempt } from '@fidraq/proto/fidraq/payments/v1/types_pb';
import { test, expect } from '../fixtures/test';
import {
  api,
  answerChallenge,
  cardField,
  cardFormReady,
  challengeCard,
  challengeWindow,
  checkoutSession,
  checkoutStatus,
  dashboard,
  expectPaid,
  fillCard,
  fillDetails,
  passChallenge,
  paymentElement,
  paymentMethodDomain,
  publishableKey,
  sandboxMerchant,
  typedAs,
  watchForPolicyViolations,
  type Merchant,
} from '../fixtures/fidraq';
import { embeddedPage, elementsPage, serveShop, shop } from '../fixtures/shop';

const notConfirmed = "Your bank couldn't confirm it's you. Try again or use another card.";
const notCompleted = "Your bank couldn't complete the check that it's you, so your card wasn't charged. Try again or use another card.";
const neverAnswered = ['AUTHENTICATION_SERVER_ERROR', 'API_GW_ASM_POLICY_ERROR'];

const failures = [
  { result: 'UNAUTHENTICATED', says: notConfirmed, code: 'authentication_failed', gateway: 'AUTHENTICATION_FAILED', bank: Authentication_Result.FAILED },
  { result: 'CANCELLED_AUTHENTICATION', says: notConfirmed, code: 'authentication_failed', gateway: 'AUTHENTICATION_FAILED', bank: Authentication_Result.FAILED },
  { result: 'AUTHENTICATION_REJECTED', says: notConfirmed, code: 'authentication_failed', gateway: 'AUTHENTICATION_REJECTED', bank: Authentication_Result.FAILED },
  { result: 'AUTHENTICATION_NOT_AVAILABLE', says: notCompleted, code: 'authentication_unavailable', gateway: 'AUTHENTICATION_UNAVAILABLE', bank: Authentication_Result.UNAVAILABLE },
  ...neverAnswered.map((result) => ({ result, says: notCompleted, code: 'authentication_unavailable', gateway: 'AUTHENTICATION_PENDING', bank: Authentication_Result.UNAVAILABLE })),
];

const screen = (page: Page | FrameLocator, name: string) => page.locator(`[data-screen="${name}"]`);
const cancelButton = (page: Page) => screen(page, 'verifying').locator('[data-cancel]');

async function attemptsOf(merchant: Merchant, sessionId: string): Promise<Attempt[]> {
  const paymentIntentId = (await checkoutStatus(merchant, sessionId)).paymentIntent!.id;
  const { attempts } = await api(PaymentIntentService, merchant).listAttempts({ paymentIntentId });
  return attempts;
}

async function chargesSent(merchant: Merchant, sessionId: string): Promise<string[]> {
  const paymentIntentId = (await checkoutStatus(merchant, sessionId)).paymentIntent!.id;
  const { gatewayRequests, nextPageToken } = await dashboard(GatewayRequestService, merchant.token).listGatewayRequests({ paymentIntentId, pageSize: 100 });
  expect(nextPageToken, 'every request to the bank is on this page').toBe('');
  return gatewayRequests.filter((r) => /"apiOperation"\s*:\s*"PAY"/.test(r.requestBody)).map((r) => r.attemptId);
}

async function payUpToTheBank(page: Page, merchant: Merchant, description: string) {
  const session = await checkoutSession(merchant, '2.750', description);
  await page.goto(session.url);
  await cardFormReady(page);
  await fillDetails(page);
  await fillCard(paymentElement(page), challengeCard);
  await page.locator('[data-pay]').click();
  return session;
}

async function expectOneChargeAfterOneFailure(merchant: Merchant, sessionId: string, failure: { code: string; gateway: string; bank: Authentication_Result }) {
  expect((await checkoutStatus(merchant, sessionId)).state).toBe(CheckoutSession_State.COMPLETE);
  const attempts = await attemptsOf(merchant, sessionId);
  expect(attempts.map((a) => a.state)).toEqual([Attempt_State.SUCCEEDED, Attempt_State.FAILED]);
  const [paid, failed] = attempts;
  expect(paid.authentication?.result).toBe(Authentication_Result.AUTHENTICATED);
  expect({ code: failed.failureCode, gateway: failed.gatewayFailureCode, method: failed.authentication?.method, bank: failed.authentication?.result }).toEqual({ ...failure, method: Authentication_Method.THREE_D_SECURE });
  expect(await chargesSent(merchant, sessionId), 'the bank was asked for the money once, for the try that passed').toEqual([paid.id]);
}

for (const { result, says, ...failure } of failures) {
  test(`when the bank answers ${result} the customer reads why, tries again with nothing to fill in, and is charged once`, async ({ page }) => {
    const merchant = await sandboxMerchant();
    const violations = await watchForPolicyViolations(page);
    const session = await payUpToTheBank(page, merchant, `Order ${result}`);
    await answerChallenge(page, result);
    if (neverAnswered.includes(result)) {
      await expect(cancelButton(page), 'the page moves on from Pay by itself and offers a way out').toBeVisible({ timeout: 30000 });
    }

    const failed = screen(page, 'failed');
    await expect(failed).toBeVisible({ timeout: 45000 });
    await expect(failed.locator('[data-failure]')).toHaveText(says);
    await expect(failed.locator('.mark')).toHaveAttribute('data-tone', 'unavailable');
    expect(await chargesSent(merchant, session.id), 'nothing was charged').toEqual([]);

    await failed.locator('[data-retry]').click();
    await expect(cardField(paymentElement(page), 'card-number')).toHaveValue(typedAs(challengeCard.number));
    await expect(page.locator('[data-pay]')).toBeEnabled();
    await page.locator('[data-pay]').click();
    await passChallenge(page);
    await expectPaid(page);

    await expectOneChargeAfterOneFailure(merchant, session.id, failure);
    expect(violations).toEqual([]);
  });
}

test('when the bank answers AUTHENTICATED the customer pays at once and is charged once', async ({ page }) => {
  const merchant = await sandboxMerchant();
  const session = await payUpToTheBank(page, merchant, 'Order AUTHENTICATED');
  await answerChallenge(page, 'AUTHENTICATED');
  await expectPaid(page);
  const [paid, ...others] = await attemptsOf(merchant, session.id);
  expect(others).toEqual([]);
  expect(paid.authentication?.result).toBe(Authentication_Result.AUTHENTICATED);
  expect(await chargesSent(merchant, session.id)).toEqual([paid.id]);
});

for (const result of neverAnswered) {
  test(`a refresh while the bank stays silent (${result}) still ends by itself and the customer can pay`, async ({ page }) => {
    const merchant = await sandboxMerchant();
    const session = await payUpToTheBank(page, merchant, `Order refresh ${result}`);
    await answerChallenge(page, result);
    await expect(screen(page, 'verifying')).toBeVisible({ timeout: 30000 });

    await page.reload();
    const ended = '[data-screen="failed"]:visible, [data-pay]:enabled:visible';
    await expect(page.locator(`[data-screen="verifying"] [data-cancel]:visible, ${ended}`), 'the page waits with a way out, or the try already ended while it loaded').toBeVisible({ timeout: 30000 });
    await expect(page.locator(ended)).toBeVisible({ timeout: 45000 });
    if (await screen(page, 'failed').isVisible()) {
      await screen(page, 'failed').locator('[data-retry]').click();
    }
    await cardFormReady(page);
    await fillDetails(page);
    await fillCard(paymentElement(page), challengeCard);
    await page.locator('[data-pay]').click();
    await passChallenge(page);
    await expectPaid(page);
    expect(await chargesSent(merchant, session.id)).toHaveLength(1);
  });

  test(`Cancel while the bank stays silent (${result}) shows it was pressed, survives a failed request and lets the customer pay`, async ({ page }) => {
    const merchant = await sandboxMerchant();
    let refuse = true;
    const held: (() => void)[] = [];
    await page.route('**/CancelAttempt', async (route) => {
      await new Promise<void>((resolve) => held.push(resolve));
      await (refuse ? route.abort() : route.fallback());
    });
    const release = async () => {
      await expect.poll(() => held.length, 'the cancel is on its way').toBe(1);
      held.pop()!();
    };
    const session = await payUpToTheBank(page, merchant, `Order cancel ${result}`);
    await answerChallenge(page, result);
    const cancel = cancelButton(page);
    await expect(cancel).toBeVisible({ timeout: 30000 });

    await cancel.click();
    await expect(cancel).toHaveText('Canceling…');
    await expect(cancel).toBeDisabled();
    await release();
    await expect(page.locator('[data-banner]'), 'a cancel that did not get through says so').toBeVisible();
    await expect(cancel).toHaveText('Cancel');
    await expect(cancel).toBeEnabled();

    refuse = false;
    await cancel.click();
    await expect(cancel).toHaveText('Canceling…');
    await release();
    await expect(screen(page, 'pay')).toBeVisible({ timeout: 30000 });
    await expect(page.locator('[data-pay]')).toBeEnabled();
    await page.locator('[data-pay]').click();
    await passChallenge(page);
    await expectPaid(page);
    const [paid, canceled] = await attemptsOf(merchant, session.id);
    expect(canceled.state).toBe(Attempt_State.CANCELED);
    expect(await chargesSent(merchant, session.id)).toEqual([paid.id]);
  });

  test(`the try ends by itself when the customer closes the page while the bank stays silent (${result})`, async ({ page, context }) => {
    test.setTimeout(240000);
    const merchant = await sandboxMerchant();
    const session = await payUpToTheBank(page, merchant, `Order closed ${result}`);
    await answerChallenge(page, result);
    await expect(screen(page, 'verifying')).toBeVisible({ timeout: 30000 });
    await page.close();

    await expect.poll(async () => (await attemptsOf(merchant, session.id))[0].state, { message: 'no page is open, so the server ends the try', timeout: 120000, intervals: [3000] }).toBe(Attempt_State.FAILED);

    const again = await context.newPage();
    await again.goto(session.url);
    await cardFormReady(again);
    await fillDetails(again);
    await fillCard(paymentElement(again), challengeCard);
    await again.locator('[data-pay]').click();
    await passChallenge(again);
    await expectPaid(again);
    await expectOneChargeAfterOneFailure(merchant, session.id, { code: 'authentication_unavailable', gateway: 'AUTHENTICATION_PENDING', bank: Authentication_Result.UNAVAILABLE });
  });
}

test('closing the bank window when the cancel does not get through opens it again', async ({ page }) => {
  const merchant = await sandboxMerchant();
  let refuse = true;
  await page.route('**/CancelAttempt', (route) => (refuse ? route.abort() : route.fallback()));
  const session = await payUpToTheBank(page, merchant, 'Order closed bank window');
  await expect(challengeWindow(page).locator('#acssubmit')).toBeVisible({ timeout: 60000 });

  await page.keyboard.press('Escape');
  await expect(challengeWindow(page).locator('#acssubmit'), 'the try is still open, so the customer gets the bank back').toBeVisible({ timeout: 60000 });

  refuse = false;
  await page.keyboard.press('Escape');
  await expect(page.locator('[data-pay]')).toBeEnabled({ timeout: 30000 });
  await page.locator('[data-pay]').click();
  await passChallenge(page);
  await expectPaid(page);
  expect(await chargesSent(merchant, session.id)).toHaveLength(1);
});

test('a tab that lost its try to another tab can still pay when that one is canceled', async ({ page, context }) => {
  const merchant = await sandboxMerchant();
  const session = await payUpToTheBank(page, merchant, 'Order two tabs');
  await expect(challengeWindow(page).locator('#acssubmit')).toBeVisible({ timeout: 60000 });

  const other = await context.newPage();
  await other.goto(session.url);
  await expect(screen(other, 'in_progress')).toBeVisible({ timeout: 30000 });
  await other.locator('[data-pay-here]').click();
  await cardFormReady(other);
  await fillDetails(other);
  await fillCard(paymentElement(other), challengeCard);
  await other.locator('[data-pay]').click();
  await expect(challengeWindow(other).locator('#acssubmit')).toBeVisible({ timeout: 60000 });
  await expect(screen(page, 'in_progress')).toBeVisible({ timeout: 30000 });
  await other.keyboard.press('Escape');
  await expect(other.locator('[data-pay]')).toBeEnabled({ timeout: 30000 });

  await page.bringToFront();
  await expect(page.locator('[data-pay]')).toBeEnabled({ timeout: 30000 });
  await page.locator('[data-pay]').click();
  await passChallenge(page);
  await expectPaid(page);
  expect(await chargesSent(merchant, session.id)).toHaveLength(1);
});

test('a choice made in another tab stays while the bank is checked in the first one', async ({ page, context }) => {
  const merchant = await sandboxMerchant();
  const session = await payUpToTheBank(page, merchant, 'Order three tabs');
  await expect(challengeWindow(page).locator('#acssubmit')).toBeVisible({ timeout: 60000 });
  const openTab = async () => {
    const tab = await context.newPage();
    await tab.goto(session.url);
    await expect(screen(tab, 'in_progress')).toBeVisible({ timeout: 30000 });
    return tab;
  };
  const sawTheCheck = (tab: Page) => tab.waitForResponse(async (r) => r.url().endsWith('/GetAttempt') && (await r.json()).state === 'PROCESSING', { timeout: 30000 });
  const waits = await openTab();
  await waits.locator('[data-wait]').click();
  await expect(waits.locator('[data-pay-here]')).toBeHidden();
  const paysHere = await openTab();
  await paysHere.locator('[data-pay-here]').click();
  await expect(screen(paysHere, 'pay')).toBeVisible();

  const checks = [sawTheCheck(waits), sawTheCheck(paysHere)];
  await page.bringToFront();
  await answerChallenge(page, neverAnswered[0]);
  await Promise.all(checks);
  await waits.waitForTimeout(500);
  await expect(waits.locator('[data-waiting]'), 'still waiting, as the customer chose').toBeVisible();
  await expect(waits.locator('[data-pay-here]')).toBeHidden();
  await expect(screen(paysHere, 'pay'), 'the form the customer is filling in stays').toBeVisible();

  await expect(screen(page, 'failed')).toBeVisible({ timeout: 45000 });
  await expect(screen(waits, 'pay')).toBeVisible({ timeout: 30000 });
  expect(await chargesSent(merchant, session.id)).toEqual([]);
});

test('a duplicated tab never opens the same bank check a second time', async ({ page }) => {
  const merchant = await sandboxMerchant();
  const session = await payUpToTheBank(page, merchant, 'Order duplicated tab');
  await expect(challengeWindow(page).locator('#acssubmit')).toBeVisible({ timeout: 60000 });

  const opened = page.waitForEvent('popup');
  await page.evaluate(() => void window.open(location.href));
  const copy = await opened;
  await expect(screen(copy, 'in_progress')).toBeVisible({ timeout: 30000 });
  expect(await copy.evaluate(() => Object.keys(sessionStorage).some((key) => key.startsWith('fidraq.attempts.'))), 'the copy believes the try is its own').toBe(true);
  await expect(copy.getByRole('dialog')).toHaveCount(0);
  await copy.close();

  await page.reload();
  await passChallenge(page);
  await expectPaid(page);
  expect(await chargesSent(merchant, session.id)).toHaveLength(1);
});

test('Cancel wins over an older answer that is still on its way', async ({ page }) => {
  const merchant = await sandboxMerchant();
  const held: (() => void)[] = [];
  let hold = false;
  await page.route(/\/(GetAttempt|ContinueAttempt)$/, async (route) => {
    if (!hold) return route.fallback();
    const response = await route.fetch();
    await new Promise<void>((resolve) => held.push(resolve));
    await route.fulfill({ response });
  });
  const session = await payUpToTheBank(page, merchant, 'Order cancel against a poll');
  await answerChallenge(page, neverAnswered[0]);
  await expect(cancelButton(page)).toBeVisible({ timeout: 30000 });
  hold = true;
  await expect.poll(() => held.length, { timeout: 30000 }).toBeGreaterThan(0);

  await cancelButton(page).click();
  await expect(page.locator('[data-pay]')).toBeEnabled({ timeout: 30000 });
  hold = false;
  for (const release of held) release();

  await page.waitForTimeout(1500);
  await expect(screen(page, 'pay'), 'the old answer does not bring the waiting screen back').toBeVisible();
  await page.locator('[data-pay]').click();
  await passChallenge(page);
  await expectPaid(page);
  expect(await chargesSent(merchant, session.id)).toHaveLength(1);
});

test('inside an embedded checkout a silent bank ends the try and the customer pays on the second one', async ({ page, baseURL }) => {
  const merchant = await sandboxMerchant();
  await paymentMethodDomain(merchant, 'shop.example');
  const session = await checkoutSession(merchant, '3.250', 'Order embedded', CheckoutSession_UiMode.EMBEDDED_PAGE, `${shop}/thanks`);
  await serveShop(page, shop, embeddedPage(baseURL!, await publishableKey(merchant), session.clientSecret));
  await page.goto(`${shop}/checkout`);
  const embedded = page.frameLocator('#checkout iframe');
  await cardFormReady(embedded);
  await fillDetails(embedded);
  await fillCard(embedded.frameLocator('[data-payment-element] iframe'), challengeCard);
  await embedded.locator('[data-pay]').click();
  await answerChallenge(page, neverAnswered[0]);

  await expect(screen(embedded, 'verifying').locator('[data-cancel]')).toBeVisible({ timeout: 30000 });
  await expect(screen(embedded, 'failed')).toBeVisible({ timeout: 45000 });
  await screen(embedded, 'failed').locator('[data-retry]').click();
  await embedded.locator('[data-pay]').click();
  await passChallenge(page);
  await expect(page).toHaveURL(`${shop}/thanks`, { timeout: 60000 });
  expect(await chargesSent(merchant, session.id)).toHaveLength(1);
});

test("on a merchant's own page a silent bank ends confirm() with a reason", async ({ page, baseURL }) => {
  const merchant = await sandboxMerchant();
  await paymentMethodDomain(merchant, 'shop.example');
  const session = await checkoutSession(merchant, '3.500', 'Order elements', CheckoutSession_UiMode.ELEMENTS, `${shop}/thanks`);
  await serveShop(page, shop, elementsPage(baseURL!, await publishableKey(merchant), session.clientSecret));
  await page.goto(`${shop}/checkout`);
  await cardFormReady(page);
  await fillDetails(page);
  await fillCard(paymentElement(page), challengeCard);
  await page.locator('#pay').click();
  await answerChallenge(page, neverAnswered[1]);

  await expect(page.locator('#error')).toHaveText('card_declined:', { timeout: 60000 });
  await expect(page.locator('#status')).toHaveText('failed');
  expect(await chargesSent(merchant, session.id)).toEqual([]);
});

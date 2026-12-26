import { Environment } from '@fidraq/proto/fidraq/dashboard/developer/v1/api_keys_pb';
import { WebhookDelivery_Failure, WebhookDelivery_State, WebhookEndpointService } from '@fidraq/proto/fidraq/dashboard/developer/v1/webhooks_pb';
import { EventService } from '@fidraq/proto/fidraq/payments/v1/events_pb';
import { CheckoutSession_State, PaymentIntent_State, type Event } from '@fidraq/proto/fidraq/payments/v1/types_pb';
import { test, expect } from '../fixtures/test';
import { api, cardFormReady, checkoutSession, dashboard, expectPaid, fillCard, fillDetails, frictionlessCard, paymentElement, sandboxMerchant } from '../fixtures/fidraq';

const intentOf = (e: Event) => (e.object.case === 'paymentIntent' ? e.object.value : undefined);
const sessionOf = (e: Event) => (e.object.case === 'checkoutSession' ? e.object.value : undefined);

test('a payment becomes signed events that the sender tries to deliver and the shop can catch up on', async ({ page }, info) => {
  const merchant = await sandboxMerchant();
  const webhooks = dashboard(WebhookEndpointService, merchant.token);
  const endpoint = await webhooks.createWebhookEndpoint({
    accountId: merchant.accountId,
    environment: Environment.TEST,
    webhookEndpoint: { url: 'https://webhooks.invalid/fidraq', eventTypes: ['payment_intent.succeeded', 'checkout_session.completed'] },
  });
  expect(endpoint.secret).toMatch(/^whsec_[A-Za-z0-9+/]+=*$/);

  const session = await checkoutSession(merchant, '1.000', 'Order 2001');
  await page.goto(session.url);
  await cardFormReady(page);
  await fillDetails(page);
  await fillCard(paymentElement(page), frictionlessCard);
  await page.locator('[data-pay]').click();
  await expectPaid(page);

  const events = api(EventService, merchant);
  const all: Event[] = [];
  for (let more = true; more; ) {
    const page = await events.listEvents({ afterEventId: all.at(-1)?.id ?? '' });
    all.push(...page.events);
    more = page.hasMore;
  }
  info.annotations.push({ type: 'events-before-ours', description: String(all.findIndex((e) => intentOf(e)?.id === session.paymentIntent?.id)) });
  const mine = all.filter((e) => intentOf(e)?.id === session.paymentIntent?.id || sessionOf(e)?.id === session.id);
  expect(mine.map((e) => e.type)).toEqual(['payment_intent.succeeded', 'checkout_session.completed']);
  expect(intentOf(mine[0])?.state).toBe(PaymentIntent_State.SUCCEEDED);
  expect(sessionOf(mine[1])?.state).toBe(CheckoutSession_State.COMPLETE);
  expect(sessionOf(mine[1])?.clientSecret, 'events never carry the secret that drives the checkout').toBe('');

  const after = await events.listEvents({ afterEventId: mine[0].id });
  expect(after.events[0].id, 'catch-up continues right after the last event the shop has').toBe(mine[1].id);

  await expect
    .poll(
      async () => {
        const { webhookDeliveries } = await webhooks.listWebhookDeliveries({ webhookEndpointId: endpoint.id });
        const tried = webhookDeliveries.filter((d) => d.attemptCount > 0);
        return tried.map((d) => ({ type: d.eventType, state: d.state, failure: d.failure, retries: Boolean(d.nextAttemptTime) })).sort((a, b) => a.type.localeCompare(b.type));
      },
      { timeout: 60000, message: 'both events were sent, failed to reach an address that does not exist, and wait for their retry' },
    )
    .toEqual([
      { type: 'checkout_session.completed', state: WebhookDelivery_State.PENDING, failure: WebhookDelivery_Failure.DNS, retries: true },
      { type: 'payment_intent.succeeded', state: WebhookDelivery_State.PENDING, failure: WebhookDelivery_Failure.DNS, retries: true },
    ]);
});

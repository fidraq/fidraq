import { test, expect } from '../fixtures/test';
import { call, cardFormReady, checkoutSession, expectPaid, fillCard, frictionlessCard, paymentElement, sandboxMerchant, server } from '../fixtures/fidraq';

type Endpoint = { id: string; secret: string };
type Delivery = { eventId: string; eventType: string; state: string; attemptCount?: number; failure?: string; nextAttemptTime?: string };
type Event = { id: string; type: string; paymentIntent?: { id: string; state: string }; checkoutSession?: { id: string; state: string; clientSecret?: string } };

test('a payment becomes signed events that the sender tries to deliver and the shop can catch up on', async ({ page }) => {
  const merchant = await sandboxMerchant();
  const endpoint = await call<Endpoint>(
    'fidraq.dashboard.developer.v1.WebhookEndpointService/CreateWebhookEndpoint',
    { accountId: merchant.accountId, environment: 'ENVIRONMENT_TEST', webhookEndpoint: { url: 'https://webhooks.invalid/fidraq', eventTypes: ['payment_intent.succeeded', 'checkout_session.completed'] } },
    merchant.token,
  );
  expect(endpoint.secret).toMatch(/^whsec_[A-Za-z0-9+/]+=*$/);

  const session = await checkoutSession(merchant, '1.000', 'Order 2001');
  await page.goto(session.url);
  await cardFormReady(page);
  await fillCard(paymentElement(page), frictionlessCard);
  await page.locator('[data-pay]').click();
  await expectPaid(page);

  const events = await server<{ events: Event[] }>(merchant, 'fidraq.payments.v1.EventService/ListEvents', {});
  const mine = events.events.filter((e) => e.paymentIntent?.id === session.paymentIntent.id || e.checkoutSession?.id === session.id);
  expect(mine.map((e) => e.type)).toEqual(['payment_intent.succeeded', 'checkout_session.completed']);
  expect(mine[0].paymentIntent?.state).toBe('STATE_SUCCEEDED');
  expect(mine[1].checkoutSession?.state).toBe('STATE_COMPLETE');
  expect(mine[1].checkoutSession?.clientSecret, 'events never carry the secret that drives the checkout').toBeUndefined();

  const after = await server<{ events: Event[] }>(merchant, 'fidraq.payments.v1.EventService/ListEvents', { afterEventId: mine[0].id });
  expect(after.events[0].id, 'catch-up continues right after the last event the shop has').toBe(mine[1].id);

  await expect
    .poll(
      async () => {
        const list = await call<{ webhookDeliveries?: Delivery[] }>('fidraq.dashboard.developer.v1.WebhookEndpointService/ListWebhookDeliveries', { webhookEndpointId: endpoint.id }, merchant.token);
        const tried = (list.webhookDeliveries ?? []).filter((d) => (d.attemptCount ?? 0) > 0);
        return tried.map((d) => ({ type: d.eventType, state: d.state, failure: d.failure, retries: Boolean(d.nextAttemptTime) })).sort((a, b) => a.type.localeCompare(b.type));
      },
      { timeout: 60000, message: 'both events were sent, failed to reach an address that does not exist, and wait for their retry' },
    )
    .toEqual([
      { type: 'checkout_session.completed', state: 'STATE_PENDING', failure: 'FAILURE_DNS', retries: true },
      { type: 'payment_intent.succeeded', state: 'STATE_PENDING', failure: 'FAILURE_DNS', retries: true },
    ]);
});

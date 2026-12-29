import { randomUUID } from 'crypto';
import { test, expect } from '../fixtures/test';
import { tunnelHeaders } from '../fixtures/edge';
import { cardFormReady, expectPaid, fillCard, fillDetails, frictionlessCard, paymentElement, sandboxMerchant } from '../fixtures/fidraq';

type Answer = { status: number; headers: Headers; body: Record<string, any> };

async function rest(method: string, path: string, auth: string, body?: object, extra: Record<string, string> = {}): Promise<Answer> {
  const headers: Record<string, string> = { ...tunnelHeaders(), Authorization: auth, ...extra };
  if (body) headers['Content-Type'] = 'application/json';
  const res = await fetch(`${process.env.KHAZINA_TEST_API_URL}${path}`, { method, headers, body: body ? JSON.stringify(body) : undefined });
  const text = await res.text();
  return { status: res.status, headers: res.headers, body: text ? JSON.parse(text) : {} };
}

function reason(answer: Answer): string | undefined {
  return answer.body.error?.details?.find((d: { '@type': string }) => d['@type'] === 'type.googleapis.com/google.rpc.ErrorInfo')?.reason;
}

test('a shop pays through the REST API with plain HTTP, the way its server would', async ({ page }) => {
  const merchant = await sandboxMerchant();
  const bearer = `Bearer ${merchant.secret}`;
  const order = { amount: '1.500', currencyCode: 'BHD', description: 'Order 5005', uiMode: 'HOSTED_PAGE' };
  const key = `order-5005-${randomUUID()}`;

  const made = await rest('POST', '/v1/checkoutSessions', bearer, order, { 'Idempotency-Key': key });
  expect(made.status, JSON.stringify(made.body)).toBe(200);
  expect(made.body.id).toMatch(/^cs_/);
  const retried = await rest('POST', '/v1/checkoutSessions', bearer, order, { 'Idempotency-Key': key });
  expect(retried.body.id, 'a retry with the same Idempotency-Key returns the same session').toBe(made.body.id);
  const reused = await rest('POST', '/v1/checkoutSessions', bearer, { ...order, amount: '2.000' }, { 'Idempotency-Key': key });
  expect(reused.status).toBe(409);
  expect(reason(reused)).toBe('IDEMPOTENCY_KEY_REUSED');

  const typo = await rest('POST', '/v1/checkoutSessions', bearer, { ...order, metdata: { order: '5005' } });
  expect(typo.status, 'a misspelt field is refused, never dropped').toBe(400);
  expect(reason(typo)).toBe('FIELD_UNKNOWN');
  expect(typo.body.error, 'an error is the HTTP status, the status name, a message and details').toMatchObject({ code: 400, status: 'INVALID_ARGUMENT', message: expect.any(String) });
  const minor = await rest('POST', '/v1/checkoutSessions', bearer, { ...order, amount: '1500' });
  expect(minor.status, 'an amount that could be read as fils is refused').toBe(400);
  expect(reason(minor)).toBe('AMOUNT_NEEDS_MINOR_DIGITS');
  expect(minor.body.error.message).toContain('"1500.000"');
  const anonymous = await rest('GET', '/v1/checkoutSessions', '');
  expect(anonymous.status).toBe(401);
  expect(anonymous.headers.get('WWW-Authenticate')).toBe('Bearer realm="Fidraq API"');
  const nowhere = await rest('GET', '/', '');
  expect(nowhere.status).toBe(404);
  expect(reason(nowhere), 'a miss is JSON too').toBe('NOT_FOUND');

  await page.goto(made.body.url);
  await cardFormReady(page);
  await fillDetails(page);
  await fillCard(paymentElement(page), frictionlessCard);
  await page.locator('[data-pay]').click();
  await expectPaid(page);

  const basic = `Basic ${Buffer.from(`${merchant.secret}:`).toString('base64')}`;
  const intent = await rest('GET', `/v1/paymentIntents/${made.body.paymentIntent.id}`, basic);
  expect(intent.status, 'the key also works as a basic auth username, as in curl -u').toBe(200);
  expect(intent.body.state).toBe('SUCCEEDED');

  const late = await rest('POST', `/v1/checkoutSessions/${made.body.id}:cancel`, bearer);
  expect(late.status, 'a paid session cannot be canceled').toBe(400);
  expect(reason(late)).toBeTruthy();
});

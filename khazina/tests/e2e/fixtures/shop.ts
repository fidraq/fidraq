import type { Page } from '@playwright/test';

export const shop = 'https://shop.example';

export function sdk(baseURL: string) {
  return new URL('/v1/fidraq.js', baseURL).href;
}

export async function serveShop(page: Page, origin: string, body: string) {
  await page.route(`${origin}/**`, (route) => {
    const url = new URL(route.request().url());
    const html = url.pathname === '/thanks' ? `<!doctype html><title>Thanks</title><h1 id="thanks">Thanks for your order</h1>` : body;
    return route.fulfill({ contentType: 'text/html; charset=utf-8', body: html });
  });
}

export function elementsPage(baseURL: string, key: string, clientSecret: string, customer = '{}') {
  return `<!doctype html><meta charset="utf-8"><title>Shop</title>
<h1>Your basket</h1>
<div id="payment" style="max-width: 420px"></div>
<button id="pay" disabled>Pay now</button>
<p id="status"></p><p id="error"></p><p id="complete"></p><p id="focus"></p>
<script src="${sdk(baseURL)}"></script>
<script>
(async () => {
  const fidraq = Fidraq(${JSON.stringify(key)}, { locale: 'en' })
  const checkout = await fidraq.initCheckout({ clientSecret: ${JSON.stringify(clientSecret)}, appearance: { variables: { colorPrimary: '#0b6e4f', borderRadius: '10px' } } })
  checkout.on('change', (e) => { document.getElementById('status').textContent = e.status; document.getElementById('pay').disabled = e.status !== 'open' })
  const element = checkout.createPaymentElement()
  element.on('loaderror', (e) => { document.getElementById('error').textContent = e.error.code })
  element.on('change', (e) => { document.getElementById('complete').textContent = String(e.complete) })
  element.on('focus', () => { document.getElementById('focus').textContent += 'focus ' })
  element.on('blur', () => { document.getElementById('focus').textContent += 'blur ' })
  element.mount('#payment')
  document.getElementById('pay').addEventListener('click', async () => {
    try {
      const result = await checkout.confirm({ customerDetails: ${customer} })
      if (result.type === 'error') document.getElementById('error').textContent = result.error.code + ':' + (result.error.field ?? '')
    } catch (e) {
      document.getElementById('error').textContent = e.name + ':' + e.code + ':' + e.message
    }
  })
})()
</script>`;
}

export function embeddedPage(baseURL: string, key: string, clientSecret: string) {
  return `<!doctype html><meta charset="utf-8"><title>Shop</title>
<h1>Checkout</h1>
<div id="checkout" style="min-block-size: 640px"></div>
<p>Questions about your order? Write to us.</p>
<script src="${sdk(baseURL)}"></script>
<script>
(async () => {
  const fidraq = Fidraq(${JSON.stringify(key)}, { locale: new URLSearchParams(location.search).get('lang') || 'en' })
  const embedded = await fidraq.initEmbeddedCheckout({ clientSecret: ${JSON.stringify(clientSecret)} })
  embedded.mount('#checkout')
})()
</script>`;
}

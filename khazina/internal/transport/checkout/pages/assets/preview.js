(() => {
  "use strict"

  const CHANNEL = "fidraq.v1"
  const origin = document.body.dataset.previewOrigin
  const field = (name) => document.querySelector(`[data-field="${name}"]`)
  const isolate = (text) => `\u2068${text}\u2069`

  const amountText = (amount, currency) => (/^\d{1,20}(\.\d{1,4})?$/.test(amount) && /^[A-Z]{3}$/.test(currency) ? `${amount} ${currencyName(currency)}` : "")

  const names = JSON.parse(document.body.dataset.currencyNames || "{}")
  const currencyName = (currency) => (Object.hasOwn(names, currency) ? names[currency] : currency)

  const show = (values) => {
    const merchant = String(values.merchant ?? "")
    const description = String(values.description ?? "")
    field("merchant").textContent = merchant
    const payTo = field("pay-to")
    payTo.textContent = payTo.dataset.template.replace("{merchant}", () => isolate(merchant))
    const amount = amountText(String(values.amount ?? ""), String(values.currency ?? ""))
    field("amount").textContent = amount
    const pay = document.querySelector("[data-pay-label]")
    pay.textContent = pay.dataset.template.replace("{amount}", () => (amount ? isolate(amount) : "")).trim()
    const descriptionField = field("description")
    descriptionField.textContent = description
    descriptionField.hidden = description === ""
    field("test-mode").hidden = values.testMode !== true
  }

  window.addEventListener("message", (event) => {
    if (event.origin !== origin || event.source !== window.parent) return
    const data = event.data
    if (!data || data.fidraq !== CHANNEL || data.type !== "link_preview" || typeof data.values !== "object" || data.values === null) return
    show(data.values)
    window.parent.postMessage({ fidraq: CHANNEL, type: "link_preview_shown" }, origin)
  })

  if (window.parent !== window) {
    window.parent.postMessage({ fidraq: CHANNEL, type: "link_preview_ready" }, origin)
  }
})()

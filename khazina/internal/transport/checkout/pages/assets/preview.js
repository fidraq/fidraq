(() => {
  "use strict"

  const CHANNEL = "fidraq.v1"
  const origin = document.body.dataset.previewOrigin
  const field = (name) => document.querySelector(`[data-field="${name}"]`)
  const isolate = (text) => `\u2068${text}\u2069`

  const fractionDigits = (currency) => {
    try {
      return new Intl.NumberFormat("en", { style: "currency", currency }).resolvedOptions().maximumFractionDigits
    } catch {
      return undefined
    }
  }

  const amountText = (amount, currency) => {
    const digits = fractionDigits(currency)
    const value = Number(amount)
    if (digits === undefined || amount === "" || !Number.isFinite(value) || value < 0) return ""
    return `${value.toFixed(digits)} ${currency}`
  }

  const show = (values) => {
    const merchant = String(values.merchant ?? "")
    const description = String(values.description ?? "")
    field("merchant").textContent = merchant
    const payTo = field("pay-to")
    payTo.textContent = payTo.dataset.template.replace("{merchant}", () => isolate(merchant))
    field("amount").textContent = amountText(String(values.amount ?? ""), String(values.currency ?? ""))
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
  })

  if (window.parent !== window) {
    window.parent.postMessage({ fidraq: CHANNEL, type: "link_preview_ready" }, origin)
  }
})()

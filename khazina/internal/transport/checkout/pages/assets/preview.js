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
    field("amount").textContent = amountText(String(values.amount ?? ""), String(values.currency ?? ""))
    const descriptionField = field("description")
    descriptionField.textContent = description
    descriptionField.hidden = description === ""
    field("test-mode").hidden = values.testMode !== true
    ask(values.fields)
  }

  const ASKS = new Set(["off", "optional", "required"])

  const ask = (fields) => {
    const chosen = (name) => (fields && ASKS.has(fields[name]) ? fields[name] : "")
    const email = chosen("email")
    const phone = chosen("phone")
    const either = email === "" && phone === ""
    const asks = {
      contact: either ? "required" : "off",
      email: email || "off",
      phone: phone || "off",
      name: chosen("name") || "required",
    }
    for (const [name, how] of Object.entries(asks)) {
      const box = document.querySelector(`[data-preview-field="${name}"]`)
      box.hidden = how === "off"
      box.querySelector(".pill").hidden = how !== "optional"
    }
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

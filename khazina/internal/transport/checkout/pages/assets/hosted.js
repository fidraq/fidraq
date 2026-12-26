(() => {
  "use strict"

  const CHANNEL = "fidraq.v1"
  const data = JSON.parse(document.getElementById("checkout-data").textContent)
  const FINAL = new Set(["paid", "session_expired", "session_canceled", "unavailable"])

  const $ = (selector, root = document) => root.querySelector(selector)
  const $$ = (selector, root = document) => Array.from(root.querySelectorAll(selector))
  const t = (key) => data.text[key] ?? data.text.error_generic

  const SUCCESS_PAUSE_MS = 900
  const state = { checkout: null, takeOver: false, paying: false, ready: false, returnUrl: data.returnUrl ?? "", done: false }

  function show(name) {
    for (const section of $$("[data-screen]")) {
      section.hidden = section.dataset.screen !== name
    }
  }

  function banner(message) {
    const element = $("[data-banner]")
    element.textContent = message ?? ""
    element.hidden = !message
  }

  function payButton() {
    return $("[data-pay]")
  }

  function payLabel() {
    return $("[data-pay-label]")
  }

  function buttonState(name) {
    const button = payButton()
    if (name) {
      button.dataset.state = name
    } else {
      delete button.dataset.state
    }
    button.setAttribute("aria-busy", String(name === "processing"))
  }

  function lockForm(on) {
    $("[data-pay-form]").toggleAttribute("data-busy", on)
    for (const input of ownInputs()) {
      input.readOnly = on
    }
    const country = countrySelect()
    if (country && !$('[data-pay-form] input[name="phone"][data-locked]')) {
      country.disabled = on
    }
  }

  function countrySelect() {
    return $('[data-pay-form] select[name="phone_country"]')
  }

  function withCountryCode(value) {
    const option = countrySelect()?.selectedOptions[0]
    if (!option || plainPhone(value).startsWith("+")) {
      return value
    }
    return `+${option.dataset.dial} ${value}`
  }

  function readyToPay() {
    state.paying = false
    lockForm(false)
    const label = payLabel()
    label.textContent = label.dataset.label
    buttonState("")
    payButton().disabled = !state.ready
  }

  function customer() {
    const out = {}
    for (const name of ["name", "phone", "email", "contact"]) {
      const input = $(`[data-pay-form] input[name="${name}"]`)
      if (input && !input.hasAttribute("data-locked") && input.value.trim() !== "") {
        out[name] = input.value.trim()
      }
    }
    if (out.phone) {
      out.phone = withCountryCode(out.phone)
    }
    if (out.contact) {
      out[out.contact.includes("@") ? "email" : "phone"] = out.contact
      delete out.contact
    }
    return out
  }

  let parentOrigin = null

  function toParent(message) {
    if (!data.embedded || window.parent === window) {
      return
    }
    if (message.type === "hello") {
      window.parent.postMessage({ fidraq: CHANNEL, type: "hello" }, "*")
    } else if (parentOrigin) {
      window.parent.postMessage({ fidraq: CHANNEL, ...message }, parentOrigin)
    }
  }

  function returnedHere() {
    try {
      const key = `fidraq.returned.${data.sessionId}`
      const returned = JSON.parse(sessionStorage.getItem(key) ?? "[]").length > 0
      sessionStorage.removeItem(key)
      return returned
    } catch {
      return false
    }
  }

  function paid(justNow) {
    if (state.done) {
      return
    }
    state.done = true
    const finish = () => {
      show("paid")
      if (!state.returnUrl) {
        return
      }
      if (data.embedded) {
        toParent({ type: "return", returnUrl: state.returnUrl })
      } else if (justNow) {
        window.location.replace(state.returnUrl)
      }
    }
    if ($("[data-screen=pay]").hidden || reducedMotion()) {
      finish()
      return
    }
    payButton().disabled = true
    payLabel().textContent = t("paid_title")
    buttonState("succeeded")
    setTimeout(finish, SUCCESS_PAUSE_MS)
  }

  function reducedMotion() {
    return window.matchMedia("(prefers-reduced-motion: reduce)").matches
  }

  function onChange(change) {
    if (data.embedded && change.session?.returnUrl) {
      state.returnUrl = change.session.returnUrl
    }
    switch (change.status) {
      case "open":
        state.ready = true
        show("pay")
        if (!state.paying) {
          readyToPay()
        }
        if (change.error) {
          banner(change.error.message)
        }
        break
      case "unavailable":
        state.ready = false
        show("pay")
        readyToPay()
        break
      case "processing":
        banner()
        if (!state.paying) {
          $("[data-screen=verifying] [data-cancel]").hidden = !change.cancelable
          show("verifying")
        }
        break
      case "requires_action":
        banner()
        if (!state.paying) {
          show("challenge")
        }
        break
      case "confirming":
        if (!state.paying) {
          show("confirming")
        }
        break
      case "succeeded":
      case "complete":
        paid(true)
        break
      case "failed":
        $("[data-failure]").textContent = change.error?.message ?? t("error_generic")
        show("failed")
        break
      case "in_progress_elsewhere":
        if (change.capturing) {
          show("confirming")
          break
        }
        $("[data-screen=in_progress] .actions").hidden = false
        $("[data-waiting]").hidden = true
        show("in_progress")
        break
      case "exhausted":
        show("exhausted")
        break
      case "expired":
        show("session_expired")
        break
      case "canceled":
        show("session_canceled")
        break
      case "notice":
      case "error":
        banner(change.error?.message)
        break
    }
  }

  const ATOM = "[\\p{L}\\p{M}\\p{N}!#$%&'*+/=?^_`{|}~-]+"
  const LABEL = "[\\p{L}\\p{M}\\p{N}-]+"
  const EMAIL = new RegExp(`^${ATOM}(\\.${ATOM})*@${LABEL}(\\.${LABEL})+$`, "u")
  const INTERNATIONAL = /^\+[1-9][0-9]{6,14}$/
  const LOCAL = /^[0-9]{6,15}$/

  function plainPhone(value) {
    return value
      .replace(/[\u0660-\u0669]/g, (d) => String(d.charCodeAt(0) - 0x0660))
      .replace(/[\u06f0-\u06f9]/g, (d) => String(d.charCodeAt(0) - 0x06f0))
      .replace(/[\s\-().\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/g, "")
      .replace(/^00/, "+")
  }

  function phoneLooksRight(value) {
    const phone = plainPhone(value)
    return phone.startsWith("+") ? INTERNATIONAL.test(phone) : LOCAL.test(phone)
  }

  function problemOfPhone(input, value) {
    const full = input.name === "phone" ? withCountryCode(value) : value
    return phoneLooksRight(full) ? "" : "bad_phone"
  }
  const NEEDED = { name: "need_name", contact: "need_contact", email: "need_email", phone: "need_phone" }

  function problemOf(input) {
    const value = input.value.trim()
    if (value === "") {
      return input.required ? NEEDED[input.name] : ""
    }
    const kind = input.name === "contact" ? (value.includes("@") ? "email" : "phone") : input.name
    if (kind === "email" && (!EMAIL.test(value) || value.length > 320)) {
      return "bad_email"
    }
    if (kind === "phone") {
      return problemOfPhone(input, value)
    }
    return ""
  }

  function showProblem(input, key) {
    say(input, key ? t(key) : "")
  }

  function say(input, message) {
    const slot = $(`[data-error-for="${input.name}"]`)
    if (!slot) {
      return
    }
    slot.textContent = message
    slot.hidden = !message
    input.setAttribute("aria-invalid", message ? "true" : "false")
    input.closest(".cell").toggleAttribute("data-invalid", Boolean(message))
  }

  function inputFor(field) {
    const names = field === "name" ? ["name"] : [field, "contact"]
    return names.map((name) => $(`[data-pay-form] input[name="${name}"]:not([data-locked])`)).find(Boolean)
  }

  function ownInputs() {
    return [...document.querySelectorAll("[data-pay-form] input[name]:not([data-locked])")]
  }

  function watchOwnInputs() {
    for (const input of ownInputs()) {
      input.addEventListener("blur", () => {
        if (input.value.trim() !== "" && input.dataset.refused !== input.value) {
          showProblem(input, problemOf(input))
        }
      })
      input.addEventListener("input", () => {
        if (input.getAttribute("aria-invalid") === "true" && problemOf(input) === "") {
          showProblem(input, "")
        }
      })
    }
    const name = $('[data-pay-form] input[name="name"]:not([data-locked])')
    name?.addEventListener("keydown", (event) => {
      if (event.key === "Backspace" && name.value === "" && !event.repeat) {
        event.preventDefault()
        const frame = $("[data-payment-element] iframe")
        frame?.contentWindow?.postMessage({ fidraq: CHANNEL, type: "focus", role: "securityCode" }, window.location.origin)
      }
    })
  }

  function checkOwnInputs() {
    let first = null
    for (const input of ownInputs()) {
      const key = problemOf(input)
      showProblem(input, key)
      if (key && !first) {
        first = input
      }
    }
    first?.focus()
    return first === null
  }

  async function pay(event) {
    event.preventDefault()
    const button = payButton()
    if (button.disabled || state.paying) {
      return
    }
    if (!checkOwnInputs()) {
      return
    }
    state.paying = true
    lockForm(true)
    button.disabled = true
    payLabel().textContent = t("paying")
    buttonState("processing")
    banner()
    const takeOver = state.takeOver
    state.takeOver = false
    const result = await state.checkout.confirm({ customer: customer(), takeOver, redirect: "if_required" })
    state.paying = false
    if (result.type !== "success") {
      lockForm(false)
    }
    if (result.type === "success") {
      return
    }
    if (result.error.code === "customer_invalid") {
      const input = inputFor(result.error.field)
      if (input) {
        say(input, result.error.message)
        input.dataset.refused = input.value
        input.focus()
      } else {
        banner(result.error.message)
      }
    }
    const quiet = ["customer_invalid", "card_invalid", "card_declined", "payment_in_progress", "attempts_exhausted", "session_ended", "payment_canceled"]
    if (!quiet.includes(result.error.code)) {
      banner(result.error.message)
    }
    if (!$("[data-screen=pay]").hidden) {
      readyToPay()
    }
  }

  async function cancel() {
    for (const button of $$("[data-cancel]")) {
      button.disabled = true
    }
    const result = await state.checkout.cancel()
    for (const button of $$("[data-cancel]")) {
      button.disabled = false
    }
    if (result.type === "error") {
      banner(result.error.message)
    }
  }

  function retry() {
    banner()
    show("pay")
    readyToPay()
  }

  function payHere() {
    state.takeOver = true
    retry()
  }

  function wait() {
    $("[data-screen=in_progress] .actions").hidden = true
    $("[data-waiting]").hidden = false
  }

  function watchSize() {
    if (!data.embedded) {
      return
    }
    let last = 0
    const report = () => {
      const height = Math.ceil(document.documentElement.getBoundingClientRect().height)
      if (height !== last && parentOrigin) {
        last = height
        toParent({ type: "resize", height })
      }
    }
    new ResizeObserver(report).observe(document.documentElement)
    return report
  }

  async function start(clientSecret) {
    const label = payLabel()
    label.dataset.label = label.textContent
    $("[data-pay-form]").addEventListener("submit", pay)
    watchOwnInputs()
    for (const element of $$("[data-cancel]")) {
      element.addEventListener("click", cancel)
    }
    for (const element of $$("[data-retry]")) {
      element.addEventListener("click", retry)
    }
    $("[data-pay-here]").addEventListener("click", payHere)
    $("[data-wait]").addEventListener("click", wait)

    const fidraq = window.Fidraq({ locale: data.lang })
    state.checkout = await fidraq.initCheckout({ clientSecret })
    state.checkout.on("change", onChange)
    const element = state.checkout.createPaymentElement()
    element.mount("[data-payment-element]")
  }

  function secretFromParent() {
    return new Promise((resolve) => {
      const onMessage = (event) => {
        const message = event.data
        if (event.source !== window.parent || message?.fidraq !== CHANNEL || message.type !== "init" || typeof message.secret !== "string") {
          return
        }
        if (!message.secret.startsWith(`${data.sessionId}_secret_`)) {
          return
        }
        window.removeEventListener("message", onMessage)
        parentOrigin = event.origin
        reportSize?.()
        resolve(message.secret)
      }
      window.addEventListener("message", onMessage)
      toParent({ type: "hello" })
    })
  }

  let phonePicker = false

  function loadPhonePicker() {
    if (phonePicker || !data.phoneScript || !countrySelect()) {
      return
    }
    phonePicker = true
    const script = document.createElement("script")
    script.src = data.phoneScript
    document.head.append(script)
  }

  if (document.readyState === "complete") {
    loadPhonePicker()
  } else {
    window.addEventListener("load", loadPhonePicker, { once: true })
    for (const name of ["pointerdown", "focus", "keydown"]) {
      countrySelect()?.addEventListener(name, loadPhonePicker, { once: true })
    }
    $('[data-pay-form] input[name="phone"]:not([data-locked])')?.addEventListener("input", loadPhonePicker, { once: true })
  }

  const reportSize = watchSize()
  const begin = (secret) => {
    if (!FINAL.has(data.screen)) {
      start(secret)
    } else if (data.screen === "paid") {
      paid(returnedHere())
    }
  }
  if (data.embedded) {
    secretFromParent().then(begin)
  } else {
    begin(data.clientSecret)
  }
})()

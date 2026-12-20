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

  function readyToPay() {
    state.paying = false
    const label = payLabel()
    label.textContent = label.dataset.label
    buttonState("")
    payButton().disabled = !state.ready
  }

  function customer() {
    const out = {}
    for (const name of ["name", "phone", "email"]) {
      const input = $(`[data-pay-form] input[name="${name}"]`)
      if (input && !input.hasAttribute("data-locked") && input.value.trim() !== "") {
        out[name] = input.value.trim()
      }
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

  async function pay(event) {
    event.preventDefault()
    const button = payButton()
    if (button.disabled || state.paying) {
      return
    }
    state.paying = true
    button.disabled = true
    payLabel().textContent = t("paying")
    buttonState("processing")
    banner()
    const takeOver = state.takeOver
    state.takeOver = false
    const result = await state.checkout.confirm({ customer: customer(), takeOver, redirect: "if_required" })
    state.paying = false
    if (result.type === "success") {
      return
    }
    const quiet = ["card_invalid", "card_declined", "payment_in_progress", "attempts_exhausted", "session_ended", "payment_canceled"]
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

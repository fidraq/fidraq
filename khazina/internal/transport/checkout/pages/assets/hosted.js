(() => {
  "use strict"

  const CHANNEL = "fidraq.v1"
  const data = JSON.parse(document.getElementById("checkout-data").textContent)
  const KEY_REFUSALS = ["publishable_key_invalid", "publishable_key_wrong_mode"]
  const FINAL = new Set(["paid", "session_expired", "session_canceled", "unavailable"])

  const $ = (selector, root = document) => root.querySelector(selector)
  const $$ = (selector, root = document) => Array.from(root.querySelectorAll(selector))
  const t = (key) => data.text[key] ?? data.text.error_generic

  const SUCCESS_PAUSE_MS = 900
  const SLOW_CHECK_MS = 5000
  const CANCEL_LIMIT_MS = 10000
  const state = { checkout: null, takeOver: false, paying: false, ready: false, returnUrl: data.returnUrl ?? "", done: false, slowCheck: 0 }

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

  function slot() {
    return $("[data-payment-element]")
  }

  function loading(on) {
    slot().toggleAttribute("data-loading", on && slot().hasAttribute("data-placeholder"))
  }

  function reveal() {
    $(".element-placeholder")?.remove()
    delete slot().dataset.placeholder
    loading(false)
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

  function paying() {
    return state.paying && !$("[data-screen=pay]").hidden
  }

  function showChecking(cancelable) {
    $("[data-screen=verifying] [data-cancel]").hidden = !cancelable
    show("verifying")
  }

  function canceling(on) {
    for (const button of $$("[data-cancel]")) {
      button.disabled = on
      button.textContent = on ? t("canceling") : button.dataset.label
    }
  }

  function onChange(change) {
    if (!["notice", "error"].includes(change.status)) {
      clearTimeout(state.slowCheck)
    }
    if (!["notice", "error", "processing", "requires_action"].includes(change.status)) {
      canceling(false)
    }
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
        if (!paying()) {
          showChecking(change.cancelable)
        } else if (change.cancelable) {
          state.slowCheck = setTimeout(() => showChecking(true), SLOW_CHECK_MS)
        }
        break
      case "requires_action":
        banner()
        show("challenge")
        break
      case "confirming":
        banner()
        if (!paying()) {
          show("confirming")
        }
        break
      case "succeeded":
      case "complete":
        banner()
        paid(true)
        break
      case "failed":
        banner()
        $("[data-failure]").textContent = change.error?.message ?? t("error_generic")
        show("failed")
        break
      case "in_progress_elsewhere":
        if (change.capturing) {
          show("confirming")
          break
        }
        if (state.takeOver || !$("[data-screen=in_progress]").hidden) {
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
    const result = await state.checkout.confirm({ takeOver, redirect: "if_required" })
    state.paying = false
    if (result.type === "success") {
      return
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
    banner()
    canceling(true)
    let limit
    const late = new Promise((resolve) => {
      limit = setTimeout(() => resolve({ type: "error", error: { message: t("error_offline") } }), CANCEL_LIMIT_MS)
    })
    const result = await Promise.race([state.checkout.cancel(), late])
    clearTimeout(limit)
    if (result.type === "error") {
      canceling(false)
      if ($("[data-screen=verifying]:not([hidden]), [data-screen=challenge]:not([hidden])")) {
        banner(result.error.message)
      }
    }
  }

  function retry() {
    state.ready = true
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

  async function start({ secret, key }) {
    const label = payLabel()
    label.dataset.label = label.textContent
    $("[data-pay-form]").addEventListener("submit", pay)
    for (const element of $$("[data-cancel]")) {
      element.dataset.label = element.textContent
      element.addEventListener("click", cancel)
    }
    for (const element of $$("[data-retry]")) {
      element.addEventListener("click", retry)
    }
    $("[data-pay-here]").addEventListener("click", payHere)
    $("[data-wait]").addEventListener("click", wait)

    let fidraq
    try {
      fidraq = window.Fidraq(key, { locale: data.lang })
    } catch (error) {
      reveal()
      banner(t("error_generic"))
      console.warn(`Fidraq: the embedded checkout was opened without a publishable key. ${error.message}`)
      toParent({ type: "refused", reason: KEY_REFUSALS[0], message: error.message })
      return
    }
    state.checkout = await fidraq.initCheckout({ clientSecret: secret })
    state.checkout.on("change", onChange)
    const element = state.checkout.createPaymentElement()
    element.on("ready", reveal)
    element.on("loaderror", ({ error }) => {
      reveal()
      if (KEY_REFUSALS.includes(error.code)) {
        banner(error.message)
        toParent({ type: "refused", reason: error.code, message: error.message })
      }
    })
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
        resolve({ secret: message.secret, key: message.key })
      }
      window.addEventListener("message", onMessage)
      toParent({ type: "hello" })
    })
  }

  function shown() {
    return new Promise((resolve) => {
      const check = () => {
        if (!("prerendering" in document && document.prerendering) && document.visibilityState === "visible") {
          document.removeEventListener("visibilitychange", check)
          document.removeEventListener("prerenderingchange", check)
          resolve(undefined)
        }
      }
      document.addEventListener("visibilitychange", check)
      document.addEventListener("prerenderingchange", check)
      check()
    })
  }

  async function openLink() {
    await shown()
    let response
    try {
      response = await fetch(data.link, { method: "POST", headers: { Accept: "application/json" } })
    } catch {
      reveal()
      banner(t("error_offline"))
      return
    }
    const answer = await response.json().catch(() => ({}))
    if (!response.ok || !answer.sessionId) {
      reveal()
      banner(answer.error || t("error_generic"))
      return
    }
    data.sessionId = answer.sessionId
    history.replaceState(history.state, "", answer.url)
    const language = $("a.language")
    if (language) {
      language.href = answer.otherLanguage
    }
    loadElement(answer.element)
    return { secret: answer.clientSecret, key: answer.key }
  }

  function loadElement(source) {
    const frame = document.createElement("iframe")
    frame.dataset.fidraqElement = ""
    frame.src = source
    frame.title = ""
    frame.allow = "payment"
    frame.setAttribute("allowtransparency", "true")
    slot().append(frame)
  }

  const reportSize = watchSize()
  const begin = (opened) => {
    if (!FINAL.has(data.screen)) {
      loading(true)
      start(opened)
    } else if (data.screen === "paid") {
      paid(returnedHere())
    }
  }
  if (data.embedded) {
    if (data.element) {
      loadElement(data.element)
    }
    secretFromParent().then(begin)
  } else if (data.link) {
    loading(true)
    openLink().then((opened) => opened && begin(opened))
  } else {
    begin({ secret: data.clientSecret, key: data.key })
  }
})()

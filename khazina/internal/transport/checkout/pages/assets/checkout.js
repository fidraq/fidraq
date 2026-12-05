(() => {
  "use strict"

  const data = JSON.parse(document.getElementById("checkout-data").textContent)
  const API = "/fidraq.checkout.v1.CheckoutService/"
  const POLL_MS = 2000
  const SLOW_POLL_MS = 6000
  const CONTINUE_MS = 5000
  const NETWORK_RETRIES = 2
  const OPEN = new Set(["STATE_CREATED", "STATE_REQUIRES_ACTION", "STATE_PROCESSING", "STATE_CAPTURING"])
  const SESSION_ENDED = new Set(["SESSION_EXPIRED", "SESSION_CANCELED", "SESSION_COMPLETE", "INTENT_PAID", "INTENT_CANCELED"])
  const CARD_FIELDS = {
    number: "#card-number",
    expiryMonth: "#expiry-month",
    expiryYear: "#expiry-year",
    securityCode: "#security-code",
    nameOnCard: "#name-on-card",
  }
  const ROLES = Object.keys(CARD_FIELDS)
  const FIELDS = ROLES.map((role) => `card.${role}`)
  const roleOf = (field) => String(field).replace(/^card\./, "")
  const ERROR_FOR = { number: "cardNumber" }
  const BRAND_OF = { AMEX: "amex", CHINA_UNIONPAY: "unionpay", DINERS_CLUB: "diners_club" }
  const BRAND_CYCLE_MS = 2500
  const CARD_FORM_LIMIT_MS = 20000
  const TRANSPORT_FAILURES = [408, 502, 503, 504]

  const state = {
    attempt: null,
    watching: false,
    takeover: null,
    token: null,
    configured: false,
    pending: null,
    pollTimer: 0,
    lastContinue: 0,
  }
  const startedHere = new Set()

  const $ = (selector, root = document) => root.querySelector(selector)
  const $$ = (selector, root = document) => Array.from(root.querySelectorAll(selector))
  const t = (key) => data.text[key] ?? data.text.error_generic
  const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))

  class ApiError extends Error {
    constructor({ code, reason, message, details, network }) {
      super(message)
      this.code = code
      this.reason = reason
      this.details = details
      this.network = network
    }

    detail(type) {
      return this.details.find((d) => d.type === type)?.debug
    }
  }

  async function call(method, body) {
    let response
    try {
      response = await fetch(API + method, {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          "Connect-Protocol-Version": "1",
          "Accept-Language": data.lang,
          Authorization: `Bearer ${data.sessionId}`,
        },
        body: JSON.stringify(body),
        credentials: "omit",
        cache: "no-store",
      })
    } catch {
      throw new ApiError({ code: "unavailable", reason: "", message: t("error_offline"), details: [], network: true })
    }
    const payload = await response.json().catch(() => ({}))
    if (response.ok) {
      return payload
    }
    if (payload.code === undefined && TRANSPORT_FAILURES.includes(response.status)) {
      throw new ApiError({ code: "unavailable", reason: "", message: t("error_offline"), details: [], network: true })
    }
    const details = Array.isArray(payload.details) ? payload.details : []
    const debug = (type) => details.find((d) => d.type === type)?.debug
    throw new ApiError({
      code: payload.code ?? "unknown",
      reason: debug("google.rpc.ErrorInfo")?.reason ?? "",
      message: debug("google.rpc.LocalizedMessage")?.message ?? t("error_generic"),
      details,
      network: false,
    })
  }

  function idSet(name) {
    const key = `fidraq.${name}.${data.sessionId}`
    const list = () => {
      try {
        return JSON.parse(sessionStorage.getItem(key) ?? "[]")
      } catch {
        return []
      }
    }
    return {
      has: (id) => list().includes(id),
      add(id) {
        try {
          sessionStorage.setItem(key, JSON.stringify([...list(), id].slice(-20)))
        } catch {
          return
        }
      },
    }
  }

  const own = idSet("attempts")
  const returned = idSet("returned")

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

  function remember(attempt) {
    const url = new URL(location.href)
    url.searchParams.set("attempt", attempt.id)
    history.replaceState(null, "", url)
  }

  function startOver() {
    const url = new URL(location.href)
    url.searchParams.delete("attempt")
    location.assign(url)
  }

  function payButton() {
    return $("[data-pay]")
  }

  function readyToPay() {
    const button = payButton()
    button.textContent = button.dataset.label
    button.disabled = !state.configured
  }

  function cardUnavailable() {
    clearTimeout(state.cardFormTimer)
    state.cardFormGaveUp = true
    $("[data-card-unavailable]").hidden = false
    payButton().disabled = true
  }

  function loadScript(src, integrity) {
    return new Promise((resolve, reject) => {
      const script = document.createElement("script")
      script.src = src
      if (integrity) {
        script.integrity = integrity
        script.crossOrigin = "anonymous"
      }
      script.onload = () => resolve()
      script.onerror = () => reject(new Error("the card form script did not load"))
      document.head.append(script)
    })
  }

  async function openForm() {
    stopPolling()
    show("pay")
    if (state.configured) {
      readyToPay()
      return
    }
    payButton().disabled = true
    let config
    try {
      config = await call("PrepareMethod", { checkoutSessionId: data.sessionId, method: "PAYMENT_METHOD_CARD" })
    } catch (error) {
      if (SESSION_ENDED.has(error.reason)) {
        await refreshCheckout()
        return
      }
      banner(error.message)
      cardUnavailable()
      return
    }
    const card = config.card
    const session = card?.params?.session
    if (!card?.scriptUrl || !session) {
      cardUnavailable()
      return
    }
    try {
      await loadScript(card.scriptUrl, card.scriptIntegrity)
    } catch {
      cardUnavailable()
      return
    }
    configure(session)
  }

  function configure(session) {
    if (typeof window.PaymentSession === "undefined") {
      cardUnavailable()
      return
    }
    state.token = session
    state.cardFormTimer = setTimeout(cardUnavailable, CARD_FORM_LIMIT_MS)
    window.PaymentSession.configure({
      session,
      fields: { card: CARD_FIELDS },
      frameEmbeddingMitigation: ["javascript"],
      callbacks: {
        initialized(response) {
          if (state.cardFormGaveUp) {
            return
          }
          clearTimeout(state.cardFormTimer)
          if (response && response.status && response.status !== "ok") {
            cardUnavailable()
            return
          }
          state.configured = true
          for (const group of $$(".cells[data-loading]")) {
            delete group.dataset.loading
          }
          $("[data-pay-form]").dataset.cardReady = ""
          followCardFields()
          readyToPay()
        },
        formSessionUpdate: onCardUpdate,
      },
      interaction: {
        displayControl: { formatCard: "EMBOSSED", invalidFieldCharacters: "REJECT" },
      },
    })
  }

  function cellOf(role) {
    return $(`[data-cell~="${role}"]`)
  }

  function fieldError(role, shown) {
    $(`[data-error-for="${ERROR_FOR[role] ?? role}"]`).hidden = !shown
    const cell = cellOf(role)
    const roles = cell.dataset.cell.split(" ")
    const invalid = roles.some((r) => !$(`[data-error-for="${ERROR_FOR[r] ?? r}"]`).hidden)
    if (invalid) {
      cell.dataset.invalid = ""
    } else {
      delete cell.dataset.invalid
    }
  }

  function followCardFields() {
    const session = window.PaymentSession
    const validity = {}
    session.onFocus(FIELDS, (_, field) => {
      cellOf(roleOf(field)).dataset.focus = ""
    })
    session.onBlur(FIELDS, (_, field) => {
      const role = roleOf(field)
      delete cellOf(role).dataset.focus
      const result = validity[role]
      if (result && !result.isValid) {
        fieldError(role, true)
      }
    })
    session.onValidityChange(FIELDS, (selector, result) => {
      const role = ROLES.find((r) => CARD_FIELDS[r] === selector)
      if (!role) {
        return
      }
      validity[role] = result
      if (result.isValid) {
        fieldError(role, false)
      }
    })
    session.onCardTypeChange((_, result) => {
      showBrand(result.status === "SUPPORTED" ? (BRAND_OF[result.brand] ?? result.brand?.toLowerCase()) : "")
    })
    cycleBrands()
  }

  function showBrand(id) {
    const brands = $("[data-brands]")
    if (!brands) {
      return
    }
    const match = id ? brands.querySelector(`[data-brand="${CSS.escape(id)}"]`) : null
    for (const brand of brands.children) {
      delete brand.dataset.match
    }
    if (match) {
      match.dataset.match = ""
      brands.dataset.detected = ""
    } else {
      delete brands.dataset.detected
    }
  }

  function cycleBrands() {
    const brands = $("[data-brands]")
    const extra = brands ? [...brands.children].slice(3) : []
    if (extra.length < 2) {
      return
    }
    brands.dataset.cycling = ""
    let shown = 0
    extra[shown].dataset.shown = ""
    if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) {
      return
    }
    setInterval(() => {
      delete extra[shown].dataset.shown
      shown = (shown + 1) % extra.length
      extra[shown].dataset.shown = ""
    }, BRAND_CYCLE_MS)
  }

  function clearFieldErrors() {
    for (const role of ROLES) {
      fieldError(role, false)
    }
  }

  function pay(event) {
    event.preventDefault()
    const button = payButton()
    if (button.disabled || !state.configured) {
      return
    }
    button.disabled = true
    button.textContent = t("paying")
    banner()
    clearFieldErrors()
    window.PaymentSession.updateSessionFromForm("card")
  }

  function onCardUpdate(response) {
    if (response.status === "ok") {
      createAttempt()
      return
    }
    if (response.status === "fields_in_error") {
      const fields = Object.keys(response.errors ?? {})
      for (const role of ROLES) {
        if (fields.includes(ERROR_FOR[role] ?? role)) {
          fieldError(role, true)
        }
      }
      readyToPay()
      return
    }
    banner(response.status === "request_timeout" ? t("card_request_timeout") : t("card_request_failed"))
    readyToPay()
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

  function browser() {
    return {
      acceptHeader: data.acceptHeader,
      languageCode: navigator.language || data.lang,
      screenWidth: window.screen.width,
      screenHeight: window.screen.height,
      colorDepth: window.screen.colorDepth,
      timeZoneOffset: new Date().getTimezoneOffset(),
    }
  }

  async function createAttempt() {
    const body = {
      paymentIntentId: data.intentId,
      browser: browser(),
      card: { token: state.token },
      customer: customer(),
    }
    if (state.takeover) {
      body.takeoverAttemptId = state.takeover
    }
    const fingerprint = JSON.stringify([body.card, body.customer, body.takeoverAttemptId ?? null])
    if (state.pending?.fingerprint !== fingerprint) {
      state.pending = { fingerprint, requestId: crypto.randomUUID() }
    }
    body.requestId = state.pending.requestId
    for (let retry = 0; ; retry++) {
      try {
        const attempt = await call("CreateAttempt", body)
        state.takeover = null
        state.pending = null
        own.add(attempt.id)
        startedHere.add(attempt.id)
        follow(attempt)
        return
      } catch (error) {
        if (error.network && retry < NETWORK_RETRIES) {
          await sleep(1000 * (retry + 1))
          continue
        }
        await refused(error)
        return
      }
    }
  }

  async function refused(error) {
    if (error.code === "invalid_argument" || error.reason === "REQUEST_ID_REUSED") {
      state.pending = null
    }
    const active = error.detail("fidraq.checkout.v1.ActiveAttempt")?.attempt
    if (active) {
      watch(active)
      return
    }
    if (error.reason === "ATTEMPTS_EXHAUSTED") {
      show("exhausted")
      return
    }
    if (SESSION_ENDED.has(error.reason)) {
      await refreshCheckout()
      return
    }
    banner(error.message)
    readyToPay()
  }

  function watch(attempt) {
    state.watching = true
    follow(attempt)
  }

  function follow(attempt) {
    state.attempt = attempt
    remember(attempt)
    if (state.watching && OPEN.has(attempt.state)) {
      $("[data-pay-here]").hidden = attempt.state === "STATE_CAPTURING"
      show(attempt.state === "STATE_CAPTURING" ? "confirming" : "in_progress")
      schedulePoll(POLL_MS)
      return
    }
    switch (attempt.state) {
      case "STATE_CREATED":
      case "STATE_PROCESSING":
        $("[data-screen=verifying] [data-cancel]").hidden = attempt.state !== "STATE_PROCESSING"
        show("verifying")
        break
      case "STATE_REQUIRES_ACTION":
        if (returned.has(attempt.id)) {
          closeChallenge()
          $("[data-screen=verifying] [data-cancel]").hidden = false
          show("verifying")
        } else {
          challenge(attempt)
        }
        break
      case "STATE_CAPTURING":
        closeChallenge()
        show("confirming")
        break
      case "STATE_SUCCEEDED":
        finish()
        show("paid")
        return
      case "STATE_FAILED":
        finish()
        if (state.watching) {
          startOver()
          return
        }
        $("[data-failure]").textContent = t(`failure_${attempt.failureCode}`)
        show("failed")
        return
      default:
        finish()
        if (state.watching) {
          startOver()
          return
        }
        ended()
        return
    }
    schedulePoll(POLL_MS)
  }

  function finish() {
    stopPolling()
    closeChallenge()
  }

  async function ended() {
    const open = await refreshCheckout()
    if (open) {
      show("ended")
    }
  }

  async function refreshCheckout() {
    let checkout
    try {
      checkout = await call("GetCheckout", { checkoutSessionId: data.sessionId })
    } catch (error) {
      banner(error.message)
      return false
    }
    switch (checkout.state) {
      case "STATE_COMPLETE":
        show("paid")
        return false
      case "STATE_EXPIRED":
        show("session_expired")
        return false
      case "STATE_CANCELED":
        show("session_canceled")
        return false
    }
    if (checkout.activeAttempt && checkout.activeAttempt.id !== state.attempt?.id) {
      if (own.has(checkout.activeAttempt.id)) {
        follow(checkout.activeAttempt)
      } else {
        watch(checkout.activeAttempt)
      }
      return false
    }
    return true
  }

  function challenge(attempt) {
    show("challenge")
    $("[data-restart]").hidden = startedHere.has(attempt.id)
    const host = $("[data-challenge]")
    if (host.dataset.attempt === attempt.id) {
      return
    }
    host.replaceChildren()
    host.dataset.attempt = attempt.id
    const name = `challenge-${attempt.id}`
    const frame = document.createElement("iframe")
    frame.name = name
    frame.title = t("challenge_title")
    host.append(frame)
    const action = attempt.nextAction ?? {}
    if (action.formPost) {
      const form = document.createElement("form")
      form.method = "POST"
      form.action = action.formPost.url
      form.target = name
      for (const [key, value] of Object.entries(action.formPost.fields ?? {})) {
        const input = document.createElement("input")
        input.type = "hidden"
        input.name = key
        input.value = value
        form.append(input)
      }
      host.append(form)
      form.submit()
      form.remove()
    } else if (action.redirect) {
      frame.src = action.redirect.url
    }
  }

  function closeChallenge() {
    const host = $("[data-challenge]")
    host.replaceChildren()
    delete host.dataset.attempt
  }

  function stopPolling() {
    clearTimeout(state.pollTimer)
    state.pollTimer = 0
  }

  function schedulePoll(ms) {
    stopPolling()
    state.pollTimer = setTimeout(poll, ms)
  }

  async function callFor(current, method) {
    try {
      const next = await call(method, { attemptId: current.id })
      return state.attempt?.id === current.id ? next : null
    } catch (error) {
      if (state.attempt?.id !== current.id) {
        return null
      }
      throw error
    }
  }

  async function poll() {
    const current = state.attempt
    if (!current || !OPEN.has(current.state)) {
      return
    }
    let next
    try {
      if (needsContinue(current) && Date.now() - state.lastContinue >= CONTINUE_MS) {
        state.lastContinue = Date.now()
        next = await callFor(current, "ContinueAttempt")
      } else {
        next = await callFor(current, "GetAttempt")
      }
    } catch (error) {
      if (!error.network && error.reason !== "RATE_LIMITED") {
        banner(error.message)
      }
      schedulePoll(SLOW_POLL_MS)
      return
    }
    if (!next) {
      return
    }
    banner()
    if (next.state === current.state) {
      state.attempt = next
      schedulePoll(POLL_MS)
      return
    }
    follow(next)
  }

  function needsContinue(attempt) {
    if (state.watching) {
      return false
    }
    return attempt.state === "STATE_PROCESSING" || (attempt.state === "STATE_REQUIRES_ACTION" && returned.has(attempt.id))
  }

  async function refreshAttempt() {
    const current = state.attempt
    if (!current) {
      return
    }
    let next
    try {
      next = await callFor(current, "GetAttempt")
    } catch {
      schedulePoll(POLL_MS)
      return
    }
    if (next) {
      follow(next)
    }
  }

  function attemptActions(disabled) {
    for (const button of $$("[data-cancel], [data-restart], [data-pay-here]")) {
      button.disabled = disabled
    }
  }

  async function cancel() {
    const current = state.attempt
    if (!current) {
      return
    }
    stopPolling()
    attemptActions(true)
    try {
      const next = await callFor(current, "CancelAttempt")
      if (next) {
        follow(next)
      }
    } catch (error) {
      banner(error.message)
      schedulePoll(POLL_MS)
    } finally {
      attemptActions(false)
    }
  }

  function payHere() {
    const current = state.attempt
    if (!current || current.state === "STATE_CAPTURING") {
      return
    }
    state.watching = false
    state.takeover = current.id
    state.attempt = null
    state.pending = null
    finish()
    openForm()
  }

  function wait() {
    $("[data-screen=in_progress] .actions").hidden = true
    $("[data-waiting]").hidden = false
  }

  function onReturn(event) {
    if (event.origin !== location.origin) {
      return
    }
    const message = event.data
    if (message?.type === "fidraq:attempt-returned" && message.attemptId === state.attempt?.id) {
      returned.add(message.attemptId)
      state.lastContinue = 0
      refreshAttempt()
    }
  }

  function start() {
    const button = payButton()
    button.dataset.label = button.textContent
    $("[data-pay-form]").addEventListener("submit", pay)
    for (const element of $$("[data-cancel]")) {
      element.addEventListener("click", cancel)
    }
    for (const element of $$("[data-retry]")) {
      element.addEventListener("click", startOver)
    }
    $("[data-pay-here]").addEventListener("click", payHere)
    $("[data-restart]").addEventListener("click", payHere)
    $("[data-wait]").addEventListener("click", wait)
    window.addEventListener("message", onReturn)

    const attempt = data.screen === "attempt" ? data.attempt : null
    if (attempt) {
      if (OPEN.has(attempt.state) && !own.has(attempt.id)) {
        watch(attempt)
      } else {
        follow(attempt)
      }
      return
    }
    if (data.screen === "pay") {
      openForm()
    }
  }

  start()
})()

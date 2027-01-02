(() => {
  "use strict"

  const data = JSON.parse(document.getElementById("element-data").textContent)
  const API = "/fidraq.checkout.v1.CheckoutService/"
  const CHANNEL = "fidraq.v1"
  const POLL_MS = 2000
  const SLOW_POLL_MS = 6000
  const CONTINUE_MS = 5000
  const NETWORK_RETRIES = 2
  const CLAIM_WAIT_MS = 1000
  const CALL_LIMIT_MS = 35000
  const HELLO_MS = 250
  const FOCUS_CHECK_MS = 100
  const HELLO_LIMIT = 120
  const CARD_FORM_IDLE_MS = 20000
  const CARD_FORM_LIMIT_MS = 90000
  const DEVICE_CHECK_LIMIT_MS = 10000
  const TRANSPORT_FAILURES = [408, 502, 503, 504]
  const OPEN = new Set(["CREATED", "REQUIRES_ACTION", "PROCESSING", "CAPTURING"])
  const KEY_REFUSED = {
    PUBLISHABLE_KEY_REQUIRED: "publishable_key_invalid",
    PUBLISHABLE_KEY_INVALID: "publishable_key_invalid",
    PUBLISHABLE_KEY_WRONG_MODE: "publishable_key_wrong_mode",
  }
  const SESSION_ENDED = new Set(["SESSION_EXPIRED", "SESSION_CANCELED", "SESSION_COMPLETE", "INTENT_PAID", "INTENT_CANCELED"])
  const ROLES = ["number", "expiryMonth", "expiryYear", "securityCode"]
  const ERROR_KEY = { number: "number", expiryMonth: "expiry", expiryYear: "expiry", securityCode: "cvc" }
  const ERROR_TEXT = { number: "invalid_card_number", expiry: "invalid_expiry_date", cvc: "invalid_security_code" }
  const CUSTOMER_FIELDS = ["customer_details.name", "customer_details.email", "customer_details.phone"]
  const INPUTS = { number: "card-number", expiryMonth: "expiry-month", expiryYear: "expiry-year", securityCode: "security-code" }
  const APPEARANCE = {
    colorPrimary: "--fidraq-color-primary",
    colorBackground: "--fidraq-color-background",
    colorText: "--fidraq-color-text",
    colorDanger: "--fidraq-color-danger",
    fontFamily: "--fidraq-font-family",
    fontSizeBase: "--fidraq-font-size-base",
    spacingUnit: "--fidraq-spacing-unit",
    borderRadius: "--fidraq-border-radius",
  }

  const $ = (selector, root = document) => root.querySelector(selector)
  const $$ = (selector, root = document) => Array.from(root.querySelectorAll(selector))
  const t = (key) => data.text[key] ?? data.text.error_generic
  const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))

  const state = {
    parent: null,
    secret: "",
    key: "",
    refused: false,
    checkout: null,
    card: null,
    cardReady: false,
    wanted: null,
    attempt: null,
    watching: false,
    takeover: null,
    pending: null,
    pollTimer: 0,
    lastContinue: 0,
    checking: null,
    canceling: null,
    confirming: null,
    customer: {},
    validity: {},
    awaiting: new Set(),
  }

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

  function offline() {
    return new ApiError({ code: "unavailable", reason: "", message: t("error_offline"), details: [], network: true })
  }

  async function call(method, body) {
    let limit
    const late = new Promise((_, reject) => {
      limit = setTimeout(() => reject(offline()), CALL_LIMIT_MS)
    })
    try {
      return await Promise.race([ask(method, body), late])
    } finally {
      clearTimeout(limit)
    }
  }

  async function ask(method, body) {
    let response
    try {
      response = await fetch(API + method, {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          "Connect-Protocol-Version": "1",
          "Accept-Language": data.lang,
          Authorization: `Bearer ${state.secret}`,
          "Fidraq-Publishable-Key": state.key,
        },
        body: JSON.stringify(body),
        credentials: "omit",
        cache: "no-store",
      })
    } catch {
      throw offline()
    }
    const payload = await response.json().catch(() => (response.ok ? null : {}))
    if (!payload) {
      throw offline()
    }
    if (response.ok) {
      return payload
    }
    if (payload.code === undefined && TRANSPORT_FAILURES.includes(response.status)) {
      throw offline()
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
  const checkedDevices = new Set()
  const claimed = new Set()

  function claim(attemptId) {
    if (claimed.has(attemptId) || !navigator.locks) {
      return Promise.resolve(true)
    }
    return new Promise((resolve) => {
      const wait = new AbortController()
      setTimeout(() => wait.abort(), CLAIM_WAIT_MS)
      const keep = () => {
        claimed.add(attemptId)
        resolve(true)
        return new Promise(() => {})
      }
      navigator.locks.request(`fidraq.attempt.${attemptId}`, { signal: wait.signal }, keep).catch((error) => resolve(error.name !== "AbortError"))
    })
  }

  function post(message) {
    if (state.parent) {
      window.parent.postMessage({ fidraq: CHANNEL, ...message }, state.parent)
    }
  }

  function emit(status, extra = {}) {
    post({ type: "change", status, ...extra })
  }

  function errorOf(code, message, field) {
    return field ? { code, message, field } : { code, message }
  }

  function settle(result) {
    const pending = state.confirming
    state.confirming = null
    if (result.type !== "success") {
      busy(false)
    }
    if (pending) {
      post({ type: "result", id: pending, result })
    }
  }

  const scripts = new Map()

  function loadScript(src) {
    if (!scripts.has(src)) {
      scripts.set(
        src,
        new Promise((resolve, reject) => {
          const script = document.createElement("script")
          script.src = src
          script.onload = () => resolve(undefined)
          script.onerror = () => reject(new Error("the card form script did not load"))
          document.head.append(script)
        }),
      )
    }
    return scripts.get(src)
  }

  function watchLoading() {
    let fail = () => {}
    const stalled = new Promise((_, reject) => {
      fail = () => reject(new Error("the card form stopped loading"))
    })
    let idle = setTimeout(fail, CARD_FORM_IDLE_MS)
    const limit = setTimeout(fail, CARD_FORM_LIMIT_MS)
    const progress = () => {
      clearTimeout(idle)
      idle = setTimeout(fail, CARD_FORM_IDLE_MS)
    }
    const seen = new WeakSet()
    const frames = new MutationObserver(() => {
      for (const frame of document.querySelectorAll("iframe")) {
        if (!seen.has(frame)) {
          seen.add(frame)
          progress()
          frame.addEventListener("load", progress, { once: true })
        }
      }
    })
    frames.observe(document.body, { childList: true, subtree: true })
    return {
      progress,
      until(work) {
        return Promise.race([work, stalled])
      },
      stop() {
        clearTimeout(idle)
        clearTimeout(limit)
        frames.disconnect()
      },
    }
  }

  const drivers = {
    mpgsHostedSession: {
      async load(config, ui) {
        const session = config.sessionId
        if (!config.scriptUrl || !session) {
          throw new Error("the gateway sent no card form")
        }
        const loading = watchLoading()
        try {
          await loading.until(loadScript(config.scriptUrl))
          loading.progress()
          return await loading.until(this.start(session, ui))
        } finally {
          loading.stop()
        }
      },
      async start(session, ui) {
        const gateway = window.PaymentSession
        if (typeof gateway === "undefined") {
          throw new Error("the card form script did not start")
        }
        const selectors = {
          number: "#card-number",
          expiryMonth: "#expiry-month",
          expiryYear: "#expiry-year",
          securityCode: "#security-code",
        }
        const fields = ROLES.map((role) => `card.${role}`)
        const roleOf = (field) => ROLES.find((role) => field === role || field === `card.${role}` || field === selectors[role])
        const moveTo = (role) => {
          const frame = document.getElementById(selectors[role])
          if (frame instanceof HTMLIFrameElement) {
            frame.focus()
          }
          gateway.setFocus(`card.${role}`)
        }
        let updated = null
        pinSizes()
        await new Promise((resolve, reject) => {
          gateway.configure({
            session,
            fields: { card: selectors },
            frameEmbeddingMitigation: ["javascript"],
            callbacks: {
              initialized(response) {
                if (response?.status && response.status !== "ok") {
                  reject(new Error("the card form did not start"))
                  return
                }
                resolve(undefined)
              },
              formSessionUpdate(response) {
                const done = updated
                updated = null
                if (!done) {
                  return
                }
                if (response.status === "ok") {
                  if (!response.sourceOfFunds?.provided?.card?.securityCode) {
                    done({ ok: false, fields: ["securityCode"] })
                    return
                  }
                  done({ ok: true, token: session })
                  return
                }
                if (response.status === "fields_in_error") {
                  const named = Object.keys(response.errors ?? {})
                  done({ ok: false, fields: ROLES.filter((role) => named.includes(role === "number" ? "cardNumber" : role)) })
                  return
                }
                done({ ok: false, fields: [], message: t(response.status === "request_timeout" ? "card_request_timeout" : "card_request_failed") })
              },
            },
            interaction: { displayControl: { formatCard: "EMBOSSED", invalidFieldCharacters: "REJECT" } },
          })
        })
        if (typeof gateway.setLocale === "function") {
          gateway.setLocale(data.lang)
        }
        const cursor = () => ROLES.find((role) => document.activeElement === document.getElementById(selectors[role]))
        gateway.onFocus(fields, ui.moved)
        gateway.onBlur(fields, ui.moved)
        const verdictOf = (result) => ({
          valid: result.isValid,
          empty: result.errorReason === "EMPTY",
          pending: result.errorReason === "AWAITING_SERVER_RESPONSE",
        })
        gateway.onValidityChange(fields, (field, result) => {
          const role = roleOf(field)
          if (!role) {
            return
          }
          ui.validity(role, verdictOf(result))
        })
        gateway.onEmptinessChange(["card.securityCode"], (_, result) => {
          if (!result.isEmpty) {
            ui.typed("securityCode")
          }
        })
        gateway.onCardTypeChange((_, result) => {
          ui.brand(result.status === "SUPPORTED" ? brandOf(result.brand) : "")
        })
        return {
          tokenize() {
            return new Promise((resolve) => {
              updated = resolve
              gateway.updateSessionFromForm("card")
            })
          },
          focus(role) {
            moveTo(role ?? "number")
          },
          cursor,
          left(role) {
            gateway.validate("card", (results) => {
              const result = results?.card?.[role]
              if (result) {
                ui.settled(role, verdictOf(result))
              }
            })
          },
        }
      },
    },
  }

  function brandOf(gatewayBrand) {
    const known = { AMEX: "amex", CHINA_UNIONPAY: "unionpay", DINERS_CLUB: "diners_club" }
    return known[gatewayBrand] ?? String(gatewayBrand ?? "").toLowerCase()
  }

  function cellOf(role) {
    return $(`[data-cell~="${role}"]`)
  }

  let focusWatch = 0
  let lit = ""
  let inside = false

  function showFocus() {
    const here = document.hasFocus()
    if (here && !focusWatch) {
      focusWatch = setInterval(showFocus, FOCUS_CHECK_MS)
    } else if (!here) {
      clearInterval(focusWatch)
      focusWatch = 0
    }
    const role = (here && state.card?.cursor()) || ""
    if (role !== lit) {
      const left = lit
      lit = role
      for (const cell of $$("[data-cell]")) {
        if (role && cell === cellOf(role)) {
          cell.dataset.focus = role
        } else {
          delete cell.dataset.focus
        }
      }
      if (left) {
        state.card.left(left)
      }
    }
    if (here !== inside) {
      inside = here
      post({ type: here ? "focus" : "blur" })
    }
  }

  function watchEarlyFocus() {
    const placeholderOf = (target) => ROLES.find((role) => target === document.getElementById(INPUTS[role])) ?? null
    document.addEventListener("focusin", (event) => {
      if (!state.cardReady) {
        state.wanted = placeholderOf(event.target)
      }
    })
    document.addEventListener("pointerdown", (event) => {
      if (!placeholderOf(event.target)) {
        state.wanted = null
      }
    })
    window.addEventListener("blur", () => {
      state.wanted = null
    })
  }

  function watchFocus() {
    document.addEventListener("focusin", showFocus)
    window.addEventListener("focus", showFocus)
    window.addEventListener("blur", showFocus)
  }

  const ui = {
    moved: showFocus,
    settled(role, verdict) {
      if (verdict.pending) {
        state.awaiting.add(role)
      } else if (!verdict.valid && !verdict.empty && lit !== role) {
        showError(role, true)
      }
    },
    validity(role, result) {
      state.validity[role] = result
      if (result.valid) {
        state.awaiting.delete(role)
        showError(role, false)
      } else if (!result.pending && state.awaiting.delete(role)) {
        ui.settled(role, result)
      }
      postComplete()
    },
    typed(role) {
      showError(role, false)
    },
    brand(id) {
      state.brand = id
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
      if (brands.dataset.cycling !== undefined) {
        for (const brand of [...brands.children].slice(3)) {
          delete brand.dataset.shown
        }
        const slot = match && [...brands.children].indexOf(match) >= 3 ? match : brands.children[3]
        slot.dataset.shown = ""
      }
    },
  }

  const ATOM = "[\\p{L}\\p{M}\\p{N}!#$%&'*+/=?^_`{|}~-]+"
  const LABEL = "[\\p{L}\\p{M}\\p{N}-]+"
  const EMAIL = new RegExp(`^${ATOM}(\\.${ATOM})*@${LABEL}(\\.${LABEL})+$`, "u")
  const INTERNATIONAL = /^\+[1-9][0-9]{6,14}$/
  const LOCAL = /^[0-9]{6,15}$/
  const NEEDED = { name: "need_name", email: "need_email", phone: "need_phone" }

  function plainPhone(value) {
    return value
      .replace(/[٠-٩]/g, (d) => String(d.charCodeAt(0) - 0x0660))
      .replace(/[۰-۹]/g, (d) => String(d.charCodeAt(0) - 0x06f0))
      .replace(/[\s\-().؜‎‏‪-‮⁦-⁩]/g, "")
      .replace(/^00/, "+")
  }

  function countrySelect() {
    return $('select[name="phone_country"]')
  }

  function withCountryCode(value) {
    const option = countrySelect()?.selectedOptions[0]
    if (!option || plainPhone(value).startsWith("+")) {
      return value
    }
    return `+${option.dataset.dial} ${value}`
  }

  function phoneLooksRight(value) {
    const phone = plainPhone(withCountryCode(value))
    return phone.startsWith("+") ? INTERNATIONAL.test(phone) : LOCAL.test(phone)
  }

  function contactInputs() {
    return $$(".field input[name]:not([data-locked])")
  }

  function problemOf(input) {
    const value = input.value.trim()
    if (value === "") {
      return input.required ? NEEDED[input.name] : ""
    }
    if (input.name === "email" && (!EMAIL.test(value) || value.length > 320)) {
      return "bad_email"
    }
    if (input.name === "phone" && !phoneLooksRight(value)) {
      return "bad_phone"
    }
    return ""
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

  function contactComplete() {
    return contactInputs().every((input) => problemOf(input) === "")
  }

  function postComplete() {
    post({ type: "complete", complete: ROLES.every((r) => state.validity[r]?.valid) && contactComplete() })
  }

  function checkContact() {
    let first = null
    for (const input of contactInputs()) {
      const key = problemOf(input)
      say(input, key ? t(key) : "")
      if (key && !first) {
        first = input
      }
    }
    return first
  }

  function contactDetails() {
    const out = {}
    for (const input of contactInputs()) {
      const value = input.value.trim()
      if (value !== "") {
        out[input.name] = input.name === "phone" ? withCountryCode(value) : value
      }
    }
    return out
  }

  function busy(on) {
    document.body.toggleAttribute("data-busy", on)
    for (const input of contactInputs()) {
      input.readOnly = on
    }
    const country = countrySelect()
    if (country && !$('input[name="phone"][data-locked]')) {
      country.disabled = on
    }
  }

  function watchContact() {
    for (const input of contactInputs()) {
      input.addEventListener("blur", () => {
        if (input.value.trim() !== "" && input.dataset.refused !== input.value) {
          const key = problemOf(input)
          say(input, key ? t(key) : "")
        }
      })
      input.addEventListener("input", () => {
        if (input.getAttribute("aria-invalid") === "true" && (input.value.trim() === "" || problemOf(input) === "")) {
          say(input, "")
        }
        postComplete()
      })
    }
  }

  let phonePicker = false

  function loadPhonePicker() {
    if (phonePicker || !data.phoneScript) {
      return
    }
    phonePicker = true
    loadScript(data.phoneScript).catch(() => {})
  }

  function watchPhonePicker() {
    if (!data.phoneScript) {
      return
    }
    if (document.readyState === "complete") {
      loadPhonePicker()
      return
    }
    window.addEventListener("load", loadPhonePicker, { once: true })
    for (const name of ["pointerdown", "focus", "keydown"]) {
      countrySelect()?.addEventListener(name, loadPhonePicker, { once: true })
    }
    $('input[name="phone"]:not([data-locked])')?.addEventListener("input", loadPhonePicker, { once: true })
  }

  const shownErrors = {}

  function showError(role, on) {
    const key = ERROR_KEY[role]
    const roles = (shownErrors[key] ??= new Set())
    if (on) {
      roles.add(role)
    } else {
      roles.delete(role)
    }
    $(`[data-error-for="${key}"]`).hidden = roles.size === 0
    const input = document.getElementById(INPUTS[role])
    if (input) {
      input.style.color = on ? getComputedStyle(document.documentElement).getPropertyValue("--fidraq-color-danger").trim() : ""
    }
    const cell = cellOf(role)
    if (cell.dataset.cell.split(" ").some((r) => shownErrors[ERROR_KEY[r]]?.has(r))) {
      cell.dataset.invalid = ""
    } else {
      delete cell.dataset.invalid
    }
  }

  function pinSizes() {
    const fit = (host) => {
      const box = host.parentElement.getBoundingClientRect()
      const width = `${Math.floor(box.width)}px`
      const height = `${Math.floor(box.height)}px`
      if (host.style.width !== width) {
        host.style.width = width
      }
      if (host.style.height !== height) {
        host.style.height = height
      }
    }
    const hosts = Object.values(INPUTS).map((id) => document.getElementById(id))
    const observer = new ResizeObserver((entries) => {
      for (const entry of entries) {
        fit(entry.target.querySelector("input"))
      }
    })
    for (const host of hosts) {
      fit(host)
      observer.observe(host.parentElement)
    }
  }

  function compact(on) {
    document.documentElement.toggleAttribute("data-compact", on === true)
  }

  function challengeText() {
    return { title: t("challenge_title"), close: t("challenge_close") }
  }

  function clearErrors() {
    for (const role of ROLES) {
      showError(role, false)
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
      if (state.brand) {
        return
      }
      for (const brand of extra) {
        delete brand.dataset.shown
      }
      shown = (shown + 1) % extra.length
      extra[shown].dataset.shown = ""
    }, 2500)
  }

  function cardUnavailable(message) {
    $("[data-card-unavailable]").hidden = false
    if (message) {
      $("[data-card-unavailable]").textContent = message
    }
    emit("unavailable", { error: errorOf("card_form_unavailable", message ?? t("card_unavailable")) })
  }

  function prepareCard() {
    return call("PrepareMethod", { checkoutSessionId: data.sessionId, method: "CARD" })
  }

  async function openCard(prepared, checked) {
    if (state.card) {
      return
    }
    const [prepare] = await Promise.allSettled([prepared, checked])
    if (state.checkout?.state !== "OPEN") {
      return
    }
    if (prepare.status === "rejected") {
      if (SESSION_ENDED.has(prepare.reason.reason)) {
        await refreshCheckout()
        return
      }
      cardUnavailable(prepare.reason.message)
      return
    }
    const config = prepare.value
    const [name, form] = Object.entries(config.card ?? {}).find(([key]) => Object.hasOwn(drivers, key)) ?? []
    if (!form) {
      cardUnavailable()
      return
    }
    try {
      state.card = await drivers[name].load(form, ui)
    } catch {
      cardUnavailable()
      return
    }
    for (const group of $$(".cells[data-loading]")) {
      delete group.dataset.loading
    }
    document.body.dataset.cardReady = ""
    state.cardReady = true
    if (state.wanted && document.hasFocus()) {
      state.card.focus(state.wanted)
    }
    state.wanted = null
    cycleBrands()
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

  function cleanCustomer(input) {
    const out = {}
    for (const name of ["name", "phone", "email"]) {
      const value = typeof input?.[name] === "string" ? input[name].trim() : ""
      if (value !== "") {
        out[name] = value
      }
    }
    return out
  }

  async function confirm(id, options) {
    if (state.confirming) {
      post({ type: "result", id, result: { type: "error", error: errorOf("confirm_in_progress", t("error_generic")) } })
      return
    }
    state.confirming = id
    if (!state.cardReady) {
      settle({ type: "error", error: errorOf("card_form_unavailable", t("card_unavailable")) })
      return
    }
    const wrong = checkContact()
    if (wrong) {
      wrong.focus()
      settle({ type: "error", error: errorOf("customer_invalid", t(problemOf(wrong)), wrong.name) })
      return
    }
    if (options?.takeOver && state.attempt && state.watching) {
      state.takeover = state.attempt.id
      state.watching = false
      state.attempt = null
      stopPolling()
    }
    state.customer = { ...cleanCustomer(options?.customer), ...contactDetails() }
    busy(true)
    clearErrors()
    const tokenized = await state.card.tokenize()
    if (!tokenized.ok) {
      for (const role of tokenized.fields) {
        showError(role, true)
      }
      const first = tokenized.fields[0]
      if (first) {
        settle({ type: "error", error: errorOf("card_invalid", t(ERROR_TEXT[ERROR_KEY[first]]), ERROR_KEY[first]) })
        state.card.focus(first)
      } else {
        settle({ type: "error", error: errorOf("card_form_failed", tokenized.message) })
      }
      return
    }
    emit("processing")
    await createAttempt(tokenized.token)
  }

  async function createAttempt(token) {
    const body = {
      paymentIntentId: data.intentId,
      browser: browser(),
      card: { token },
      customerDetails: state.customer,
    }
    if (state.takeover) {
      body.takeoverAttemptId = state.takeover
    }
    const fingerprint = JSON.stringify([body.card, body.customerDetails, body.takeoverAttemptId ?? null])
    if (state.pending?.fingerprint !== fingerprint) {
      state.pending = { fingerprint, idempotencyKey: crypto.randomUUID() }
    }
    body.idempotencyKey = state.pending.idempotencyKey
    for (let retry = 0; ; retry++) {
      try {
        const attempt = await call("CreateAttempt", body)
        state.takeover = null
        state.pending = null
        own.add(attempt.id)
        claim(attempt.id)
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
    if (error.code === "invalid_argument" || error.reason === "IDEMPOTENCY_KEY_REUSED") {
      state.pending = null
    }
    const violation = error.detail("google.rpc.BadRequest")?.fieldViolations?.find((v) => CUSTOMER_FIELDS.includes(v.field))
    if (violation) {
      const field = violation.field.slice("customer_details.".length)
      const message = violation.localizedMessage?.message ?? error.message
      const input = $(`.field input[name="${field}"]:not([data-locked])`)
      const failure = errorOf("customer_invalid", message, field)
      emit("open", input ? {} : { error: failure })
      settle({ type: "error", error: failure })
      if (input) {
        say(input, message)
        input.dataset.refused = input.value
        input.focus()
      }
      return
    }
    const active = error.detail("fidraq.checkout.v1.ActiveAttempt")?.attempt
    if (active) {
      watch(active)
      settle({ type: "error", error: errorOf("payment_in_progress", t("in_progress_body")) })
      return
    }
    if (error.reason === "ATTEMPTS_EXHAUSTED") {
      emit("exhausted")
      settle({ type: "error", error: errorOf("attempts_exhausted", error.message) })
      return
    }
    if (SESSION_ENDED.has(error.reason)) {
      await refreshCheckout()
      settle({ type: "error", error: errorOf("session_ended", error.message) })
      return
    }
    emit("open", { error: errorOf(error.network ? "network" : "api_error", error.message) })
    settle({ type: "error", error: errorOf(error.network ? "network" : "api_error", error.message) })
  }

  function watch(attempt) {
    state.watching = true
    follow(attempt)
  }

  function follow(attempt) {
    state.attempt = attempt
    if (state.watching && OPEN.has(attempt.state)) {
      emit("in_progress_elsewhere", { capturing: attempt.state === "CAPTURING" })
      schedulePoll(POLL_MS)
      return
    }
    switch (attempt.state) {
      case "CREATED":
      case "PROCESSING":
        post({ type: "challenge_close" })
        emit("processing", { cancelable: attempt.state === "PROCESSING" })
        break
      case "REQUIRES_ACTION":
        if (attempt.nextAction?.deviceCheck) {
          emit("processing", { cancelable: true })
          checkDevice(attempt)
          return
        }
        if (returned.has(attempt.id)) {
          post({ type: "challenge_close" })
          emit("processing", { cancelable: true })
        } else {
          emit("requires_action")
          post({ type: "challenge", attemptId: attempt.id, action: attempt.nextAction ?? {}, text: challengeText() })
        }
        break
      case "CAPTURING":
        post({ type: "challenge_close" })
        emit("confirming")
        break
      case "SUCCEEDED":
        finish()
        emit("succeeded")
        settle({ type: "success" })
        return
      case "FAILED": {
        finish()
        const wasWatching = state.watching
        state.watching = false
        state.attempt = null
        if (wasWatching) {
          emit("open")
          return
        }
        const error = errorOf("card_declined", t(`failure_${attempt.failureCode}`))
        emit("failed", { error })
        settle({ type: "error", error })
        return
      }
      default: {
        finish()
        const wasWatching = state.watching
        state.watching = false
        state.attempt = null
        if (wasWatching) {
          emit("open")
          return
        }
        endedAttempt()
        return
      }
    }
    schedulePoll(POLL_MS)
  }

  async function checkDevice(attempt) {
    if (state.checking === attempt.id) {
      return
    }
    state.checking = attempt.id
    let next = null
    try {
      if (!checkedDevices.has(attempt.id)) {
        await runDeviceCheck(attempt.nextAction.deviceCheck)
        checkedDevices.add(attempt.id)
      }
      if (state.attempt?.id === attempt.id && state.canceling !== attempt.id) {
        next = await callFor(attempt, "ContinueAttempt")
      }
    } catch {
      schedulePoll(SLOW_POLL_MS)
      return
    } finally {
      state.checking = null
    }
    if (!next || state.canceling === attempt.id) {
      return
    }
    if (next.nextAction?.deviceCheck) {
      state.attempt = next
      schedulePoll(POLL_MS)
      return
    }
    follow(next)
  }

  function runDeviceCheck(check) {
    return new Promise((resolve) => {
      let target
      try {
        target = new URL(check.url)
      } catch {
        resolve(undefined)
        return
      }
      if (target.protocol !== "https:") {
        resolve(undefined)
        return
      }
      const name = `fidraq-device-${crypto.randomUUID()}`
      const frame = document.createElement("iframe")
      frame.name = name
      frame.title = ""
      frame.tabIndex = -1
      frame.className = "device-check"
      frame.setAttribute("aria-hidden", "true")
      const form = document.createElement("form")
      form.method = "POST"
      form.action = target.href
      form.target = name
      form.className = "device-check"
      for (const [field, value] of Object.entries(check.fields ?? {})) {
        const input = document.createElement("input")
        input.type = "hidden"
        input.name = field
        input.value = String(value)
        form.append(input)
      }
      let loads = 0
      const done = () => {
        clearTimeout(limit)
        frame.remove()
        form.remove()
        resolve(undefined)
      }
      const limit = setTimeout(done, waitLimitMs(check.waitLimit))
      frame.addEventListener("load", () => {
        try {
          if (frame.contentWindow.location.href === "about:blank") {
            return
          }
        } catch {}
        loads++
        if (loads >= 2) {
          done()
        }
      })
      document.body.append(frame, form)
      form.submit()
    })
  }

  function waitLimitMs(raw) {
    const seconds = Number.parseFloat(String(raw ?? ""))
    if (!Number.isFinite(seconds) || seconds <= 0) {
      return DEVICE_CHECK_LIMIT_MS
    }
    return Math.min(seconds * 1000, DEVICE_CHECK_LIMIT_MS)
  }

  async function endedAttempt() {
    const error = errorOf("payment_canceled", t("ended_body"))
    if ((await refreshCheckout()) !== false) {
      emit("open", { error })
    }
    settle({ type: "error", error })
  }

  function finish() {
    stopPolling()
    post({ type: "challenge_close" })
  }

  /** @type {(checkout: any) => import("./fidraq").CheckoutSession} */
  function summaryOf(checkout) {
    return {
      id: checkout.checkoutSessionId,
      environment: checkout.testMode ? "TEST" : "LIVE",
      uiMode: checkout.uiMode,
      state: checkout.state,
      amount: checkout.amount,
      currencyCode: checkout.currencyCode,
      description: checkout.description ?? "",
      merchantDisplayName: checkout.merchantDisplayName,
      cardBrands: checkout.cardBrands ?? [],
      customerDetails: checkout.customerDetails ?? {},
      returnUrl: checkout.returnUrl ?? "",
      expireTime: checkout.expireTime,
    }
  }

  async function refreshCheckout() {
    let checkout
    try {
      checkout = await call("GetCheckout", { checkoutSessionId: data.sessionId })
    } catch (error) {
      if (Object.hasOwn(KEY_REFUSED, error.reason)) {
        state.refused = true
        document.body.hidden = true
        post({ type: "refused", reason: KEY_REFUSED[error.reason], message: error.message })
        return false
      }
      emit("error", { error: errorOf(error.network ? "network" : "api_error", error.message) })
      return null
    }
    state.checkout = checkout
    post({ type: "session", session: summaryOf(checkout) })
    switch (checkout.state) {
      case "COMPLETE":
        finish()
        emit("complete")
        settle({ type: "success" })
        return false
      case "EXPIRED":
        finish()
        emit("expired")
        return false
      case "CANCELED":
        finish()
        emit("canceled")
        return false
    }
    if (checkout.activeAttempt && checkout.activeAttempt.id !== state.attempt?.id) {
      if (own.has(checkout.activeAttempt.id) && (await claim(checkout.activeAttempt.id))) {
        follow(checkout.activeAttempt)
      } else {
        watch(checkout.activeAttempt)
      }
      return false
    }
    return true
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

  function needsContinue(attempt) {
    if (state.watching) {
      return false
    }
    if (attempt.state === "REQUIRES_ACTION" && attempt.nextAction?.deviceCheck) {
      return checkedDevices.has(attempt.id)
    }
    return attempt.state === "PROCESSING" || (attempt.state === "REQUIRES_ACTION" && returned.has(attempt.id))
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
        emit("notice", { error: errorOf("api_error", error.message) })
      }
      schedulePoll(SLOW_POLL_MS)
      return
    }
    if (!next) {
      return
    }
    if (next.state === current.state && actionOf(next) === actionOf(current)) {
      state.attempt = next
      schedulePoll(POLL_MS)
      return
    }
    follow(next)
  }

  function actionOf(attempt) {
    const action = attempt.nextAction ?? {}
    return ["deviceCheck", "formPost", "redirect"].find((kind) => action[kind]) ?? ""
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

  async function cancel(id) {
    const current = state.attempt
    if (!current) {
      post({ type: "result", id, result: { type: "success" } })
      return
    }
    stopPolling()
    state.canceling = current.id
    try {
      const next = await callFor(current, "CancelAttempt")
      state.canceling = null
      if (next) {
        follow(next)
      }
      post({ type: "result", id, result: { type: "success" } })
    } catch (error) {
      state.canceling = null
      if (state.attempt?.id === current.id) {
        follow(state.attempt)
      }
      post({ type: "result", id, result: { type: "error", error: errorOf("api_error", error.message) } })
    }
  }

  function onReturned(attemptId) {
    if (attemptId !== state.attempt?.id) {
      return
    }
    returned.add(attemptId)
    state.lastContinue = 0
    refreshAttempt()
  }

  function applyAppearance(appearance) {
    const variables = appearance?.variables ?? {}
    for (const [name, property] of Object.entries(APPEARANCE)) {
      const value = variables[name]
      if (typeof value === "string" && value.length <= 200 && !/[;{}<>]/.test(value)) {
        document.documentElement.style.setProperty(property, value)
      }
    }
  }

  function watchSize() {
    let last = 0
    const report = () => {
      const height = Math.ceil(document.documentElement.getBoundingClientRect().height)
      if (height !== last) {
        last = height
        post({ type: "resize", height })
      }
    }
    new ResizeObserver(report).observe(document.documentElement)
    report()
  }

  async function init(message, origin) {
    if (state.parent) {
      return
    }
    if (typeof message.secret !== "string" || !message.secret.startsWith(`${data.sessionId}_secret_`)) {
      return
    }
    state.parent = origin
    clearInterval(state.hello)
    state.secret = message.secret
    state.key = typeof message.key === "string" ? message.key : ""
    applyAppearance(message.appearance)
    compact(message.compact)
    watchSize()
    const prepared = prepareCard()
    const checked = refreshCheckout()
    const card = openCard(prepared, checked)
    const open = await checked
    await card
    if (state.refused) {
      return
    }
    post({ type: "ready", fields: data.fields })
    if (open && state.cardReady) {
      emit("open")
    }
  }

  window.addEventListener("message", (event) => {
    if (event.source !== window.parent) {
      return
    }
    const message = event.data
    if (!message || message.fidraq !== CHANNEL) {
      return
    }
    if (message.type === "init") {
      init(message, event.origin)
      return
    }
    if (event.origin !== state.parent) {
      return
    }
    switch (message.type) {
      case "confirm":
        confirm(message.id, message.options)
        break
      case "cancel":
        cancel(message.id)
        break
      case "returned":
        onReturned(message.attemptId)
        break
      case "focus":
        if (ROLES.includes(message.role)) {
          state.card?.focus(message.role)
        } else if (contactInputs()[0]) {
          contactInputs()[0].focus()
        } else {
          state.card?.focus()
        }
        break
      case "compact":
        compact(message.compact)
        break
    }
  })
  for (const src of data.scripts) {
    loadScript(src).catch(() => {})
  }
  watchContact()
  watchEarlyFocus()
  watchFocus()
  watchPhonePicker()
  const hello = () => window.parent.postMessage({ fidraq: CHANNEL, type: "hello" }, "*")
  let hellos = 0
  state.hello = setInterval(() => (state.parent || ++hellos > HELLO_LIMIT ? clearInterval(state.hello) : hello()), HELLO_MS)
  hello()
})()

(() => {
  "use strict"

  const CHANNEL = "fidraq.v1"
  const ORIGIN = new URL(/** @type {HTMLScriptElement} */ (document.currentScript).src).origin
  const SECRET = /^(cs_[0-9A-Za-z]{22})_secret_[0-9A-Za-z_-]{20,}$/
  const PUBLISHABLE_KEY = /^pk_(test|live)_[\x21-\x7e]*$/
  const KEY_REFUSALS = ["publishable_key_invalid", "publishable_key_wrong_mode"]
  const LOCALES = ["en", "ar"]
  const READY_LIMIT_MS = 30000
  const COMPACT = window.matchMedia("(max-width: 600px)")
  const PASSING = new Set(["notice", "error"])
  const INSIDE_OUR_FRAME = window.parent !== window && location.origin === ORIGIN
  const VARIABLES = ["colorPrimary", "colorBackground", "colorText", "colorDanger", "fontFamily", "fontSizeBase", "spacingUnit", "borderRadius"]

  const TEXT = {
    en: {
      element_not_mounted: "The payment form is not on the page. Reload the page and try again.",
      element_not_ready: "The payment form did not load. Check your connection and reload the page.",
      element_busy: "Too many tries in a short time. Wait a minute, then reload the page.",
      element_missing: "This payment is no longer available.",
    },
    ar: {
      element_not_mounted: "نموذج الدفع غير موجود في الصفحة. أعد تحميل الصفحة وحاول مرة أخرى.",
      element_not_ready: "لم يكتمل تحميل نموذج الدفع. تحقّق من اتصالك ثم أعد تحميل الصفحة.",
      element_busy: "محاولات كثيرة في وقت قصير. انتظر دقيقة ثم أعد تحميل الصفحة.",
      element_missing: "هذه الدفعة لم تعد متاحة.",
    },
  }

  const REFUSED_HINT = {
    too_many_requests: "Fidraq: the payment element was refused for too many requests from this network or session. It is not a domain problem; wait a minute and load it again.",
    not_found: "Fidraq: the payment element found no such checkout session. Check the client secret.",
    error: "Fidraq: the payment element could not load because of an error on Fidraq's side. Try again in a moment.",
  }

  class FidraqUsageError extends Error {
    constructor(code, message) {
      super(message)
      this.name = "FidraqUsageError"
      this.code = code
    }
  }

  let parentOrigin = null
  if (INSIDE_OUR_FRAME) {
    window.addEventListener("message", (event) => {
      if (event.source === window.parent && event.data?.fidraq === CHANNEL && event.data.type === "init") {
        parentOrigin = event.origin
      }
    })
  }

  function sessionOf(clientSecret) {
    const match = typeof clientSecret === "string" ? SECRET.exec(clientSecret) : null
    if (!match) {
      throw new FidraqUsageError("invalid_client_secret", "clientSecret must be the client_secret of a checkout session.")
    }
    return match[1]
  }

  function keyOf(publishableKey) {
    if (typeof publishableKey === "string" && publishableKey.startsWith("sk_")) {
      throw new FidraqUsageError("invalid_publishable_key", "Fidraq was given a secret key. A secret key must never be in a page: revoke it in the dashboard, then pass your publishable key, which starts with pk_test_ or pk_live_.")
    }
    if (typeof publishableKey !== "string" || !PUBLISHABLE_KEY.test(publishableKey)) {
      throw new FidraqUsageError("invalid_publishable_key", 'Fidraq needs your publishable key as its first argument, like Fidraq("pk_test_..."). Copy it from the API keys page of the dashboard, with no spaces or other characters around it.')
    }
    return publishableKey
  }

  function localeOf(asked) {
    if (LOCALES.includes(asked)) {
      return asked
    }
    const preferred = (navigator.languages ?? [navigator.language]).map((l) => String(l).slice(0, 2).toLowerCase())
    return preferred.find((l) => LOCALES.includes(l)) ?? "en"
  }

  function targetOf(target) {
    const element = typeof target === "string" ? document.querySelector(target) : target
    if (!(element instanceof HTMLElement)) {
      throw new FidraqUsageError("invalid_mount_target", "mount needs a CSS selector or an element that is on the page.")
    }
    return element
  }

  function sameElement(early, source) {
    const url = new URL(early, window.location.href)
    url.searchParams.delete("theme")
    return url.href === new URL(source).href
  }

  function cleanAppearance(appearance) {
    const variables = {}
    for (const name of VARIABLES) {
      const value = appearance?.variables?.[name]
      if (typeof value === "string") {
        variables[name] = value
      }
    }
    return { variables }
  }

  function returnTo(url, sessionId) {
    return url.replaceAll("{CHECKOUT_SESSION_ID}", encodeURIComponent(sessionId))
  }

  function emitter() {
    const handlers = new Map()
    return {
      on(event, handler) {
        if (typeof handler !== "function") {
          throw new FidraqUsageError("invalid_handler", "on needs an event name and a function.")
        }
        const list = handlers.get(event) ?? new Set()
        list.add(handler)
        handlers.set(event, list)
        return () => list.delete(handler)
      },
      emit(event, value) {
        for (const handler of handlers.get(event) ?? []) {
          try {
            handler(value)
          } catch (error) {
            setTimeout(() => {
              throw error
            })
          }
        }
      },
    }
  }

  function frame(src, title) {
    const element = document.createElement("iframe")
    element.src = src
    element.title = title
    element.allow = "payment"
    element.setAttribute("allowtransparency", "true")
    element.style.display = "block"
    element.style.inlineSize = "100%"
    element.style.border = "0"
    element.style.colorScheme = "normal"
    element.style.background = "transparent"
    return element
  }

  function listen(source, handle) {
    const onMessage = (event) => {
      if (event.origin !== ORIGIN || event.source !== source()) {
        return
      }
      const message = event.data
      if (message && message.fidraq === CHANNEL) {
        handle(message)
      }
    }
    window.addEventListener("message", onMessage)
    return () => window.removeEventListener("message", onMessage)
  }

  function send(target, message) {
    target?.postMessage({ fidraq: CHANNEL, ...message }, ORIGIN)
  }

  function failure(code, message) {
    return { type: "error", error: { code, message } }
  }

  function keyRefusal(message) {
    return KEY_REFUSALS.includes(message.reason) && typeof message.message === "string" ? failure(message.reason, message.message) : null
  }

  function refusalHint(message) {
    const refused = keyRefusal(message)
    return refused ? `Fidraq (${refused.error.code}): ${refused.error.message}` : REFUSED_HINT[message.reason]
  }

  function relayedChallenge({ attemptId, action, text, onClose }) {
    /** @type {(attemptId: string) => void} */
    let onReturned = () => {}
    const onMessage = (event) => {
      const message = event.data
      if (event.source !== window.parent || message?.fidraq !== CHANNEL || message.attemptId !== attemptId) {
        return
      }
      if (message.type === "challenge_returned") {
        onReturned(attemptId)
      } else if (message.type === "challenge_dismissed") {
        onClose()
      }
    }
    window.addEventListener("message", onMessage)
    if (!parentOrigin) {
      window.removeEventListener("message", onMessage)
      queueMicrotask(onClose)
      return { attemptId, returned() {}, remove() {} }
    }
    window.parent.postMessage({ fidraq: CHANNEL, type: "challenge", attemptId, action, text }, parentOrigin)
    return {
      attemptId,
      returned(handler) {
        onReturned = handler
      },
      remove() {
        window.removeEventListener("message", onMessage)
        window.parent.postMessage({ fidraq: CHANNEL, type: "challenge_close", attemptId }, parentOrigin)
      },
    }
  }

  function challengeOverlay({ sessionId, attemptId, action, text, onClose }) {
    const previous = { overflow: document.documentElement.style.overflow, focus: document.activeElement }
    const inerted = []
    const overlay = document.createElement("div")
    overlay.setAttribute("role", "dialog")
    overlay.setAttribute("aria-modal", "true")
    overlay.setAttribute("aria-label", text?.title ?? "")
    Object.assign(overlay.style, {
      position: "fixed",
      inset: "0",
      zIndex: "2147483647",
      display: "flex",
      alignItems: "center",
      justifyContent: "center",
      background: "rgb(15 23 42 / 55%)",
      padding: "0",
    })
    const small = window.matchMedia("(max-width: 520px)").matches
    const box = document.createElement("div")
    Object.assign(box.style, {
      position: "relative",
      display: "flex",
      flexDirection: "column",
      inlineSize: small ? "100vw" : "min(500px, 100vw)",
      blockSize: small ? "100dvh" : "min(640px, 100dvh)",
      background: "#ffffff",
      borderRadius: small ? "0" : "12px",
      overflow: "hidden",
      boxShadow: "0 20px 60px rgb(0 0 0 / 30%)",
    })
    const bar = document.createElement("div")
    Object.assign(bar.style, { display: "flex", justifyContent: "flex-end", padding: "6px" })
    const close = document.createElement("button")
    close.type = "button"
    close.textContent = "×"
    close.setAttribute("aria-label", text?.close ?? "")
    Object.assign(close.style, {
      inlineSize: "36px",
      blockSize: "36px",
      border: "0",
      borderRadius: "8px",
      background: "transparent",
      color: "#334155",
      font: "400 26px/1 system-ui, sans-serif",
      cursor: "pointer",
    })
    const challenge = frame(`${ORIGIN}/c/${sessionId}/challenge?attempt=${encodeURIComponent(attemptId)}`, text?.title ?? "")
    challenge.style.flex = "1"
    challenge.style.blockSize = "100%"
    challenge.style.background = "#ffffff"
    bar.append(close)
    box.append(bar, challenge)
    overlay.append(box)
    document.documentElement.style.overflow = "hidden"
    for (const sibling of /** @type {HTMLCollectionOf<HTMLElement>} */ (document.body.children)) {
      if (!sibling.inert) {
        sibling.inert = true
        inerted.push(sibling)
      }
    }
    document.body.append(overlay)
    close.focus()

    let closed = false
    /** @type {(attemptId: string) => void} */
    let onReturned = () => {}
    const stop = listen(
      () => challenge.contentWindow,
      (message) => {
        if (message.type === "hello") {
          send(challenge.contentWindow, { type: "challenge", action })
        } else if (message.type === "returned" && message.attemptId === attemptId) {
          onReturned(attemptId)
        }
      },
    )
    const onKey = (event) => {
      if (event.key === "Escape") {
        dismiss()
      }
    }
    function dismiss() {
      if (!closed) {
        onClose()
      }
    }
    close.addEventListener("click", dismiss)
    document.addEventListener("keydown", onKey)
    return {
      attemptId,
      returned(handler) {
        onReturned = handler
      },
      remove() {
        closed = true
        stop()
        document.removeEventListener("keydown", onKey)
        overlay.remove()
        for (const sibling of inerted) {
          sibling.inert = false
        }
        document.documentElement.style.overflow = previous.overflow
        if (previous.focus instanceof HTMLElement) {
          previous.focus.focus()
        }
      },
    }
  }

  function createCheckout({ publishableKey, clientSecret, appearance, locale }) {
    const sessionId = sessionOf(clientSecret)
    const events = emitter()
    const waiting = new Map()
    /** @type {{ session: import("./fidraq").CheckoutSession | null, status: import("./fidraq").CheckoutStatus }} */
    const checkout = { session: null, status: "loading" }
    let element = null
    let iframe = null
    let stopListening = null
    let overlay = null
    let counter = 0
    let ready = false
    let queued = []
    let readyLimit = 0
    let shown = null
    let waitingForFields = []

    function fieldsKnown(fields) {
      shown = fields
      for (const resolve of waitingForFields) {
        resolve(fields)
      }
      waitingForFields = []
    }

    async function shownFields() {
      while (iframe && !ready && !gaveUp) {
        await new Promise((resolve) => waitingForFields.push(resolve))
      }
      return ready ? shown : null
    }

    function request(type, payload) {
      if (!iframe?.contentWindow) {
        return Promise.resolve(failure("element_not_mounted", TEXT[locale].element_not_mounted))
      }
      if (gaveUp) {
        return Promise.resolve(gaveUp)
      }
      const id = `${Date.now()}-${++counter}`
      return new Promise((resolve) => {
        waiting.set(id, resolve)
        if (ready) {
          send(iframe.contentWindow, { type, id, ...payload })
        } else {
          queued.push({ type, id, ...payload })
        }
      })
    }

    function becomeReady() {
      ready = true
      gaveUp = null
      clearTimeout(readyLimit)
      for (const message of queued) {
        send(iframe.contentWindow, message)
      }
      queued = []
    }

    let gaveUp = null
    function giveUp(refused = {}) {
      if (gaveUp) {
        return
      }
      clearTimeout(readyLimit)
      const text = TEXT[locale]
      const result = keyRefusal(refused) ?? failure("element_not_ready", refused.reason === "too_many_requests" ? text.element_busy : refused.reason === "not_found" ? text.element_missing : text.element_not_ready)
      gaveUp = result
      console.warn(refusalHint(refused) ?? "Fidraq: the payment element did not load. Check that this site is one of the account's payment method domains.")
      for (const message of queued) {
        waiting.get(message.id)?.(result)
        waiting.delete(message.id)
      }
      queued = []
      fieldsKnown(null)
      element?.emit("loaderror", { error: result.error })
    }

    function closeChallenge() {
      overlay?.remove()
      overlay = null
    }

    function openChallenge(message) {
      if (overlay?.attemptId === message.attemptId) {
        return
      }
      closeChallenge()
      const challenge = {
        sessionId,
        attemptId: message.attemptId,
        action: message.action,
        text: message.text,
        onClose: () => {
          closeChallenge()
          request("cancel", {})
        },
      }
      overlay = INSIDE_OUR_FRAME ? relayedChallenge(challenge) : challengeOverlay(challenge)
      overlay.returned((attemptId) => {
        closeChallenge()
        send(iframe?.contentWindow, { type: "returned", attemptId })
      })
    }

    function handle(message) {
      switch (message.type) {
        case "hello":
          send(iframe.contentWindow, { type: "init", secret: clientSecret, key: publishableKey, appearance: cleanAppearance(appearance), compact: COMPACT.matches })
          break
        case "resize":
          if (Number.isFinite(message.height)) {
            iframe.style.blockSize = `${Math.max(0, Math.min(message.height, 2000))}px`
          }
          break
        case "refused":
          giveUp(message)
          break
        case "ready":
          fieldsKnown(Array.isArray(message.fields) ? message.fields.filter((name) => typeof name === "string") : [])
          becomeReady()
          element?.emit("ready", { session: checkout.session })
          break
        case "session":
          checkout.session = message.session
          break
        case "change":
          if (!PASSING.has(message.status)) {
            checkout.status = message.status
          }
          emitChange({ status: message.status, error: message.error ?? null, cancelable: Boolean(message.cancelable), capturing: Boolean(message.capturing), session: checkout.session })
          break
        case "complete":
          element?.emit("change", { complete: Boolean(message.complete) })
          break
        case "focus":
        case "blur":
          element?.emit(message.type, {})
          break
        case "challenge":
          openChallenge(message)
          break
        case "challenge_close":
          closeChallenge()
          break
        case "result": {
          const resolve = waiting.get(message.id)
          waiting.delete(message.id)
          resolve?.(message.result)
          break
        }
      }
    }

    function createPaymentElement() {
      if (element) {
        throw new FidraqUsageError("element_exists", "This checkout already has a payment element. Destroy it before you create another.")
      }
      const own = emitter()
      let destroyed = false
      const self = { emit: own.emit }
      const current = () => !destroyed && element === self
      const unmount = () => {
        if (!current() || !iframe) {
          return
        }
        closeChallenge()
        stopListening?.()
        stopListening = null
        clearTimeout(readyLimit)
        ready = false
        queued = []
        fieldsKnown(null)
        iframe.remove()
        iframe = null
        for (const resolve of waiting.values()) {
          resolve(failure("element_not_mounted", TEXT[locale].element_not_mounted))
        }
        waiting.clear()
      }
      const mount = (target) => {
        if (destroyed) {
          throw new FidraqUsageError("element_destroyed", "This payment element was destroyed. Create a new one with createPaymentElement.")
        }
        if (iframe) {
          throw new FidraqUsageError("element_mounted", "The payment element is already mounted.")
        }
        const host = targetOf(target)
        const source = `${ORIGIN}/c/${sessionId}/element?lang=${locale}`
        const early = host.querySelector(":scope > iframe[data-fidraq-element]")
        const adopted = early && sameElement(early.getAttribute("src"), source)
        if (early && !adopted) {
          early.remove()
        }
        iframe = adopted ? early : frame(source, "")
        iframe.style.blockSize = "0px"
        ready = false
        gaveUp = null
        readyLimit = setTimeout(() => giveUp(), READY_LIMIT_MS)
        const stopFrame = listen(() => iframe?.contentWindow, handle)
        const onCompact = () => send(iframe?.contentWindow, { type: "compact", compact: COMPACT.matches })
        COMPACT.addEventListener("change", onCompact)
        stopListening = () => {
          stopFrame()
          COMPACT.removeEventListener("change", onCompact)
        }
        if (!adopted) {
          host.append(iframe)
        }
      }
      const focus = () => {
        if (current()) {
          send(iframe?.contentWindow, { type: "focus" })
        }
      }
      const destroy = () => {
        if (!current()) {
          return
        }
        unmount()
        element = null
        destroyed = true
      }
      element = self
      return Object.freeze({ on: own.on, mount, unmount, focus, destroy })
    }

    /** @type {(change: import("./fidraq").CheckoutChange) => void} */
    function emitChange(change) {
      events.emit("change", change)
    }

    /** @type {import("./fidraq").Checkout["confirm"]} */
    async function confirm(options = {}) {
      const customer = options.customerDetails ?? {}
      const clash = (await shownFields())?.find((name) => typeof customer[name] === "string" && customer[name].trim() !== "")
      if (clash) {
        throw new FidraqUsageError("customer_field_in_element", `confirm() was given customerDetails.${clash}, but the payment element already asks the customer for it. Leave it out of confirm(), or turn ${clash} off in the checkout session's customer_fields and pass it here.`)
      }
      const result = await request("confirm", { options: { customer, takeOver: Boolean(options.takeOver) } })
      const returnUrl = checkout.session?.returnUrl
      if (result.type === "success" && options.redirect !== "if_required" && returnUrl) {
        window.location.assign(returnTo(returnUrl, sessionId))
      }
      return result
    }

    return Object.freeze({
      get session() {
        return checkout.session
      },
      get status() {
        return checkout.status
      },
      createPaymentElement,
      confirm,
      cancel: () => request("cancel", {}),
      on: events.on,
    })
  }

  function createEmbedded({ publishableKey, clientSecret, locale }) {
    const sessionId = sessionOf(clientSecret)
    let iframe = null
    let stop = null
    let overlay = null
    let destroyed = false
    const unmount = () => {
      closeChallenge()
      stop?.()
      stop = null
      iframe?.remove()
      iframe = null
    }
    const destroy = () => {
      unmount()
      destroyed = true
    }
    const closeChallenge = () => {
      overlay?.remove()
      overlay = null
    }
    const openChallenge = (message) => {
      if (overlay?.attemptId === message.attemptId) {
        return
      }
      closeChallenge()
      const attemptId = message.attemptId
      overlay = challengeOverlay({
        sessionId,
        attemptId,
        action: message.action,
        text: message.text,
        onClose: () => {
          closeChallenge()
          send(iframe?.contentWindow, { type: "challenge_dismissed", attemptId })
        },
      })
      overlay.returned(() => {
        closeChallenge()
        send(iframe?.contentWindow, { type: "challenge_returned", attemptId })
      })
    }
    return Object.freeze({
      mount(target) {
        if (destroyed) {
          throw new FidraqUsageError("embedded_destroyed", "This embedded checkout was destroyed. Start a new one with initEmbeddedCheckout.")
        }
        if (iframe) {
          throw new FidraqUsageError("embedded_mounted", "The embedded checkout is already mounted.")
        }
        const host = targetOf(target)
        iframe = frame(`${ORIGIN}/e/${sessionId}?lang=${locale}`, "")
        iframe.style.blockSize = "640px"
        stop = listen(
          () => iframe?.contentWindow,
          (message) => {
            if (message.type === "hello") {
              send(iframe.contentWindow, { type: "init", secret: clientSecret, key: publishableKey })
            } else if (message.type === "resize" && Number.isFinite(message.height)) {
              iframe.style.blockSize = `${Math.max(0, Math.min(message.height, 4000))}px`
            } else if (message.type === "return" && typeof message.returnUrl === "string") {
              window.location.assign(returnTo(message.returnUrl, sessionId))
            } else if (message.type === "challenge" && typeof message.attemptId === "string") {
              openChallenge(message)
            } else if (message.type === "challenge_close") {
              closeChallenge()
            } else if (message.type === "refused") {
              console.warn(refusalHint(message) ?? REFUSED_HINT.error)
            }
          },
        )
        host.append(iframe)
      },
      unmount,
      destroy,
    })
  }

  /** @type {Window["Fidraq"]} */
  function Fidraq(publishableKey, options) {
    const key = keyOf(publishableKey)
    const locale = localeOf(options?.locale)
    return Object.freeze({
      initCheckout: async (given) => createCheckout({ publishableKey: key, clientSecret: given?.clientSecret, appearance: given?.appearance, locale }),
      initEmbeddedCheckout: async (given) => createEmbedded({ publishableKey: key, clientSecret: given?.clientSecret, locale }),
    })
  }

  Object.defineProperty(window, "Fidraq", { value: Fidraq, writable: false, configurable: false })
})()

(() => {
  "use strict"

  const CHANNEL = "fidraq.v1"

  function safe(raw) {
    try {
      const url = new URL(raw)
      return url.protocol === "https:" ? url.href : null
    } catch {
      return null
    }
  }

  function open(action) {
    if (action?.formPost) {
      const target = safe(action.formPost.url)
      if (!target) {
        return
      }
      const form = document.createElement("form")
      form.method = "POST"
      form.action = target
      for (const [name, value] of Object.entries(action.formPost.fields ?? {})) {
        const input = document.createElement("input")
        input.type = "hidden"
        input.name = name
        input.value = String(value)
        form.append(input)
      }
      document.body.append(form)
      form.submit()
      return
    }
    const target = safe(action?.redirect?.url)
    if (target) {
      location.replace(target)
    }
  }

  let opened = false
  window.addEventListener("message", (event) => {
    const message = event.data
    if (event.source !== window.parent || opened || message?.fidraq !== CHANNEL || message.type !== "challenge") {
      return
    }
    opened = true
    open(message.action)
  })
  window.parent.postMessage({ fidraq: CHANNEL, type: "hello" }, "*")
})()

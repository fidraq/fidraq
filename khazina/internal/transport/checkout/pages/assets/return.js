(() => {
  "use strict"

  const CHANNEL = "fidraq.v1"
  const { target, attempt, session } = document.body.dataset

  try {
    const key = `fidraq.returned.${session}`
    const list = JSON.parse(sessionStorage.getItem(key) ?? "[]")
    sessionStorage.setItem(key, JSON.stringify([...list, attempt].slice(-20)))
  } catch {
    document.body.dataset.storage = "unavailable"
  }

  if (window.parent !== window) {
    window.parent.postMessage({ fidraq: CHANNEL, type: "returned", attemptId: attempt }, "*")
  } else if (target) {
    location.replace(target)
  }
})()

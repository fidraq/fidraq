(() => {
  "use strict"

  const { target, attempt, session } = document.body.dataset

  function remember() {
    const key = `fidraq.returned.${session}`
    try {
      const list = JSON.parse(sessionStorage.getItem(key) ?? "[]")
      sessionStorage.setItem(key, JSON.stringify([...list, attempt].slice(-20)))
    } catch {
      return
    }
  }

  remember()
  if (window.top !== window) {
    window.top.postMessage({ type: "fidraq:attempt-returned", attemptId: attempt }, location.origin)
    return
  }
  location.replace(target)
})()

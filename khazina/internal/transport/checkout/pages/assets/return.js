(() => {
  "use strict"

  const { target, attempt } = document.body.dataset
  if (window.top !== window) {
    window.top.postMessage({ type: "fidraq:attempt-returned", attemptId: attempt }, location.origin)
    return
  }
  location.replace(target)
})()

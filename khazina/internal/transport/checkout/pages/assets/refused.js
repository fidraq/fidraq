(() => {
  "use strict"

  const reason = document.body.dataset.refused
  if (reason && window.parent !== window) {
    let tries = 0
    const tell = () => window.parent.postMessage({ fidraq: "fidraq.v1", type: "refused", reason }, "*")
    tell()
    const again = setInterval(() => (++tries >= 40 ? clearInterval(again) : tell()), 250)
  }
})()

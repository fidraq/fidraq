declare global {
  interface Window {
    __FIDRAQ_CONFIG__?: { checkoutUrl?: string; terms?: { en?: string; ar?: string }; privacy?: { en?: string; ar?: string } }
  }
}

function setting(runtime: string | undefined, built: string | undefined, name: string) {
  const value = runtime || built
  if (!value) throw new Error(`${name} is not configured: set ${name} (prod) or VITE_${name} (dev)`)
  return value.replace(/\/+$/, "")
}

export const apiUrl = "/api"
export const checkoutUrl = setting(window.__FIDRAQ_CONFIG__?.checkoutUrl, import.meta.env.VITE_CHECKOUT_URL, "CHECKOUT_URL")
export const checkoutOrigin = new URL(checkoutUrl).origin
export const checkoutHost = new URL(checkoutUrl).host

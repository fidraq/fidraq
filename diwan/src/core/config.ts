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

type Localized = { en?: string; ar?: string }

const devLegal = {
  terms: { en: import.meta.env.VITE_TERMS_URL_EN, ar: import.meta.env.VITE_TERMS_URL_AR },
  privacy: { en: import.meta.env.VITE_PRIVACY_URL_EN, ar: import.meta.env.VITE_PRIVACY_URL_AR },
}

function inLanguage(runtime: Localized | undefined, dev: Localized, lang: string) {
  const urls = runtime?.en ? runtime : dev
  const local = lang === "ar" ? urls.ar : undefined
  return local || urls.en || ""
}

export function legalUrls(lang: string) {
  const terms = inLanguage(window.__FIDRAQ_CONFIG__?.terms, devLegal.terms, lang)
  const privacy = inLanguage(window.__FIDRAQ_CONFIG__?.privacy, devLegal.privacy, lang)
  return terms && privacy ? { terms, privacy } : null
}

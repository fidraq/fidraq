import { useSyncExternalStore } from "react"

const renamed: Record<string, string> = {
  "Asia/Calcutta": "Asia/Kolkata",
  "Asia/Saigon": "Asia/Ho_Chi_Minh",
  "Asia/Katmandu": "Asia/Kathmandu",
  "Asia/Rangoon": "Asia/Yangon",
  "Europe/Kiev": "Europe/Kyiv",
  "Atlantic/Faeroe": "Atlantic/Faroe",
  "America/Godthab": "America/Nuuk",
  "Pacific/Truk": "Pacific/Chuuk",
  "Pacific/Ponape": "Pacific/Pohnpei",
  "Pacific/Enderbury": "Pacific/Kanton",
}

export function modernZone(zone: string) {
  return renamed[zone] ?? zone
}

export function allZones() {
  const names = new Set(["UTC", ...Intl.supportedValuesOf("timeZone").map(modernZone)])
  return [...names]
}

export function zoneSearchText(zone: string) {
  const old = Object.entries(renamed).find(([, now]) => now === zone)?.[0] ?? ""
  return `${zone} ${old}`.toLowerCase().replaceAll("_", " ")
}

const storageKey = "fidraq-time-zone"
const listeners = new Set<() => void>()

export const browserTimeZone = modernZone(Intl.DateTimeFormat().resolvedOptions().timeZone)

export function isTimeZone(zone: string) {
  try {
    return new Intl.DateTimeFormat("en", { timeZone: zone }).resolvedOptions().timeZone !== ""
  } catch {
    return false
  }
}

function readStored(): string | undefined {
  try {
    const saved = window.localStorage.getItem(storageKey)
    return saved && isTimeZone(saved) ? saved : undefined
  } catch {
    return undefined
  }
}

let chosen = readStored()

export function currentTimeZone() {
  return chosen ?? browserTimeZone
}

function notify() {
  for (const listener of listeners) listener()
}

export function setTimeZone(zone: string | undefined) {
  chosen = zone && isTimeZone(zone) ? zone : undefined
  try {
    if (chosen) window.localStorage.setItem(storageKey, chosen)
    else window.localStorage.removeItem(storageKey)
  } catch {
    return notify()
  }
  notify()
}

window.addEventListener("storage", (event) => {
  if (event.key !== storageKey && event.key !== null) return
  chosen = readStored()
  notify()
})

function subscribe(onChange: () => void) {
  listeners.add(onChange)
  return () => {
    listeners.delete(onChange)
  }
}

export function useTimeZone() {
  const zone = useSyncExternalStore(subscribe, currentTimeZone)
  const followsBrowser = useSyncExternalStore(subscribe, () => chosen === undefined)
  return { zone, followsBrowser, setTimeZone }
}

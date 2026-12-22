import { useSyncExternalStore } from "react"

export type Theme = "light" | "dark" | "system"

export const themes: readonly Theme[] = ["system", "light", "dark"]

const storageKey = "fidraq-theme"
const darkQuery = "(prefers-color-scheme: dark)"
const listeners = new Set<() => void>()

function readStored(): Theme {
  try {
    const saved = window.localStorage.getItem(storageKey)
    return saved === "light" || saved === "dark" ? saved : "system"
  } catch {
    return "system"
  }
}

function store(next: Theme) {
  try {
    if (next === "system") window.localStorage.removeItem(storageKey)
    else window.localStorage.setItem(storageKey, next)
  } catch {
    return
  }
}

let current: Theme = readStored()

function notify() {
  for (const listener of listeners) listener()
}

function setTheme(next: Theme) {
  current = next
  store(next)
  notify()
}

window.addEventListener("storage", (event) => {
  if (event.key !== storageKey && event.key !== null) return
  current = readStored()
  notify()
})

function subscribeTheme(onChange: () => void) {
  listeners.add(onChange)
  return () => {
    listeners.delete(onChange)
  }
}

function subscribeSystem(onChange: () => void) {
  const query = window.matchMedia(darkQuery)
  query.addEventListener("change", onChange)
  return () => query.removeEventListener("change", onChange)
}

export function useTheme() {
  const theme = useSyncExternalStore(subscribeTheme, () => current, () => "system" as const)
  const systemDark = useSyncExternalStore(subscribeSystem, () => window.matchMedia(darkQuery).matches, () => false)
  const resolvedTheme: "light" | "dark" = theme === "system" ? (systemDark ? "dark" : "light") : theme
  return { theme, resolvedTheme, setTheme }
}

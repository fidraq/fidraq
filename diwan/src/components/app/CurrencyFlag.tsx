import { Coins } from "@phosphor-icons/react"
import { cn } from "cn"

const flags = Object.fromEntries(
  Object.entries(import.meta.glob<string>("@flag-icons/flags/1x1/*.svg", { query: "?url", import: "default", eager: true })).map(([file, url]) => [file.slice(file.lastIndexOf("/") + 1, -".svg".length), url]),
)

if (!flags.bh) throw new Error("The currency flags did not load: vite found no files under @flag-icons/flags/1x1")

const countries: Record<string, string> = {
  EUR: "eu",
  XCG: "cw",
  ANG: "cw",
}

function flagOf(currency: string) {
  if (!/^[A-Z]{3}$/.test(currency) || currency.startsWith("X") && !(currency in countries)) return undefined
  const country = countries[currency] ?? currency.slice(0, 2).toLowerCase()
  return flags[country]
}

export function CurrencyFlag({ currency, className }: { currency: string; className?: string }) {
  const flag = flagOf(currency)
  if (!flag) return <Coins aria-hidden className={cn("size-4 shrink-0 text-muted-foreground", className)} />
  return <img src={flag} alt="" aria-hidden width={16} height={16} className={cn("size-4 shrink-0 rounded-full object-cover ring-1 ring-foreground/10", className)} />
}

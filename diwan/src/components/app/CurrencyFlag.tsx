import { Coins } from "@phosphor-icons/react"
import { cn } from "cn"

const flags = import.meta.glob<string>("/node_modules/flag-icons/flags/1x1/*.svg", { query: "?url", import: "default", eager: true })

const countries: Record<string, string> = {
  EUR: "eu",
  XCG: "cw",
  ANG: "cw",
}

function flagOf(currency: string) {
  if (!/^[A-Z]{3}$/.test(currency) || currency.startsWith("X") && !(currency in countries)) return undefined
  const country = countries[currency] ?? currency.slice(0, 2).toLowerCase()
  return flags[`/node_modules/flag-icons/flags/1x1/${country}.svg`]
}

export function CurrencyFlag({ currency, className }: { currency: string; className?: string }) {
  const flag = flagOf(currency)
  if (!flag) return <Coins aria-hidden className={cn("size-4 shrink-0 text-muted-foreground", className)} />
  return <img src={flag} alt="" aria-hidden width={16} height={16} className={cn("size-4 shrink-0 rounded-full object-cover ring-1 ring-foreground/10", className)} />
}

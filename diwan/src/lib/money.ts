import { minorUnits } from "@/lib/currencies.gen"
import { m } from "@/paraglide/messages"

export function fractionDigits(currency: string): number | undefined {
  return Object.hasOwn(minorUnits, currency) ? minorUnits[currency] : undefined
}

export function westernDigits(text: string) {
  return text.replace(/[٠-٩]/g, (d) => String(d.charCodeAt(0) - 0x0660)).replace(/[۰-۹]/g, (d) => String(d.charCodeAt(0) - 0x06f0)).replace(/٫/g, ".")
}

export function amountProblem(amount: string, currency: string) {
  const digits = fractionDigits(currency)
  if (digits === undefined) return m.amount_currency_missing()
  const pattern = digits === 0 ? /^\d+$/ : new RegExp(`^\\d+(\\.\\d{1,${digits}})?$`)
  if (amount.trim() === "") return m.link_amount_required()
  if (/[,٬]/.test(amount)) return m.link_amount_no_grouping()
  if (!pattern.test(amount.trim())) return digits === 0 ? m.link_amount_whole() : m.link_amount_format({ digits: String(digits), example: `12.${"5".padEnd(digits, "0")}` })
  if (/^[0.]+$/.test(amount.trim())) return m.link_amount_invalid()
  return undefined
}

export function exactAmount(amount: string, currency: string) {
  const digits = fractionDigits(currency) ?? 0
  const [whole, fraction = ""] = amount.trim().split(".")
  const units = whole.replace(/^0+(?=\d)/, "")
  return digits === 0 ? units : `${units}.${fraction.padEnd(digits, "0")}`
}

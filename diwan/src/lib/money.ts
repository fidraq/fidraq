import { m } from "@/paraglide/messages"

export function fractionDigits(currency: string) {
  try {
    return new Intl.NumberFormat("en", { style: "currency", currency }).resolvedOptions().maximumFractionDigits ?? 2
  } catch {
    return 2
  }
}

export function westernDigits(text: string) {
  return text.replace(/[٠-٩]/g, (d) => String(d.charCodeAt(0) - 0x0660)).replace(/[۰-۹]/g, (d) => String(d.charCodeAt(0) - 0x06f0)).replace(/٫/g, ".")
}

export function amountProblem(amount: string, currency: string) {
  const digits = fractionDigits(currency)
  const pattern = digits === 0 ? /^\d+$/ : new RegExp(`^\\d+(\\.\\d{1,${digits}})?$`)
  if (amount.trim() === "") return m.link_amount_required()
  if (/[,٬]/.test(amount)) return m.link_amount_no_grouping()
  if (!pattern.test(amount.trim())) return m.link_amount_format({ digits: String(digits) })
  if (Number(amount) <= 0) return m.link_amount_invalid()
  return undefined
}

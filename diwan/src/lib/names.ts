import { m } from "@/paraglide/messages"

export const maxName = 100

export function nameProblem(value: string, required: () => string) {
  const name = value.trim()
  if (name === "") return required()
  if (Array.from(name).length > maxName) return m.name_too_long({ count: maxName })
  return undefined
}

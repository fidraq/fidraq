import { revalidateLogic } from "@tanstack/react-form"

export function liveValidation() {
  return revalidateLogic({ mode: "change", modeAfterSubmission: "change" })
}

export function visibleError(meta: { isBlurred: boolean; errors: unknown[] }, attempted: boolean): string | undefined {
  if (!meta.isBlurred && !attempted) return undefined
  const error = meta.errors.find((e) => typeof e === "string")
  return typeof error === "string" ? error : undefined
}

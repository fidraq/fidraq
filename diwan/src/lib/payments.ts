import { Attempt_State, Authentication_Method, Authentication_Result, type Attempt, type CardDetails } from "@fidraq/proto/fidraq/payments/v1/types_pb"
import { m } from "@/paraglide/messages"

const brands: Record<string, string> = {
  visa: "Visa",
  mastercard: "Mastercard",
  amex: "American Express",
  american_express: "American Express",
  jcb: "JCB",
  diners: "Diners Club",
  diners_club: "Diners Club",
  discover: "Discover",
  unionpay: "UnionPay",
  china_unionpay: "UnionPay",
  mada: "mada",
  benefit: "BENEFIT",
}

export function brandName(brand: string): string {
  const key = brand.trim().toLowerCase().replaceAll(" ", "_")
  return brands[key] ?? brand
}

export function cardOf(attempt: Attempt | undefined): CardDetails | undefined {
  const details = attempt?.paymentMethodDetails?.details
  return details?.case === "card" ? details.value : undefined
}

const failures: Record<string, () => string> = {
  card_declined: m.failure_card_declined,
  insufficient_funds: m.failure_insufficient_funds,
  expired_card: m.failure_expired_card,
  incorrect_cvc: m.failure_incorrect_cvc,
  authentication_failed: m.failure_authentication_failed,
  authentication_unavailable: m.failure_authentication_unavailable,
  blocked: m.failure_blocked,
  customer_aborted: m.failure_customer_aborted,
  card_not_supported: m.failure_card_not_supported,
  retry_limit_exceeded: m.failure_retry_limit_exceeded,
  processing_error: m.failure_processing_error,
}

export function failureLabel(code: string): string {
  const label = failures[code]
  return label ? label() : code
}

const authentication: Record<Authentication_Result, () => string> = {
  [Authentication_Result.RESULT_UNSPECIFIED]: m.authentication_none,
  [Authentication_Result.AUTHENTICATED]: m.authentication_authenticated,
  [Authentication_Result.ATTEMPTED]: m.authentication_attempted,
  [Authentication_Result.FAILED]: m.authentication_failed,
  [Authentication_Result.UNAVAILABLE]: m.authentication_unavailable,
}

export function authenticationLabel({ authentication: asked, state }: Attempt): string {
  if (!asked) return "—"
  const charged = state === Attempt_State.SUCCEEDED || state === Attempt_State.CAPTURING
  const exempt = asked.liabilityShift !== undefined
  if (asked.method === Authentication_Method.THREE_D_SECURE && asked.result === Authentication_Result.RESULT_UNSPECIFIED && !charged && !exempt) return m.authentication_unfinished()
  return authentication[asked.result]()
}

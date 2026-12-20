import { useNavigate, useParams } from "@tanstack/react-router"
import { Environment as PaymentsEnvironment } from "@fidraq/proto/fidraq/payments/v1/types_pb"
import { Environment as GatewayEnvironment } from "@fidraq/proto/fidraq/dashboard/gateway/v1/gateway_pb"
import { Environment as DeveloperEnvironment } from "@fidraq/proto/fidraq/dashboard/developer/v1/api_keys_pb"

export type Mode = "live" | "test"

export const testSegment = "test"

export function modeOf(segment: string | undefined): Mode | undefined {
  if (segment === undefined) return "live"
  if (segment === testSegment) return "test"
  return undefined
}

export function segmentOf(mode: Mode): string | undefined {
  return mode === "test" ? testSegment : undefined
}

export function useMode(): Mode {
  const { mode } = useParams({ strict: false })
  return modeOf(mode) ?? "live"
}

export function useSwitchMode() {
  const navigate = useNavigate()
  const params = useParams({ strict: false })
  return (next: Mode) => {
    const accountId = params.accountId ?? ""
    const mode = segmentOf(next)
    if (params.paymentId) return void navigate({ to: "/$accountId/{-$mode}/payments", params: { accountId, mode } })
    if (params.linkId) return void navigate({ to: "/$accountId/{-$mode}/links", params: { accountId, mode } })
    return void navigate({ to: ".", params: (p: Record<string, string | undefined>) => ({ ...p, mode }) })
  }
}

export function paymentsEnvironment(mode: Mode): PaymentsEnvironment {
  return mode === "test" ? PaymentsEnvironment.TEST : PaymentsEnvironment.LIVE
}

export function gatewayEnvironment(mode: Mode): GatewayEnvironment {
  return mode === "test" ? GatewayEnvironment.TEST : GatewayEnvironment.LIVE
}

export function developerEnvironment(mode: Mode): DeveloperEnvironment {
  return mode === "test" ? DeveloperEnvironment.TEST : DeveloperEnvironment.LIVE
}

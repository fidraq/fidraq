import { useQuery } from "@tanstack/react-query"
import { listGateways } from "@/gen/fidraq/dashboard/gateway/v1/gateway-GatewayService_connectquery"
import { queryOf } from "@/core/api/queries"
import { gatewayEnvironment, type Mode } from "@/core/mode"

export function useCurrencies(accountId: string, mode: Mode) {
  const gateways = useQuery(queryOf(listGateways, { accountId, environment: gatewayEnvironment(mode), pageSize: 50 }))
  const active = gateways.data?.gateways.find((g) => g.active)
  const codes = active?.capabilities?.currencyCodes ?? []
  return { loaded: gateways.data !== undefined, active, currencies: codes.length > 0 ? codes : ["BHD"] }
}

import { useQuery } from "@tanstack/react-query"
import { getPaymentSettings } from "@fidraq/proto/fidraq/payments/v1/payment_settings-PaymentSettingsService_connectquery"
import { queryOf } from "@/core/api/queries"
import { paymentsEnvironment, type Mode } from "@/core/mode"

export const paymentSettingsQuery = (accountId: string, mode: Mode) => queryOf(getPaymentSettings, { accountId, environment: paymentsEnvironment(mode) })

export function useCurrencies(accountId: string, mode: Mode) {
  const settings = useQuery(paymentSettingsQuery(accountId, mode))
  return {
    loaded: settings.data !== undefined,
    currencies: settings.data?.currencyCodes ?? [],
    defaultCurrency: settings.data?.defaultCurrencyCode ?? "",
  }
}

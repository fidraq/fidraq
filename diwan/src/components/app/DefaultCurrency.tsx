import { useQueryClient } from "@tanstack/react-query"
import { createConnectQueryKey, useMutation } from "@connectrpc/connect-query"
import { toast } from "sonner"
import { updatePaymentSettings } from "@fidraq/proto/fidraq/payments/v1/payment_settings-PaymentSettingsService_connectquery"
import { PaymentSettingsService } from "@fidraq/proto/fidraq/payments/v1/payment_settings_pb"
import { problemOf } from "@/core/errors"
import { paymentsEnvironment, type Mode } from "@/core/mode"
import { useCurrencies } from "@/hooks/use-currencies"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { m } from "@/paraglide/messages"
import { CurrencyFlag } from "@/components/app/CurrencyFlag"
import { isolate } from "@/lib/bidi"

export function DefaultCurrency({ accountId, mode }: { accountId: string; mode: Mode }) {
  const queryClient = useQueryClient()
  const { loaded, currencies, defaultCurrency } = useCurrencies(accountId, mode)
  const update = useMutation(updatePaymentSettings)
  const pick = async (code: string) => {
    try {
      await update.mutateAsync({ accountId, environment: paymentsEnvironment(mode), paymentSettings: { defaultCurrencyCode: code }, updateMask: { paths: ["default_currency_code"] } })
      toast.success(m.default_currency_saved({ currency: isolate(code) }))
    } catch (err) {
      toast.error(problemOf(err).message)
    }
    await queryClient.invalidateQueries({ queryKey: createConnectQueryKey({ schema: PaymentSettingsService, cardinality: undefined }) })
  }
  return (
    <div className="mb-6 flex flex-wrap items-center justify-between gap-x-6 gap-y-3 rounded-lg border px-4 py-3">
      <div className="min-w-0 max-w-xl">
        <Label htmlFor="default-currency" className="text-sm font-medium">
          {m.default_currency_title()}
        </Label>
        <p className="text-sm text-muted-foreground">
          {!loaded || currencies.length > 0 ? m.default_currency_body() : m.default_currency_none()}
        </p>
      </div>
      <Select value={defaultCurrency} onValueChange={(code) => void pick(code)} disabled={!loaded || currencies.length === 0 || update.isPending}>
        <SelectTrigger id="default-currency" className="w-40" dir="ltr">
          <SelectValue placeholder={m.default_currency_pick()} />
        </SelectTrigger>
        <SelectContent align="end">
          {currencies.map((code) => (
            <SelectItem key={code} value={code}>
              <CurrencyFlag currency={code} />
              {code}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  )
}

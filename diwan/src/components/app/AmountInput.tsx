import { InputGroup, InputGroupAddon, InputGroupInput, InputGroupText } from "@/components/ui/input-group"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { fractionDigits, westernDigits } from "@/lib/money"
import { m } from "@/paraglide/messages"
import { CurrencyFlag } from "@/components/app/CurrencyFlag"

export function AmountInput({ id, amount, currency, currencies, invalid, autoFocus, onAmount, onCurrency, onBlur }: { id: string; amount: string; currency: string; currencies: string[]; invalid: boolean; autoFocus?: boolean; onAmount: (amount: string) => void; onCurrency: (currency: string) => void; onBlur: () => void }) {
  return (
    <InputGroup dir="ltr">
      <InputGroupInput
        id={id}
        inputMode="decimal"
        autoComplete="off"
        autoFocus={autoFocus}
        placeholder={(0).toFixed(fractionDigits(currency) ?? 0)}
        value={amount}
        onChange={(e) => onAmount(westernDigits(e.target.value))}
        onBlur={onBlur}
        aria-invalid={invalid}
        className="tabular-nums"
      />
      {currencies.length < 2 ? (
        <InputGroupAddon align="inline-end">
          <InputGroupText className="gap-1.5 font-medium">
            {currency && <CurrencyFlag currency={currency} className="size-3.5" />}
            {currency}
          </InputGroupText>
        </InputGroupAddon>
      ) : (
        <InputGroupAddon align="inline-end" className="pe-1">
          <Select value={currency} onValueChange={onCurrency}>
            <SelectTrigger size="sm" aria-label={m.link_currency()} className="h-7 border-0 bg-transparent shadow-none focus-visible:ring-0 dark:bg-transparent">
              <SelectValue placeholder={m.amount_currency_placeholder()} />
            </SelectTrigger>
            <SelectContent align="end">
              {currencies.map((code) => (
                <SelectItem key={code} value={code}>
                  <CurrencyFlag currency={code} className="size-3.5" />
                  {code}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </InputGroupAddon>
      )}
    </InputGroup>
  )
}

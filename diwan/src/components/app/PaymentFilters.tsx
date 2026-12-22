import { useState, type ReactNode } from "react"
import { useStore } from "@tanstack/react-form"
import { PlusCircle, WarningCircle, XCircle } from "@phosphor-icons/react"
import { cn } from "cn"
import { Button } from "@/components/ui/button"
import { Field, FieldError, FieldLabel } from "@/components/ui/field"
import { useAppForm } from "@/components/form/form"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { AmountInput } from "@/components/app/AmountInput"
import { amountProblem } from "@/lib/money"
import { looksLikeEmail } from "@/lib/email"
import { formatMoney } from "@/lib/format"
import { m } from "@/paraglide/messages"
import { liveValidation, visibleError } from "@/components/form/validation"

export type PaymentFilterValues = { email?: string; amount?: string; currency?: string; attention?: true }

function Pill({ active, label, value, onClear, children, open, onOpenChange }: { active: boolean; label: string; value?: ReactNode; onClear: () => void; children: ReactNode; open: boolean; onOpenChange: (open: boolean) => void }) {
  return (
    <div className={cn("flex h-7 items-center rounded-full border text-xs font-medium transition-colors", active ? "border-border bg-background" : "border-dashed border-border text-muted-foreground hover:bg-muted/60 hover:text-foreground")}>
      {active ? (
        <button type="button" onClick={onClear} aria-label={m.payments_filter_clear({ filter: label })} className="flex size-7 items-center justify-center rounded-full text-muted-foreground hover:text-foreground">
          <XCircle weight="fill" className="size-3.5" />
        </button>
      ) : null}
      <Popover open={open} onOpenChange={onOpenChange}>
        <PopoverTrigger asChild>
          <button type="button" className={cn("flex h-full items-center gap-1.5 rounded-full pe-2.5", active ? "ps-0" : "ps-2")}>
            {!active && <PlusCircle className="size-3.5" />}
            {label}
            {active && value !== undefined && (
              <>
                <span className="h-3 w-px bg-border" aria-hidden />
                <span className="text-primary" dir="auto">{value}</span>
              </>
            )}
          </button>
        </PopoverTrigger>
        <PopoverContent align="start" sideOffset={6} className="w-72 p-3">
          {children}
        </PopoverContent>
      </Popover>
    </div>
  )
}

function EmailForm({ initial, onApply }: { initial: string; onApply: (email: string) => void }) {
  const form = useAppForm({
    defaultValues: { email: initial },
    validationLogic: liveValidation(),
    validators: { onDynamic: ({ value }) => (looksLikeEmail(value.email) ? undefined : { fields: { email: m.payments_filter_email_invalid() } }) },
    onSubmit: ({ value }) => onApply(value.email.trim()),
  })
  return (
    <form
      noValidate
      className="grid gap-3"
      onSubmit={(e) => {
        e.preventDefault()
        void form.handleSubmit()
      }}
    >
      <form.AppField name="email">{(f) => <f.TextField id="filter-email" label={m.payments_filter_email_label()} type="email" inputMode="email" dir="ltr" autoFocus autoComplete="off" maxLength={320} placeholder="name@example.com" />}</form.AppField>
      <Button type="submit" size="sm">{m.payments_filter_apply()}</Button>
    </form>
  )
}

function AmountForm({ initial, currency, currencies, onApply }: { initial: string; currency: string; currencies: string[]; onApply: (amount: string, currency: string) => void }) {
  const form = useAppForm({
    defaultValues: { amount: initial, currency },
    validationLogic: liveValidation(),
    validators: {
      onDynamic: ({ value }) => {
        const problem = amountProblem(value.amount, value.currency)
        return problem ? { fields: { amount: problem } } : undefined
      },
    },
    onSubmit: ({ value }) => onApply(value.amount.trim(), value.currency),
  })
  const picked = useStore(form.store, (s) => s.values.currency)
  return (
    <form
      noValidate
      className="grid gap-3"
      onSubmit={(e) => {
        e.preventDefault()
        void form.handleSubmit()
      }}
    >
      <form.Field name="amount">
        {(field) => {
          const error = visibleError(field.state.meta, field.form.state.submissionAttempts > 0)
          return (
            <Field data-invalid={error !== undefined}>
              <FieldLabel htmlFor="filter-amount">{m.payments_filter_amount_label()}</FieldLabel>
              <form.Field name="currency">
                {(c) => <AmountInput id="filter-amount" autoFocus amount={field.state.value} currency={picked} currencies={currencies} invalid={error !== undefined} onAmount={field.handleChange} onCurrency={c.handleChange} onBlur={field.handleBlur} />}
              </form.Field>
              {error && <FieldError>{error}</FieldError>}
            </Field>
          )
        }}
      </form.Field>
      <Button type="submit" size="sm">{m.payments_filter_apply()}</Button>
    </form>
  )
}

export function PaymentFilters({ values, currencies, defaultCurrency, onChange }: { values: PaymentFilterValues; currencies: string[]; defaultCurrency: string; onChange: (next: PaymentFilterValues) => void }) {
  const [open, setOpen] = useState<"email" | "amount" | undefined>(undefined)
  const toggle = (which: "email" | "amount") => (next: boolean) => setOpen(next ? which : undefined)
  const any = values.email !== undefined || values.amount !== undefined || values.attention !== undefined
  return (
    <div className="flex flex-wrap items-center gap-2 pt-4">
      <Pill active={values.email !== undefined} label={m.payments_filter_email()} value={values.email} open={open === "email"} onOpenChange={toggle("email")} onClear={() => onChange({ ...values, email: undefined })}>
        <EmailForm
          initial={values.email ?? ""}
          onApply={(email) => {
            setOpen(undefined)
            onChange({ ...values, email })
          }}
        />
      </Pill>
      <Pill active={values.amount !== undefined} label={m.payments_filter_amount()} value={values.amount && values.currency ? formatMoney(values.amount, values.currency) : undefined} open={open === "amount"} onOpenChange={toggle("amount")} onClear={() => onChange({ ...values, amount: undefined, currency: undefined })}>
        <AmountForm
          initial={values.amount ?? ""}
          currency={values.currency ?? defaultCurrency}
          currencies={currencies}
          onApply={(amount, currency) => {
            setOpen(undefined)
            onChange({ ...values, amount, currency })
          }}
        />
      </Pill>
      <button
        type="button"
        aria-pressed={values.attention === true}
        onClick={() => onChange({ ...values, attention: values.attention ? undefined : true })}
        className={cn("flex h-7 items-center gap-1.5 rounded-full border px-2.5 text-xs font-medium transition-colors", values.attention ? "border-border bg-background text-foreground" : "border-dashed border-border text-muted-foreground hover:bg-muted/60 hover:text-foreground")}
      >
        <WarningCircle weight={values.attention ? "fill" : "regular"} className={cn("size-3.5", values.attention && "text-warning")} />
        {m.home_needs_attention()}
      </button>
      {any && (
        <Button variant="link" size="sm" className="h-7 px-1 text-xs" onClick={() => onChange({})}>
          {m.payments_filter_clear_all()}
        </Button>
      )}
    </div>
  )
}

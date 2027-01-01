import { useState } from "react"
import { useNavigate, useParams } from "@tanstack/react-router"
import { useQueryClient } from "@tanstack/react-query"
import { createConnectQueryKey, useMutation } from "@connectrpc/connect-query"
import { useStore } from "@tanstack/react-form"
import { ArrowSquareOut, CheckCircle, CircleNotch } from "@phosphor-icons/react"
import { createCheckoutSession } from "@fidraq/proto/fidraq/payments/v1/checkout_sessions-CheckoutSessionService_connectquery"
import { CheckoutSessionService } from "@fidraq/proto/fidraq/payments/v1/checkout_sessions_pb"
import { PaymentIntentService } from "@fidraq/proto/fidraq/payments/v1/payment_intents_pb"
import type { CheckoutSession } from "@fidraq/proto/fidraq/payments/v1/types_pb"
import { fieldProblems, problemOf } from "@/core/errors"
import { modeOf, paymentsEnvironment } from "@/core/mode"
import { useAppForm } from "@/components/form/form"
import { AmountInput } from "@/components/app/AmountInput"
import { NoGatewayAlert } from "@/components/app/NoGatewayAlert"
import { CopyButton } from "@/components/app/CopyButton"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { useCurrencies } from "@/hooks/use-currencies"
import { formatDateTime, formatMoney } from "@/lib/format"
import { amountProblem, exactAmount } from "@/lib/money"
import { m } from "@/paraglide/messages"
import { useTimeZone } from "@/core/timezone"
import { liveValidation, visibleError } from "@/components/form/validation"
import { isolate } from "@/lib/bidi"

const lifetimes = [
  { value: "3600s", label: () => m.payment_new_ttl_hour() },
  { value: "86400s", label: () => m.payment_new_ttl_day() },
  { value: "604800s", label: () => m.payment_new_ttl_week() },
  { value: "2592000s", label: () => m.payment_new_ttl_month() },
]

function seconds(value: string) {
  return BigInt(value.replace(/s$/, ""))
}

export function CreatePaymentDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  useTimeZone()
  const [session, setSession] = useState<CheckoutSession | undefined>(undefined)
  const [attempt, setAttempt] = useState(0)
  const reset = () => {
    setSession(undefined)
    setAttempt((n) => n + 1)
  }
  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) reset()
        onOpenChange(next)
      }}
    >
      <DialogContent className="sm:max-w-lg">{session ? <Created session={session} onDone={() => {
            reset()
            onOpenChange(false)
          }} /> : <PaymentForm key={attempt} onCreated={setSession} />}</DialogContent>
    </Dialog>
  )
}

function PaymentForm({ onCreated }: { onCreated: (session: CheckoutSession) => void }) {
  const { accountId = "", mode: segment } = useParams({ strict: false })
  const mode = modeOf(segment) ?? "live"
  const queryClient = useQueryClient()
  const create = useMutation(createCheckoutSession)
  const { loaded, currencies, defaultCurrency } = useCurrencies(accountId, mode)
  const [serverError, setServerError] = useState<string | undefined>(undefined)
  const form = useAppForm({
    defaultValues: { amount: "", currency: "", description: "", reference: "", name: "", email: "", phone: "", ttl: "86400s" },
    validationLogic: liveValidation(),
    listeners: {
      onChange: ({ fieldApi }) => {
        if (fieldApi.state.meta.errorMap.onServer) fieldApi.setMeta((meta) => ({ ...meta, errorMap: { ...meta.errorMap, onServer: undefined } }))
      },
    },
    validators: {
      onDynamic: ({ value }) => {
        const problem = amountProblem(value.amount, value.currency || defaultCurrency)
        return problem ? { fields: { amount: problem } } : undefined
      },
    },
    onSubmit: async ({ value, formApi }) => {
      setServerError(undefined)
      try {
        const session = await create.mutateAsync({
          accountId,
          environment: paymentsEnvironment(mode),
          amount: exactAmount(value.amount, value.currency || defaultCurrency),
          currencyCode: value.currency || defaultCurrency,
          description: value.description.trim(),
          externalId: value.reference.trim(),
          customerDetails: { name: value.name.trim(), email: value.email.trim(), phone: value.phone.trim() },
          ttl: { seconds: seconds(value.ttl), nanos: 0 },
        })
        await Promise.all([PaymentIntentService, CheckoutSessionService].map((schema) => queryClient.invalidateQueries({ queryKey: createConnectQueryKey({ schema, cardinality: undefined }) })))
        onCreated(session)
      } catch (err) {
        const fields = fieldProblems(err)
        const placed = ([["amount", fields.amount ?? fields.currency_code], ["description", fields.description], ["reference", fields.external_id], ["name", fields["customer_details.name"]], ["email", fields["customer_details.email"]], ["phone", fields["customer_details.phone"]]] as const).filter(([, message]) => message !== undefined)
        for (const [name, message] of placed) formApi.setFieldMeta(name, (meta) => ({ ...meta, errorMap: { ...meta.errorMap, onServer: message } }))
        if (placed.length === 0) setServerError(problemOf(err).message)
      }
    },
  })
  const currency = useStore(form.store, (s) => s.values.currency) || defaultCurrency
  const amount = useStore(form.store, (s) => s.values.amount).trim()
  const submitting = useStore(form.store, (s) => s.isSubmitting)

  return (
    <form
      noValidate
      onSubmit={(e) => {
        e.preventDefault()
        void form.handleSubmit()
      }}
      className="contents"
    >
      <DialogHeader>
        <DialogTitle>{m.payment_new_title()}</DialogTitle>
        <DialogDescription>{m.payment_new_body()}</DialogDescription>
      </DialogHeader>
      <div className="-mx-6 max-h-[60svh] overflow-y-auto px-6">
        <FieldGroup className="py-1">
          {loaded && currencies.length === 0 && <NoGatewayAlert accountId={accountId} segment={segment} />}
          <form.Field name="amount">
            {(field) => {
              const error = visibleError(field.state.meta, field.form.state.submissionAttempts > 0)
              return (
                <Field data-invalid={error !== undefined}>
                  <FieldLabel htmlFor="payment-amount">{m.payments_amount()}</FieldLabel>
                  <form.Field name="currency">
                    {(c) => <AmountInput id="payment-amount" autoFocus amount={field.state.value} currency={currency} currencies={currencies} invalid={error !== undefined} onAmount={field.handleChange} onCurrency={c.handleChange} onBlur={field.handleBlur} />}
                  </form.Field>
                  {error && <FieldError>{error}</FieldError>}
                </Field>
              )
            }}
          </form.Field>
          <form.AppField name="description">{(f) => <f.TextField id="payment-description" label={m.payments_description()} maxLength={500} autoComplete="off" hint={m.link_description_hint()} />}</form.AppField>
          <form.AppField name="reference">{(f) => <f.TextField id="payment-reference" label={m.payment_new_reference()} maxLength={200} dir="ltr" autoComplete="off" hint={m.payment_new_reference_hint()} />}</form.AppField>
          <FieldSet>
            <FieldLegend variant="label">{m.payment_new_customer()}</FieldLegend>
            <FieldDescription>{m.payment_new_customer_hint()}</FieldDescription>
            <FieldGroup className="gap-4">
              <form.AppField name="name">{(f) => <f.TextField id="payment-name" label={m.payment_customer_name()} maxLength={200} autoComplete="off" />}</form.AppField>
              <div className="grid gap-4 sm:grid-cols-2">
                <form.AppField name="email">{(f) => <f.TextField id="payment-email" label={m.payment_customer_email()} type="email" inputMode="email" dir="ltr" maxLength={254} autoComplete="off" />}</form.AppField>
                <form.AppField name="phone">{(f) => <f.TextField id="payment-phone" label={m.payment_customer_phone()} type="tel" inputMode="tel" dir="ltr" maxLength={20} placeholder="+966" autoComplete="off" />}</form.AppField>
              </div>
            </FieldGroup>
          </FieldSet>
          <form.Field name="ttl">
            {(field) => (
              <Field>
                <FieldLabel htmlFor="payment-ttl">{m.payment_new_ttl()}</FieldLabel>
                <Select value={field.state.value} onValueChange={field.handleChange}>
                  <SelectTrigger id="payment-ttl" className="w-48">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {lifetimes.map((l) => (
                      <SelectItem key={l.value} value={l.value}>
                        {l.label()}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </Field>
            )}
          </form.Field>
        </FieldGroup>
      </div>
      {serverError && (
        <p role="alert" className="text-sm text-destructive">
          {serverError}
        </p>
      )}
      <DialogFooter>
        <Button type="submit" disabled={submitting}>
          {submitting && <CircleNotch className="animate-spin" />}
          {amountProblem(amount, currency) ? m.payment_new_submit_plain() : m.payment_new_submit({ amount: isolate(formatMoney(amount, currency)) })}
        </Button>
      </DialogFooter>
    </form>
  )
}

function Created({ session, onDone }: { session: CheckoutSession; onDone: () => void }) {
  const navigate = useNavigate()
  const { accountId = "", mode } = useParams({ strict: false })
  const intent = session.paymentIntent
  return (
    <>
      <DialogHeader>
        <span className="mb-1 flex size-10 items-center justify-center rounded-full bg-success-soft text-success">
          <CheckCircle weight="fill" className="size-6" />
        </span>
        <DialogTitle>{m.payment_new_created()}</DialogTitle>
        <DialogDescription>{m.payment_new_created_body({ amount: intent ? isolate(formatMoney(intent.amount, intent.currencyCode)) : "", time: isolate(formatDateTime(session.expireTime)) })}</DialogDescription>
      </DialogHeader>
      <div className="flex min-w-0 items-center gap-1 rounded-lg border bg-muted/50 p-1 ps-3">
        <span className="min-w-0 flex-1 truncate font-mono text-xs" dir="ltr">
          {session.url}
        </span>
        <CopyButton value={session.url} label={m.common_copy_link()} size="sm" variant="outline">
          {m.common_copy_link()}
        </CopyButton>
        <Button asChild size="sm" variant="ghost">
          <a href={session.url} target="_blank" rel="noreferrer" aria-label={m.link_open()}>
            <ArrowSquareOut />
          </a>
        </Button>
      </div>
      <DialogFooter>
        {intent && (
          <Button
            variant="outline"
            onClick={() => {
              onDone()
              void navigate({ to: "/$accountId/{-$mode}/payments/$paymentId", params: { accountId, mode, paymentId: intent.id } })
            }}
          >
            {m.payment_new_view()}
          </Button>
        )}
        <Button onClick={onDone}>{m.common_done()}</Button>
      </DialogFooter>
    </>
  )
}

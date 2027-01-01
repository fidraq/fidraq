import { useEffect, useLayoutEffect, useRef, useState } from "react"
import { createFileRoute, useBlocker, useNavigate } from "@tanstack/react-router"
import { useQueryClient } from "@tanstack/react-query"
import { createConnectQueryKey, useMutation } from "@connectrpc/connect-query"
import { timestampFromDate } from "@bufbuild/protobuf/wkt"
import { useStore } from "@tanstack/react-form"
import { CalendarBlank, CircleNotch } from "@phosphor-icons/react"
import { toast } from "sonner"
import { createPaymentLink } from "@fidraq/proto/fidraq/payments/v1/payment_links-PaymentLinkService_connectquery"
import { PaymentLinkService } from "@fidraq/proto/fidraq/payments/v1/payment_links_pb"
import { CustomerFields_Requirement as Ask } from "@fidraq/proto/fidraq/payments/v1/types_pb"
import { fieldProblems, problemOf } from "@/core/errors"
import { paymentsEnvironment } from "@/core/mode"
import { checkoutHost, checkoutUrl } from "@/core/config"
import { cn } from "cn"
import { useAppForm } from "@/components/form/form"
import { EditorLayout, PreviewPanel } from "@/components/app/Editor"
import { UnsavedChangesDialog } from "@/components/app/UnsavedChangesDialog"
import { LocalCalendar } from "@/components/app/LocalCalendar"
import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Switch } from "@/components/ui/switch"
import { Textarea } from "@/components/ui/textarea"
import { AmountInput } from "@/components/app/AmountInput"
import { useCurrencies } from "@/hooks/use-currencies"
import { ExpiryNote } from "@/components/app/ExpiryNote"
import { NoGatewayAlert } from "@/components/app/NoGatewayAlert"
import { exactAmount, amountProblem } from "@/lib/money"
import { calendarDate, dayFromCalendar, dayOf, endOfDayIn } from "@/lib/time"
import { getLocale } from "@/paraglide/runtime"
import { intlLocale } from "@/lib/format"
import { m } from "@/paraglide/messages"
import { useTimeZone } from "@/core/timezone"
import { liveValidation, visibleError } from "@/components/form/validation"
import { useCurrentAccount } from "@/core/workspace/current"

export const Route = createFileRoute("/_app/$accountId/{-$mode}/links/new")({
  component: NewLink,
})

const maxDescription = 500

const contacts = {
  email: { email: Ask.REQUIRED, phone: Ask.OFF, label: () => m.link_ask_email() },
  phone: { email: Ask.OFF, phone: Ask.REQUIRED, label: () => m.link_ask_phone() },
  both: { email: Ask.REQUIRED, phone: Ask.REQUIRED, label: () => m.link_ask_both() },
} as const

type Contact = keyof typeof contacts

const contactKeys: Contact[] = ["email", "phone", "both"]

function isContact(value: string): value is Contact {
  return value in contacts
}

function customerFields(contact: Contact, askName: boolean) {
  return { name: askName ? Ask.REQUIREMENT_UNSPECIFIED : Ask.OFF, email: contacts[contact].email, phone: contacts[contact].phone }
}

function NewLink() {
  useTimeZone()
  const { accountId, mode: segment } = Route.useParams()
  const { mode } = Route.useRouteContext()
  const { account } = useCurrentAccount()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const create = useMutation(createPaymentLink)
  const keys = useRef(new Map<string, string>())
  const { loaded, currencies, defaultCurrency } = useCurrencies(accountId, mode)
  const [created, setCreated] = useState(false)
  const [today] = useState(() => calendarDate(dayOf(new Date())))
  const [calendarOpen, setCalendarOpen] = useState(false)

  const [serverError, setServerError] = useState<string | undefined>(undefined)
  const form = useAppForm({
    defaultValues: { description: "", amount: "", currency: "", expires: false, expireDay: undefined as Date | undefined, contact: "email" as Contact, askName: true },
    validationLogic: liveValidation(),
    listeners: {
      onChange: ({ fieldApi }) => {
        if (fieldApi.state.meta.errorMap.onServer) fieldApi.setMeta((meta) => ({ ...meta, errorMap: { ...meta.errorMap, onServer: undefined } }))
      },
    },
    validators: {
      onDynamic: ({ value }) => {
        const currency = value.currency || defaultCurrency
        const fields: Record<string, string> = {}
        if (value.description.trim() === "") fields.description = m.link_description_required()
        const amount = amountProblem(value.amount, currency)
        if (amount) fields.amount = amount
        if (value.expires && !value.expireDay) fields.expireDay = m.link_expiry_pick()
        return Object.keys(fields).length > 0 ? { fields } : undefined
      },
    },
    onSubmit: async ({ value, formApi }) => {
      setServerError(undefined)
      try {
        const request = {
          accountId,
          environment: paymentsEnvironment(mode),
          description: value.description.trim(),
          amount: exactAmount(value.amount, value.currency || defaultCurrency),
          currencyCode: value.currency || defaultCurrency,
          expireTime: value.expires && value.expireDay ? timestampFromDate(endOfDayIn(dayFromCalendar(value.expireDay))) : undefined,
          customerFields: customerFields(value.contact, value.askName),
        }
        const sent = JSON.stringify({ ...request, expireTime: request.expireTime?.seconds.toString() })
        const idempotencyKey = keys.current.get(sent) ?? crypto.randomUUID()
        keys.current.set(sent, idempotencyKey)
        const link = await create.mutateAsync({ ...request, idempotencyKey })
        setCreated(true)
        await queryClient.invalidateQueries({ queryKey: createConnectQueryKey({ schema: PaymentLinkService, cardinality: undefined }) })
        toast.success(m.link_created_toast())
        void navigate({ to: "/$accountId/{-$mode}/links/$linkId", params: { accountId, mode: segment, linkId: link.id } })
      } catch (err) {
        const fields = fieldProblems(err)
        const placed = ([["description", fields.description], ["amount", fields.amount ?? fields.currency_code], ["expireDay", fields.expire_time]] as const).filter(([, message]) => message !== undefined)
        for (const [name, message] of placed) formApi.setFieldMeta(name, (meta) => ({ ...meta, errorMap: { ...meta.errorMap, onServer: message } }))
        if (placed.length === 0) setServerError(problemOf(err).message)
      }
    },
  })

  const values = useStore(form.store, (s) => s.values)
  const dirty = useStore(form.store, (s) => s.isDirty)
  const submitting = useStore(form.store, (s) => s.isSubmitting)
  const currency = values.currency || defaultCurrency

  const blocker = useBlocker({ shouldBlockFn: () => dirty && !created, enableBeforeUnload: () => dirty && !created, withResolver: true })

  const close = () => void navigate({ to: "/$accountId/{-$mode}/links", params: { accountId, mode: segment } })

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape" && !document.querySelector("[role=dialog], [role=alertdialog], [role=listbox], [data-radix-popper-content-wrapper]")) close()
      if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
        e.preventDefault()
        void form.handleSubmit()
      }
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
  })

  const preview = {
    merchant: account.displayName,
    description: values.description.trim(),
    amount: amountProblem(values.amount, currency) ? exactAmount("0", currency) : exactAmount(values.amount, currency),
    currency,
    testMode: mode === "test",
  }

  return (
    <div className="fixed inset-x-0 top-(--frame) bottom-0 z-40 flex">
      <EditorLayout
        title={m.link_create_title()}
        onClose={close}
        action={
          <Button onClick={() => void form.handleSubmit()} disabled={submitting}>
            {submitting && <CircleNotch className="animate-spin" />}
            {m.link_create_submit()}
          </Button>
        }
        form={
          <form
            noValidate
            onSubmit={(e) => {
              e.preventDefault()
              void form.handleSubmit()
            }}
            className="mx-auto flex max-w-lg flex-col gap-8"
          >
            {loaded && currencies.length === 0 && <NoGatewayAlert accountId={accountId} segment={segment} />}
            <FieldGroup>
              <form.Field name="description">
                {(field) => {
                  const error = visibleError(field.state.meta, field.form.state.submissionAttempts > 0)
                  return (
                    <Field data-invalid={error !== undefined}>
                      <FieldLabel htmlFor="description">{m.link_what()}</FieldLabel>
                      <Textarea
                        id="description"
                        autoFocus
                        rows={2}
                        maxLength={maxDescription}
                        placeholder={m.link_what_placeholder()}
                        value={field.state.value}
                        onChange={(e) => field.handleChange(e.target.value)}
                        onBlur={field.handleBlur}
                        aria-invalid={error !== undefined}
                      />
                      {error ? <FieldError>{error}</FieldError> : <FieldDescription>{m.link_description_hint()}</FieldDescription>}
                    </Field>
                  )
                }}
              </form.Field>
              <form.Field name="amount">
                {(field) => {
                  const error = visibleError(field.state.meta, field.form.state.submissionAttempts > 0)
                  return (
                    <Field data-invalid={error !== undefined}>
                      <FieldLabel htmlFor="amount">{m.link_price()}</FieldLabel>
                      <form.Field name="currency">
                        {(c) => <AmountInput id="amount" amount={field.state.value} currency={currency} currencies={currencies} invalid={error !== undefined} onAmount={field.handleChange} onCurrency={c.handleChange} onBlur={field.handleBlur} />}
                      </form.Field>
                      {error && <FieldError>{error}</FieldError>}
                    </Field>
                  )
                }}
              </form.Field>
            </FieldGroup>
            <section className="flex flex-col gap-4 border-t border-border-subtle pt-6">
              <h2 className="text-sm font-semibold">{m.link_options()}</h2>
              <form.Field name="expires">
                {(field) => (
                  <label className="flex cursor-pointer items-start gap-3">
                    <Switch checked={field.state.value} onCheckedChange={(on) => {
                      field.handleChange(on)
                      if (on && !form.getFieldValue("expireDay")) setCalendarOpen(true)
                    }} className="mt-0.5" />
                    <span className="grid gap-0.5">
                      <span className="text-sm font-medium">{m.link_expiry_toggle()}</span>
                      <ExpiryNote day={values.expires ? values.expireDay : undefined} />
                    </span>
                  </label>
                )}
              </form.Field>
              {values.expires && (
                <form.Field name="expireDay">
                  {(field) => {
                    const error = visibleError(field.state.meta, field.form.state.submissionAttempts > 0)
                    return (
                      <Field data-invalid={error !== undefined} className="ps-12">
                        <Popover open={calendarOpen} onOpenChange={setCalendarOpen}>
                          <PopoverTrigger asChild>
                            <Button variant="outline" className="w-60 justify-start font-normal" aria-invalid={error !== undefined}>
                              <CalendarBlank className="text-muted-foreground" />
                              {field.state.value ? field.state.value.toLocaleDateString(intlLocale(), { dateStyle: "long" }) : <span className="text-muted-foreground">{m.link_expiry_pick_day()}</span>}
                            </Button>
                          </PopoverTrigger>
                          <PopoverContent align="start" className="w-auto p-0">
                            <LocalCalendar
                              mode="single"
                              selected={field.state.value}
                              onSelect={(day) => {
                                field.handleChange(day)
                                setCalendarOpen(false)
                              }}
                              disabled={{ before: today }}
                              autoFocus
                            />
                          </PopoverContent>
                        </Popover>
                        {error && <FieldError>{error}</FieldError>}
                      </Field>
                    )
                  }}
                </form.Field>
              )}
            </section>
            <section className="flex flex-col gap-4 border-t border-border-subtle pt-6">
              <h2 className="text-sm font-semibold">{m.link_ask_title()}</h2>
              <form.Field name="contact">
                {(field) => (
                  <Field>
                    <FieldLabel htmlFor="contact">{m.link_ask_contact()}</FieldLabel>
                    <Select value={field.state.value} onValueChange={(v) => isContact(v) && field.handleChange(v)}>
                      <SelectTrigger id="contact" className="w-full">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {contactKeys.map((key) => (
                          <SelectItem key={key} value={key}>
                            {contacts[key].label()}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                    <FieldDescription>{m.link_ask_contact_hint()}</FieldDescription>
                  </Field>
                )}
              </form.Field>
              <form.Field name="askName">
                {(field) => (
                  <label className="flex cursor-pointer items-start gap-3">
                    <Switch checked={field.state.value} onCheckedChange={field.handleChange} className="mt-0.5" />
                    <span className="grid gap-0.5">
                      <span className="text-sm font-medium">{m.link_ask_name()}</span>
                      <span className="text-sm text-muted-foreground">{m.link_ask_name_hint()}</span>
                    </span>
                  </label>
                )}
              </form.Field>
            </section>
            {serverError && (
              <p role="alert" className="text-sm text-destructive">
                {serverError}
              </p>
            )}
            <button type="submit" hidden />
          </form>
        }
        preview={<PreviewPanel host={checkoutHost}>{() => <LinkPreview src={previewSource(customerFields(values.contact, values.askName))} values={preview} />}</PreviewPanel>}
      />
      <UnsavedChangesDialog open={blocker.status === "blocked"} onStay={() => blocker.reset?.()} onLeave={() => blocker.proceed?.()} />
    </div>
  )
}

type PreviewValues = { merchant: string; description: string; amount: string; currency: string; testMode: boolean }

const asked: Partial<Record<Ask, string>> = { [Ask.OFF]: "off", [Ask.OPTIONAL]: "optional", [Ask.REQUIRED]: "required" }

function previewSource(fields: ReturnType<typeof customerFields>) {
  const query = new URLSearchParams({ lang: getLocale() })
  for (const [name, ask] of Object.entries(fields)) {
    const value = asked[ask]
    if (value) query.set(name, value)
  }
  return `${checkoutUrl}/l/preview?${query.toString()}`
}

function framesIn(element: HTMLElement | null) {
  return Array.from(element?.querySelectorAll("iframe") ?? [])
}

function LinkPreview({ src, values }: { src: string; values: PreviewValues }) {
  const container = useRef<HTMLDivElement>(null)
  const latest = useRef(values)
  const wanted = useRef(src)
  const [shown, setShown] = useState<{ src: string; swapped: boolean } | null>(null)

  useLayoutEffect(() => {
    wanted.current = src
  }, [src])

  useEffect(() => {
    latest.current = values
    for (const frame of framesIn(container.current)) frame.contentWindow?.postMessage({ fidraq: "fidraq.v1", type: "link_preview", values }, "*")
  }, [values])

  useEffect(() => {
    const onMessage = (event: MessageEvent) => {
      const data: unknown = event.data
      if (event.source === null || typeof data !== "object" || data === null || !("type" in data)) return
      const frame = framesIn(container.current).find((f) => f.contentWindow === event.source)
      if (!frame) return
      if (data.type === "link_preview_ready") frame.contentWindow?.postMessage({ fidraq: "fidraq.v1", type: "link_preview", values: latest.current }, "*")
      const source = frame.dataset.source
      if (data.type === "link_preview_shown" && source === wanted.current) setShown((before) => (before?.src === source ? before : { src: source, swapped: before !== null }))
    }
    window.addEventListener("message", onMessage)
    return () => window.removeEventListener("message", onMessage)
  }, [])

  const mounted = [...new Set([shown?.src, src])].filter((source) => source !== undefined)
  const fadeIn = shown !== null && !shown.swapped
  return (
    <div ref={container} className="relative size-full">
      {mounted.map((source) => {
        const visible = source === shown?.src
        return (
          <iframe
            key={source}
            data-source={source}
            src={source}
            title={visible ? m.preview_title() : undefined}
            inert={!visible}
            tabIndex={-1}
            className={cn("absolute inset-0 size-full border-0", visible ? "opacity-100" : "pointer-events-none opacity-0", visible && fadeIn && "transition-opacity duration-200")}
            sandbox="allow-scripts"
          />
        )
      })}
    </div>
  )
}

import { useState, type ReactNode } from "react"
import { createFileRoute } from "@tanstack/react-router"
import { useQueryClient, useSuspenseQuery } from "@tanstack/react-query"
import { createConnectQueryKey, useMutation } from "@connectrpc/connect-query"
import { ConnectError } from "@connectrpc/connect"
import { Bank, Check, DotsThree, Plus, WarningCircle } from "@phosphor-icons/react"
import { cn } from "cn"
import { toast } from "sonner"
import {
  activateGateway,
  createGateway,
  deactivateGateway,
  deleteGateway,
  listGateways,
  refreshGatewayCapabilities,
  setGatewayPassword,
  updateGateway,
} from "@/gen/fidraq/dashboard/gateway/v1/gateway-GatewayService_connectquery"
import { GatewayCheckFailedSchema, GatewayService, type Gateway } from "@/gen/fidraq/dashboard/gateway/v1/gateway_pb"
import { queryOf } from "@/core/api/queries"
import { problemOf } from "@/core/errors"
import { gatewayEnvironment, paymentsEnvironment, type Mode } from "@/core/mode"
import { updatePaymentSettings } from "@/gen/fidraq/payments/v1/payment_settings-PaymentSettingsService_connectquery"
import { PaymentSettingsService } from "@/gen/fidraq/payments/v1/payment_settings_pb"
import { useCurrencies } from "@/hooks/use-currencies"
import { fractionDigits } from "@/lib/money"
import { useAppForm } from "@/components/form/form"
import { EmptyState, PageHeader } from "@/components/app/states"
import { StatusBadge } from "@/components/app/StatusBadge"
import { Button } from "@/components/ui/button"
import { Alert, AlertAction, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Sheet, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import { formatDateTime } from "@/lib/format"
import { oneOf } from "@/lib/oneOf"
import { brandName } from "@/lib/payments"
import { hostFrom, isHost } from "@/lib/host"
import { m } from "@/paraglide/messages"
import { useTimeZone } from "@/core/timezone"

const gatewaysQuery = (accountId: string, mode: Mode) => queryOf(listGateways, { accountId, environment: gatewayEnvironment(mode), pageSize: 50 })

export const Route = createFileRoute("/_app/$accountId/{-$mode}/settings/gateways")({
  loader: ({ context, params }) => context.queryClient.ensureQueryData(gatewaysQuery(params.accountId, context.mode)),
  component: Gateways,
})

function useRefreshGateways() {
  const queryClient = useQueryClient()
  return () => Promise.all([GatewayService, PaymentSettingsService].map((schema) => queryClient.invalidateQueries({ queryKey: createConnectQueryKey({ schema, cardinality: undefined }) })))
}

function checkFailed(err: unknown): Gateway | undefined {
  if (!(err instanceof ConnectError)) return undefined
  return err.findDetails(GatewayCheckFailedSchema).at(0)?.gateway
}

function Gateways() {
  useTimeZone()
  const { accountId } = Route.useParams()
  const { mode } = Route.useRouteContext()
  const { data } = useSuspenseQuery(gatewaysQuery(accountId, mode))
  const [connecting, setConnecting] = useState(false)
  const connect = (
    <Button onClick={() => setConnecting(true)}>
      <Plus />
      {m.gateway_connect()}
    </Button>
  )
  return (
    <>
      <PageHeader title={m.nav_gateways()} actions={data.gateways.length > 0 ? connect : undefined}>
        <p className="max-w-2xl text-sm text-muted-foreground">{mode === "test" ? m.gateways_intro_test() : m.gateways_intro_live()}</p>
      </PageHeader>
      {data.gateways.length > 0 && <DefaultCurrency accountId={accountId} mode={mode} />}
      {data.gateways.length === 0 ? (
        <EmptyState title={m.gateways_empty_title()} body={m.gateways_empty_body()} action={connect} />
      ) : (
        <ul className="flex flex-col gap-4">
          {data.gateways.map((gateway) => (
            <GatewayCard key={gateway.id} gateway={gateway} others={data.gateways.filter((g) => g.id !== gateway.id)} />
          ))}
        </ul>
      )}
      <ConnectSheet open={connecting} onOpenChange={setConnecting} />
    </>
  )
}

function GatewayState({ gateway }: { gateway: Gateway }) {
  if (gateway.checkFailTime) return <StatusBadge tone="danger">{m.gateway_check_failed()}</StatusBadge>
  if (gateway.routedCurrencyCodes.length > 0) return <StatusBadge tone="success">{m.gateway_active()}</StatusBadge>
  return <StatusBadge tone="neutral">{m.gateway_inactive()}</StatusBadge>
}

function GatewayCard({ gateway, others }: { gateway: Gateway; others: Gateway[] }) {
  const refresh = useRefreshGateways()
  const check = useMutation(refreshGatewayCapabilities)
  const activate = useMutation(activateGateway)
  const deactivate = useMutation(deactivateGateway)
  const [dialog, setDialog] = useState<"password" | "rename" | "remove" | "take" | undefined>()

  const run = async (action: () => Promise<unknown>, done: string) => {
    try {
      await action()
      toast.success(done)
    } catch (err) {
      toast.error(problemOf(err).message)
    }
    await refresh()
  }
  const checkAgain = () => run(() => check.mutateAsync({ gatewayId: gateway.id }), m.gateway_check_passed())
  const capabilities = gateway.capabilities
  const accepted = (capabilities?.currencyCodes.filter((code) => fractionDigits(code) !== undefined) ?? []).toSorted()
  const elsewhere = accepted.filter((code) => !gateway.routedCurrencyCodes.includes(code))
  const canTake = elsewhere.length > 0 && !gateway.checkFailTime
  const moves = others.flatMap((other) => {
    const codes = other.routedCurrencyCodes.filter((code) => accepted.includes(code))
    return codes.length > 0 ? [{ from: other.displayName, codes }] : []
  })
  const activateNow = () => void run(() => activate.mutateAsync({ gatewayId: gateway.id }), m.gateway_activated({ currencies: accepted.join(", ") }))
  const take = () => (moves.length > 0 ? setDialog("take") : activateNow())
  const busy = check.isPending || activate.isPending || deactivate.isPending

  return (
    <li className="rounded-lg border">
      <div className="flex items-start gap-4 p-4">
        <span className="flex size-10 shrink-0 items-center justify-center rounded-md bg-muted">
          <Bank className="size-5" />
        </span>
        <div className="flex min-w-0 flex-1 flex-col gap-1">
          <span className="flex flex-wrap items-center gap-2">
            <span className="text-card-title">{gateway.displayName}</span>
            <GatewayState gateway={gateway} />
          </span>
          <span className="flex min-w-0 flex-wrap gap-x-3 text-sm text-muted-foreground">
            <span>{m.gateway_mpgs()}</span>
            <span className="truncate" dir="ltr">
              {gateway.host}
            </span>
          </span>
        </div>
        <div className="flex shrink-0 items-center gap-2">
          {canTake && (
            <Button variant="outline" disabled={busy} onClick={take} className="max-sm:hidden">
              {m.gateway_activate()}
            </Button>
          )}
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button variant="ghost" size="icon" aria-label={m.gateway_actions({ name: gateway.displayName })}>
                <DotsThree weight="bold" />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-52">
              <DropdownMenuItem disabled={busy} onSelect={() => void checkAgain()}>
                {m.gateway_check_again()}
              </DropdownMenuItem>
              {canTake && (
                <DropdownMenuItem disabled={busy} onSelect={take}>
                  {m.gateway_activate()}
                </DropdownMenuItem>
              )}
              {gateway.routedCurrencyCodes.length > 0 && (
                <DropdownMenuItem disabled={busy} onSelect={() => void run(() => deactivate.mutateAsync({ gatewayId: gateway.id }), m.gateway_deactivated())}>
                  {m.gateway_deactivate()}
                </DropdownMenuItem>
              )}
              <DropdownMenuItem onSelect={() => setDialog("password")}>{m.gateway_change_password()}</DropdownMenuItem>
              <DropdownMenuItem onSelect={() => setDialog("rename")}>{m.gateway_rename()}</DropdownMenuItem>
              <DropdownMenuSeparator />
              <DropdownMenuItem variant="destructive" onSelect={() => setDialog("remove")}>
                {m.gateway_remove()}
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
      </div>

      {gateway.checkFailTime && (
        <div className="px-4 pb-4">
          <Alert variant="destructive">
            <WarningCircle />
            <AlertTitle>{m.gateway_check_failed_title()}</AlertTitle>
            <AlertDescription>
              <p>{gateway.checkFailureMessage || m.error_generic()}</p>
              <p className="text-xs">{m.gateway_checked_at({ at: formatDateTime(gateway.checkFailTime) })}</p>
            </AlertDescription>
            <AlertAction>
              <Button variant="outline" disabled={busy} onClick={() => void checkAgain()}>
                {m.gateway_check_again()}
              </Button>
            </AlertAction>
          </Alert>
        </div>
      )}

      <dl className="grid gap-x-6 gap-y-3 border-t px-4 py-3 text-sm sm:grid-cols-2 lg:grid-cols-4">
        <Fact label={m.gateway_merchant_id()}>
          <span className="font-mono text-xs" dir="ltr">
            {gateway.merchantId}
          </span>
        </Fact>
        <Fact label={m.gateway_cards()}>{capabilities && capabilities.cardBrands.length > 0 ? <span dir="ltr">{capabilities.cardBrands.map(brandName).join(", ")}</span> : "—"}</Fact>
        <Fact label={m.gateway_currencies()}>
          {accepted.length > 0 ? (
            <span className="flex flex-wrap gap-1.5">
              {accepted.map((code) => {
                const routed = gateway.routedCurrencyCodes.includes(code)
                return (
                  <span key={code} dir="ltr" title={routed ? m.gateway_currency_routed({ currency: code }) : m.gateway_currency_elsewhere({ currency: code })} className={cn("inline-flex items-center gap-1 rounded-md border px-1.5 py-0.5 text-xs font-medium", routed ? "border-success/30 bg-success/10 text-foreground" : "border-dashed text-muted-foreground")}>
                    {routed && <Check weight="bold" className="size-3 text-success" />}
                    {code}
                    <span className="sr-only">{routed ? m.gateway_currency_routed({ currency: code }) : m.gateway_currency_elsewhere({ currency: code })}</span>
                  </span>
                )
              })}
            </span>
          ) : (
            "—"
          )}
        </Fact>
        <Fact label={m.gateway_last_check()}>{gateway.capabilitiesCheckTime ? formatDateTime(gateway.capabilitiesCheckTime) : "—"}</Fact>
      </dl>

      <PasswordDialog gateway={gateway} open={dialog === "password"} onOpenChange={(open) => setDialog(open ? "password" : undefined)} />
      <RenameDialog key={gateway.displayName} gateway={gateway} open={dialog === "rename"} onOpenChange={(open) => setDialog(open ? "rename" : undefined)} />
      <RemoveDialog gateway={gateway} open={dialog === "remove"} onOpenChange={(open) => setDialog(open ? "remove" : undefined)} />
      <AlertDialog open={dialog === "take"} onOpenChange={(open) => setDialog(open ? "take" : undefined)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{m.gateway_take_title({ name: gateway.displayName })}</AlertDialogTitle>
            <AlertDialogDescription asChild>
              <div className="flex flex-col gap-2">
                {moves.map((move) => (
                  <p key={move.from}>{m.gateway_take_move({ currencies: move.codes.join(", "), from: move.from })}</p>
                ))}
                <p>{m.gateway_take_body()}</p>
              </div>
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{m.common_cancel()}</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => {
                setDialog(undefined)
                activateNow()
              }}
            >
              {m.gateway_activate()}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </li>
  )
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex min-w-0 flex-col gap-0.5">
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd className="truncate">{children}</dd>
    </div>
  )
}

const hosts = ["credimax", "ap", "eu", "na", "other"] as const
type HostChoice = (typeof hosts)[number]

const hostOf: Record<Exclude<HostChoice, "other">, string> = {
  credimax: "credimax.gateway.mastercard.com",
  ap: "ap-gateway.mastercard.com",
  eu: "eu-gateway.mastercard.com",
  na: "na-gateway.mastercard.com",
}

const hostLabels: Record<HostChoice, () => string> = {
  credimax: m.gateway_host_credimax,
  ap: m.gateway_host_ap,
  eu: m.gateway_host_eu,
  na: m.gateway_host_na,
  other: m.gateway_host_other,
}

function required(label: string) {
  return { onChange: ({ value }: { value: string }) => (value.trim() ? undefined : m.form_required({ field: label })) }
}

function ConnectSheet({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { accountId } = Route.useParams()
  const { mode } = Route.useRouteContext()
  const refresh = useRefreshGateways()
  const create = useMutation(createGateway)
  const [choice, setChoice] = useState<HostChoice>("credimax")
  const form = useAppForm({
    defaultValues: { displayName: "", host: "", merchantId: "", password: "" },
    validators: {
      onSubmitAsync: async ({ value }) => {
        const host = choice === "other" ? hostFrom(value.host) : hostOf[choice]
        try {
          await create.mutateAsync({
            accountId,
            environment: gatewayEnvironment(mode),
            displayName: value.displayName.trim(),
            credentials: { case: "mpgs", value: { host, merchantId: value.merchantId.trim(), password: value.password } },
          })
          toast.success(m.gateway_connected())
        } catch (err) {
          if (!checkFailed(err)) return problemOf(err).message
          toast.error(m.gateway_saved_check_failed())
        }
        await refresh()
        onOpenChange(false)
        form.reset()
        return undefined
      },
    },
  })

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent className="gap-0 data-[side=right]:w-full data-[side=right]:sm:max-w-md">
        <SheetHeader className="border-b">
          <SheetTitle>{m.gateway_connect_title()}</SheetTitle>
          <SheetDescription>{mode === "test" ? m.gateway_connect_body_test() : m.gateway_connect_body_live()}</SheetDescription>
        </SheetHeader>
        <form
          noValidate
          className="flex flex-1 flex-col overflow-hidden"
          onSubmit={(e) => {
            e.preventDefault()
            void form.handleSubmit()
          }}
        >
          <div className="flex flex-1 flex-col gap-5 overflow-y-auto p-4">
            <form.AppField name="displayName" validators={required(m.gateway_name())}>
              {(field) => <field.TextField label={m.gateway_name()} placeholder={m.gateway_name_placeholder()} autoComplete="off" />}
            </form.AppField>
            <div className="grid gap-2">
              <Label htmlFor="gateway-host">{m.gateway_host()}</Label>
              <Select value={choice} onValueChange={(v) => setChoice(oneOf(hosts, v) ?? "credimax")}>
                <SelectTrigger id="gateway-host" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {hosts.map((h) => (
                    <SelectItem key={h} value={h}>
                      {hostLabels[h]()}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              <p className="text-xs text-muted-foreground" dir="ltr">
                {choice === "other" ? m.gateway_host_other_hint() : hostOf[choice]}
              </p>
            </div>
            {choice === "other" && (
              <form.AppField
                name="host"
                validators={{ onChange: ({ value }) => (isHost(hostFrom(value)) ? undefined : m.gateway_host_invalid()) }}
              >
                {(field) => <field.TextField label={m.gateway_host_address()} placeholder="yourbank.gateway.mastercard.com" autoComplete="off" spellCheck={false} dir="ltr" />}
              </form.AppField>
            )}
            <form.AppField name="merchantId" validators={required(m.gateway_merchant_id())}>
              {(field) => <field.TextField label={m.gateway_merchant_id()} placeholder={mode === "test" ? "TEST1234567" : "1234567"} autoComplete="off" spellCheck={false} dir="ltr" />}
            </form.AppField>
            <form.AppField name="password" validators={required(m.gateway_password())}>
              {(field) => <field.TextField label={m.gateway_password()} type="password" autoComplete="new-password" dir="ltr" />}
            </form.AppField>
            <p className="text-xs text-muted-foreground">{m.gateway_password_hint()}</p>
          </div>
          <SheetFooter className="border-t">
            <form.AppForm>
              <form.FormError />
              <form.SubmitButton pending={m.gateway_checking()}>{m.gateway_connect_submit()}</form.SubmitButton>
            </form.AppForm>
          </SheetFooter>
        </form>
      </SheetContent>
    </Sheet>
  )
}

function PasswordDialog({ gateway, open, onOpenChange }: { gateway: Gateway; open: boolean; onOpenChange: (open: boolean) => void }) {
  const refresh = useRefreshGateways()
  const save = useMutation(setGatewayPassword)
  const form = useAppForm({
    defaultValues: { password: "" },
    validators: {
      onSubmitAsync: async ({ value }) => {
        try {
          await save.mutateAsync({ gatewayId: gateway.id, password: value.password })
        } catch (err) {
          return checkFailed(err) ? m.gateway_password_refused() : problemOf(err).message
        }
        toast.success(m.gateway_password_saved())
        await refresh()
        onOpenChange(false)
        form.reset()
        return undefined
      },
    },
  })
  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) {
          form.reset()
          save.reset()
        }
        onOpenChange(next)
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{m.gateway_change_password()}</DialogTitle>
          <DialogDescription>{m.gateway_password_body()}</DialogDescription>
        </DialogHeader>
        <form
          noValidate
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            void form.handleSubmit()
          }}
        >
          <form.AppField name="password" validators={{ onChange: ({ value }) => (value ? undefined : m.form_required({ field: m.gateway_password() })) }}>
            {(field) => <field.TextField label={m.gateway_password()} type="password" autoComplete="new-password" autoFocus dir="ltr" />}
          </form.AppField>
          <form.AppForm>
            <form.FormError />
            <DialogFooter>
              <form.SubmitButton pending={m.gateway_checking()}>{m.gateway_password_submit()}</form.SubmitButton>
            </DialogFooter>
          </form.AppForm>
        </form>
      </DialogContent>
    </Dialog>
  )
}

function RenameDialog({ gateway, open, onOpenChange }: { gateway: Gateway; open: boolean; onOpenChange: (open: boolean) => void }) {
  const refresh = useRefreshGateways()
  const update = useMutation(updateGateway)
  const form = useAppForm({
    defaultValues: { displayName: gateway.displayName },
    validators: {
      onSubmitAsync: async ({ value }) => {
        try {
          await update.mutateAsync({ gatewayId: gateway.id, gateway: { displayName: value.displayName.trim() }, updateMask: { paths: ["display_name"] } })
        } catch (err) {
          return problemOf(err).message
        }
        await refresh()
        onOpenChange(false)
        return undefined
      },
    },
  })
  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) {
          form.reset()
          update.reset()
        }
        onOpenChange(next)
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{m.gateway_rename()}</DialogTitle>
        </DialogHeader>
        <form
          noValidate
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            void form.handleSubmit()
          }}
        >
          <form.AppField name="displayName" validators={{ onChange: ({ value }) => (value.trim() ? undefined : m.form_required({ field: m.gateway_name() })) }}>
            {(field) => <field.TextField label={m.gateway_name()} autoFocus autoComplete="off" />}
          </form.AppField>
          <form.AppForm>
            <form.FormError />
            <DialogFooter>
              <form.SubmitButton pending={m.common_saving()}>{m.common_save()}</form.SubmitButton>
            </DialogFooter>
          </form.AppForm>
        </form>
      </DialogContent>
    </Dialog>
  )
}

function RemoveDialog({ gateway, open, onOpenChange }: { gateway: Gateway; open: boolean; onOpenChange: (open: boolean) => void }) {
  const refresh = useRefreshGateways()
  const remove = useMutation(deleteGateway)
  return (
    <AlertDialog
      open={open}
      onOpenChange={(next) => {
        if (!next) {
          remove.reset()
        }
        onOpenChange(next)
      }}
    >
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{m.gateway_remove_title({ name: gateway.displayName })}</AlertDialogTitle>
          <AlertDialogDescription>{gateway.routedCurrencyCodes.length > 0 ? m.gateway_remove_body_active({ currencies: gateway.routedCurrencyCodes.join(", ") }) : m.gateway_remove_body()}</AlertDialogDescription>
        </AlertDialogHeader>
        {remove.isError && (
          <p role="alert" className="text-sm text-destructive">
            {problemOf(remove.error).message}
          </p>
        )}
        <AlertDialogFooter>
          <AlertDialogCancel>{m.common_cancel()}</AlertDialogCancel>
          <AlertDialogAction
            variant="destructive"
            disabled={remove.isPending}
            onClick={(e) => {
              e.preventDefault()
              remove.mutate(
                { gatewayId: gateway.id },
                {
                  onSuccess: async () => {
                    toast.success(m.gateway_removed())
                    onOpenChange(false)
                    await refresh()
                  },
                },
              )
            }}
          >
            {m.gateway_remove()}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

function DefaultCurrency({ accountId, mode }: { accountId: string; mode: Mode }) {
  const { loaded, currencies, defaultCurrency } = useCurrencies(accountId, mode)
  const update = useMutation(updatePaymentSettings)
  const refresh = useRefreshGateways()
  if (!loaded || currencies.length === 0) return null
  const pick = async (code: string) => {
    try {
      await update.mutateAsync({ accountId, environment: paymentsEnvironment(mode), paymentSettings: { defaultCurrencyCode: code }, updateMask: { paths: ["default_currency_code"] } })
      toast.success(m.default_currency_saved({ currency: code }))
    } catch (err) {
      toast.error(problemOf(err).message)
    }
    await refresh()
  }
  return (
    <div className="mb-6 flex flex-wrap items-center justify-between gap-x-6 gap-y-3 rounded-lg border px-4 py-3">
      <div className="min-w-0">
        <Label htmlFor="default-currency" className="text-sm font-medium">
          {m.default_currency_title()}
        </Label>
        <p className="text-sm text-muted-foreground">{m.default_currency_body()}</p>
      </div>
      <Select value={defaultCurrency} onValueChange={(code) => void pick(code)} disabled={update.isPending}>
        <SelectTrigger id="default-currency" className="w-32" dir="ltr">
          <SelectValue />
        </SelectTrigger>
        <SelectContent align="end">
          {currencies.map((code) => (
            <SelectItem key={code} value={code}>
              {code}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  )
}

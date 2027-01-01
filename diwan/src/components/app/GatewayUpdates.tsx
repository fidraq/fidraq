import { useState } from "react"
import { useMutation } from "@connectrpc/connect-query"
import { ArrowSquareOut, BellRinging, DotsThree } from "@phosphor-icons/react"
import { toast } from "sonner"
import { clearGatewayNotificationSecret, setGatewayNotificationSecret } from "@fidraq/proto/fidraq/dashboard/gateway/v1/gateway-GatewayService_connectquery"
import { Notifications_State, type Gateway } from "@fidraq/proto/fidraq/dashboard/gateway/v1/gateway_pb"
import type { Mode } from "@/core/mode"
import { problemOf } from "@/core/errors"
import { useAppForm } from "@/components/form/form"
import { StatusBadge, type Tone } from "@/components/app/StatusBadge"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"
import { formatDateTime } from "@/lib/format"
import { m } from "@/paraglide/messages"
import { isolate } from "@/lib/bidi"

const badges: Record<Notifications_State, { tone: Tone; label: () => string }> = {
  [Notifications_State.STATE_UNSPECIFIED]: { tone: "neutral", label: () => m.gateway_updates_off() },
  [Notifications_State.NOT_SET_UP]: { tone: "neutral", label: () => m.gateway_updates_off() },
  [Notifications_State.NEEDS_PUBLIC_URL]: { tone: "warning", label: () => m.gateway_updates_unreachable() },
  [Notifications_State.WAITING]: { tone: "info", label: () => m.gateway_updates_waiting() },
  [Notifications_State.RECEIVING]: { tone: "success", label: () => m.gateway_updates_receiving() },
  [Notifications_State.REFUSED]: { tone: "danger", label: () => m.gateway_updates_refused() },
  [Notifications_State.MISSING]: { tone: "warning", label: () => m.gateway_updates_missing() },
}

function explanation(gateway: Gateway, mode: Mode) {
  const n = gateway.notifications
  switch (n?.state) {
    case Notifications_State.NEEDS_PUBLIC_URL:
      return m.gateway_updates_unreachable_body()
    case Notifications_State.WAITING:
      return mode === "test" ? m.gateway_updates_waiting_test() : m.gateway_updates_waiting_live()
    case Notifications_State.RECEIVING:
      return n.lastReceiveTime ? m.gateway_updates_last({ at: isolate(formatDateTime(n.lastReceiveTime)) }) : m.gateway_updates_receiving()
    case Notifications_State.REFUSED:
      return m.gateway_updates_refused_body()
    case Notifications_State.MISSING:
      return m.gateway_updates_missing_body()
    default:
      return m.gateway_updates_off_body()
  }
}

export function GatewayUpdates({ gateway, mode, onChanged }: { gateway: Gateway; mode: Mode; onChanged: () => Promise<unknown> }) {
  const [dialog, setDialog] = useState<"secret" | "remove" | undefined>()
  const clear = useMutation(clearGatewayNotificationSecret)
  const state = gateway.notifications?.state ?? Notifications_State.NOT_SET_UP
  const badge = badges[state]
  const reachable = state !== Notifications_State.NEEDS_PUBLIC_URL
  const setUp = state !== Notifications_State.NOT_SET_UP && state !== Notifications_State.STATE_UNSPECIFIED
  const needsFix = state === Notifications_State.REFUSED || state === Notifications_State.MISSING

  return (
    <div className="flex flex-wrap items-start gap-3 border-t px-4 py-3 text-sm">
      <BellRinging className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <span className="flex flex-wrap items-center gap-2">
          <span className="font-medium">{m.gateway_updates_title()}</span>
          <StatusBadge tone={badge.tone}>{badge.label()}</StatusBadge>
        </span>
        <span className="text-muted-foreground">{explanation(gateway, mode)}</span>
      </div>
      <div className="flex shrink-0 items-center gap-2">
        {reachable && !setUp && (
          <Button variant="outline" size="sm" onClick={() => setDialog("secret")}>
            {m.gateway_updates_set_up()}
          </Button>
        )}
        {needsFix && (
          <Button variant="outline" size="sm" onClick={() => setDialog("secret")}>
            {m.gateway_updates_replace()}
          </Button>
        )}
        {setUp && (
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button variant="ghost" size="icon" aria-label={m.gateway_updates_actions()}>
                <DotsThree weight="bold" />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-52">
              <DropdownMenuItem onSelect={() => setDialog("secret")}>{m.gateway_updates_replace()}</DropdownMenuItem>
              <DropdownMenuItem variant="destructive" onSelect={() => setDialog("remove")}>
                {m.gateway_updates_turn_off()}
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        )}
      </div>

      <SecretDialog gateway={gateway} open={dialog === "secret"} onOpenChange={(open) => setDialog(open ? "secret" : undefined)} onSaved={onChanged} />
      <AlertDialog open={dialog === "remove"} onOpenChange={(open) => setDialog(open ? "remove" : undefined)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{m.gateway_updates_turn_off_title()}</AlertDialogTitle>
            <AlertDialogDescription>{m.gateway_updates_turn_off_body()}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{m.common_cancel()}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={async () => {
                try {
                  await clear.mutateAsync({ gatewayId: gateway.id })
                  toast.success(m.gateway_updates_turned_off())
                } catch (err) {
                  toast.error(problemOf(err).message)
                }
                await onChanged()
              }}
            >
              {m.gateway_updates_turn_off()}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}

function SecretDialog({ gateway, open, onOpenChange, onSaved }: { gateway: Gateway; open: boolean; onOpenChange: (open: boolean) => void; onSaved: () => Promise<unknown> }) {
  const save = useMutation(setGatewayNotificationSecret)
  const form = useAppForm({
    defaultValues: { secret: "" },
    validators: {
      onSubmitAsync: async ({ value }) => {
        try {
          await save.mutateAsync({ gatewayId: gateway.id, notificationSecret: value.secret.trim() })
        } catch (err) {
          return problemOf(err).message
        }
        toast.success(m.gateway_updates_saved())
        await onSaved()
        onOpenChange(false)
        form.reset()
        return undefined
      },
    },
  })
  const portal = `https://${gateway.host}/ma/`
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
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{m.gateway_updates_dialog_title()}</DialogTitle>
          <DialogDescription>{m.gateway_updates_dialog_body()}</DialogDescription>
        </DialogHeader>
        <ol className="flex list-decimal flex-col gap-2 ps-5 text-sm">
          <li>
            <a href={portal} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 font-medium underline underline-offset-4">
              {m.gateway_updates_step_portal()}
              <ArrowSquareOut className="size-3.5" />
            </a>
          </li>
          <li>{m.gateway_updates_step_menu()}</li>
          <li>{m.gateway_updates_step_enable()}</li>
          <li>{m.gateway_updates_step_copy()}</li>
        </ol>
        <Alert>
          <AlertDescription>{m.gateway_updates_regenerate_warning()}</AlertDescription>
        </Alert>
        <form
          noValidate
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            void form.handleSubmit()
          }}
        >
          <form.AppField name="secret" validators={{ onChange: ({ value }) => (value.trim() ? undefined : m.form_required({ field: m.gateway_updates_secret() })) }}>
            {(field) => <field.TextField label={m.gateway_updates_secret()} autoComplete="off" spellCheck={false} autoFocus dir="ltr" className="font-mono" />}
          </form.AppField>
          <form.AppForm>
            <form.FormError />
            <DialogFooter>
              <form.SubmitButton pending={m.gateway_updates_saving()}>{m.gateway_updates_save()}</form.SubmitButton>
            </DialogFooter>
          </form.AppForm>
        </form>
      </DialogContent>
    </Dialog>
  )
}

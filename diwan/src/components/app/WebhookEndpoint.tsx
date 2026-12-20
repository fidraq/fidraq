import type { ReactNode } from "react"
import { useStore } from "@tanstack/react-form"
import { useSuspenseQuery } from "@tanstack/react-query"
import type { WebhookDelivery, WebhookEndpoint } from "@fidraq/proto/fidraq/dashboard/developer/v1/webhooks_pb"
import { WebhookDelivery_State } from "@fidraq/proto/fidraq/dashboard/developer/v1/webhooks_pb"
import { useAppForm } from "@/components/form/form"
import { StatusBadge } from "@/components/app/StatusBadge"
import { EmptyState, PageHeader } from "@/components/app/states"
import { Checkbox } from "@/components/ui/checkbox"
import { Label } from "@/components/ui/label"
import { allEvents, eventGroups } from "@/core/webhooks"
import { workspaceQuery } from "@/core/api/queries"
import { canManage } from "@/core/workspace/current"
import { m } from "@/paraglide/messages"

export function EndpointState({ endpoint }: { endpoint: WebhookEndpoint }) {
  if (!endpoint.enabled) return <StatusBadge tone="neutral">{m.webhook_state_off()}</StatusBadge>
  if (endpoint.firstFailureTime) return <StatusBadge tone="warning">{m.webhook_state_failing()}</StatusBadge>
  return <StatusBadge tone="success">{m.webhook_state_on()}</StatusBadge>
}

export function DeliveryState({ delivery }: { delivery: WebhookDelivery }) {
  switch (delivery.state) {
    case WebhookDelivery_State.SUCCEEDED:
      return <StatusBadge tone="success">{m.webhook_delivery_succeeded()}</StatusBadge>
    case WebhookDelivery_State.FAILED:
      return <StatusBadge tone="danger">{m.webhook_delivery_failed()}</StatusBadge>
    default:
      return <StatusBadge tone={delivery.attemptCount > 0 ? "warning" : "info"}>{delivery.attemptCount > 0 ? m.webhook_delivery_retrying() : m.webhook_delivery_pending()}</StatusBadge>
  }
}

export type EndpointValues = { url: string; description: string; eventTypes: string[] }

export function EndpointForm({ initial, submit, submitLabel, pendingLabel }: { initial: EndpointValues; submit: (v: EndpointValues) => Promise<string | undefined>; submitLabel: string; pendingLabel: string }) {
  const form = useAppForm({
    defaultValues: initial,
    validators: {
      onSubmit: ({ value }) => (value.eventTypes.length === 0 ? m.webhook_events_required() : undefined),
      onSubmitAsync: async ({ value }) => submit({ url: value.url.trim(), description: value.description.trim(), eventTypes: value.eventTypes }),
    },
  })
  const chosen = useStore(form.store, (s) => s.values.eventTypes)
  const toggle = (type: string, on: boolean) => form.setFieldValue("eventTypes", on ? [...chosen.filter((t) => t !== type), type] : chosen.filter((t) => t !== type))
  const everything = allEvents.every((t) => chosen.includes(t))
  return (
    <form
      noValidate
      className="flex flex-col gap-5"
      onSubmit={(e) => {
        e.preventDefault()
        void form.handleSubmit()
      }}
    >
      <form.AppField name="url" validators={{ onChange: ({ value }) => (/^https:\/\/\S+$/.test(value.trim()) ? undefined : m.webhook_url_invalid()) }}>
        {(field) => <field.TextField label={m.webhook_url()} hint={m.webhook_url_hint()} placeholder="https://shop.example/webhooks/fidraq" dir="ltr" inputMode="url" autoComplete="off" autoFocus maxLength={2048} />}
      </form.AppField>
      <form.AppField name="description">
        {(field) => <field.TextField label={m.webhook_description()} placeholder={m.webhook_description_placeholder()} autoComplete="off" maxLength={500} />}
      </form.AppField>
      <fieldset className="flex flex-col gap-3">
        <div className="flex items-center justify-between gap-3">
          <legend className="text-sm font-medium">{m.webhook_events()}</legend>
          <Label className="flex items-center gap-2 text-sm font-normal">
            <Checkbox checked={everything} onCheckedChange={(on) => form.setFieldValue("eventTypes", on === true ? allEvents : [])} />
            {m.webhook_events_all()}
          </Label>
        </div>
        <div className="flex flex-col gap-4 rounded-lg border p-4">
          {eventGroups.map((group) => (
            <div key={group.title()} className="flex flex-col gap-2.5">
              <p className="text-xs font-medium text-muted-foreground">{group.title()}</p>
              {group.events.map((event) => (
                <Label key={event.type} className="flex items-start gap-3 font-normal">
                  <Checkbox className="mt-0.5" checked={chosen.includes(event.type)} onCheckedChange={(on) => toggle(event.type, on === true)} />
                  <span className="flex min-w-0 flex-col gap-0.5">
                    <code className="self-start font-mono text-sm" dir="ltr">
                      {event.type}
                    </code>
                    <span className="text-sm text-muted-foreground">{event.body()}</span>
                  </span>
                </Label>
              ))}
            </div>
          ))}
        </div>
      </fieldset>
      <form.AppForm>
        <form.FormError />
        <form.SubmitButton pending={pendingLabel}>{submitLabel}</form.SubmitButton>
      </form.AppForm>
    </form>
  )
}

export function ManagersOnly({ accountId, children }: { accountId: string; children: ReactNode }) {
  const { data: workspace } = useSuspenseQuery(workspaceQuery())
  if (!canManage(workspace.organizations.find((o) => o.accounts.some((a) => a.id === accountId)))) {
    return (
      <>
        <PageHeader title={m.nav_webhooks()} />
        <EmptyState title={m.webhooks_members_title()} body={m.webhooks_members_body()} />
      </>
    )
  }
  return children
}

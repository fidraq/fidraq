import { useState, type ReactNode } from "react"
import { createFileRoute, notFound, useNavigate } from "@tanstack/react-router"
import { useQueryClient } from "@tanstack/react-query"
import { createConnectQueryKey, useMutation } from "@connectrpc/connect-query"
import { ArrowClockwise, Eye, WarningCircle, WebhooksLogo } from "@phosphor-icons/react"
import { toast } from "sonner"
import {
  deleteWebhookEndpoint,
  getWebhookEndpoint,
  listWebhookDeliveries,
  resendWebhookEvent,
  revealWebhookSecret,
  updateWebhookEndpoint,
} from "@fidraq/proto/fidraq/dashboard/developer/v1/webhooks-WebhookEndpointService_connectquery"
import { WebhookEndpointService, type WebhookDelivery } from "@fidraq/proto/fidraq/dashboard/developer/v1/webhooks_pb"
import { queryOf, workspaceQuery } from "@/core/api/queries"
import { problemOf } from "@/core/errors"
import { canManage } from "@/core/workspace/current"
import { developerEnvironment } from "@/core/mode"
import { PageHeader } from "@/components/app/states"
import { CopyButton } from "@/components/app/CopyButton"
import { Skeletonize } from "@/components/app/Skeletonize"
import { DeliveryState, EndpointForm, EndpointState, ManagersOnly } from "@/components/app/WebhookEndpoint"
import { failingNote, failureText } from "@/core/webhooks"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { formatDateTime } from "@/lib/format"
import { m } from "@/paraglide/messages"
import { useTimeZone } from "@/core/timezone"
import { useLoaded } from "@/hooks/use-loaded"
import { placeholderWebhookDeliveries, placeholderWebhookEndpoint } from "@/core/placeholders"
import { isolate } from "@/lib/bidi"

type Search = { pages?: string[] }

const endpointQuery = (webhookEndpointId: string) => queryOf(getWebhookEndpoint, { webhookEndpointId })
const deliveriesQuery = (webhookEndpointId: string, search: Search) => queryOf(listWebhookDeliveries, { webhookEndpointId, pageSize: 25, pageToken: search.pages?.at(-1) ?? "" })

export const Route = createFileRoute("/_app/$accountId/{-$mode}/developers/webhooks/$endpointId")({
  validateSearch: (search: Record<string, unknown>): Search => {
    const pages = Array.isArray(search.pages) ? search.pages.filter((p): p is string => typeof p === "string") : []
    return { pages: pages.length > 0 ? pages : undefined }
  },
  loaderDeps: ({ search }) => search,
  loader: async ({ context, params, deps }) => {
    const workspace = await context.queryClient.ensureQueryData(workspaceQuery())
    if (!canManage(workspace.organizations.find((o) => o.accounts.some((a) => a.id === params.accountId)))) return
    void context.queryClient.prefetchQuery(endpointQuery(params.endpointId))
    void context.queryClient.prefetchQuery(deliveriesQuery(params.endpointId, deps))
  },
  component: ManagedEndpointPage,
})

function ManagedEndpointPage() {
  const { accountId } = Route.useParams()
  return (
    <ManagersOnly accountId={accountId}>
      <EndpointPage />
    </ManagersOnly>
  )
}

function useRefresh() {
  const queryClient = useQueryClient()
  return () => queryClient.invalidateQueries({ queryKey: createConnectQueryKey({ schema: WebhookEndpointService, cardinality: undefined }) })
}

function EndpointPage() {
  useTimeZone()
  const { endpointId } = Route.useParams()
  const { mode } = Route.useRouteContext()
  const search = Route.useSearch()
  const pages = search.pages ?? []
  const navigate = useNavigate({ from: Route.fullPath })
  const { data: endpoint, loading } = useLoaded(endpointQuery(endpointId), placeholderWebhookEndpoint)
  if (!loading && endpoint.environment !== developerEnvironment(mode)) throw notFound()
  const { data: deliveries, loading: deliveriesLoading } = useLoaded(deliveriesQuery(endpointId, search), placeholderWebhookDeliveries)
  const refresh = useRefresh()
  const update = useMutation(updateWebhookEndpoint)
  const [editing, setEditing] = useState(false)
  const [deleting, setDeleting] = useState(false)
  const note = failingNote(endpoint)

  const setEnabled = (enabled: boolean) =>
    update.mutate(
      { webhookEndpointId: endpoint.id, webhookEndpoint: { enabled }, updateMask: { paths: ["enabled"] } },
      {
        onSuccess: async () => {
          toast.success(enabled ? m.webhook_turned_on() : m.webhook_turned_off())
          await refresh()
        },
        onError: (err) => toast.error(problemOf(err).message),
      },
    )

  return (
    <Skeletonize loading={loading}>
      <div className="flex flex-col gap-10">
        <div>
          <p className="flex items-center gap-1.5 pt-2 text-sm text-muted-foreground">
            <WebhooksLogo className="size-4" />
            {m.webhook_label()}
            <span className="font-mono text-xs" dir="ltr">
              {endpoint.id}
            </span>
          </p>
          <PageHeader
            title={
              <span className="flex flex-wrap items-center gap-3">
                <span className="font-mono text-lg break-all" dir="ltr">
                  {endpoint.url}
                </span>
                <EndpointState endpoint={endpoint} />
              </span>
            }
            actions={
              <div className="flex gap-2">
                <Button variant="outline" onClick={() => setEditing(true)}>
                  {m.webhook_edit()}
                </Button>
                <Button variant="outline" disabled={update.isPending} onClick={() => setEnabled(!endpoint.enabled)}>
                  {endpoint.enabled ? m.webhook_turn_off() : m.webhook_turn_on()}
                </Button>
              </div>
            }
          >
            {endpoint.description && <p className="max-w-2xl text-sm text-muted-foreground">{endpoint.description}</p>}
          </PageHeader>
          {note && (
            <Alert>
              <WarningCircle />
              <AlertDescription>{note}</AlertDescription>
            </Alert>
          )}
        </div>

        <Section title={m.webhook_details()}>
          <dl className="grid max-w-2xl gap-3 text-sm">
            <Row label={m.webhook_secret()}>
              <SigningSecret endpointId={endpoint.id} />
            </Row>
            <Row label={m.webhook_events()}>
              <span className="flex flex-col gap-1">
                {endpoint.eventTypes.map((t) => (
                  <code key={t} className="font-mono text-sm" dir="ltr">
                    {t}
                  </code>
                ))}
              </span>
            </Row>
            <Row label={m.webhook_created()}>{formatDateTime(endpoint.createTime)}</Row>
          </dl>
        </Section>

        <Section title={m.webhook_deliveries()} hint={m.webhook_deliveries_hint()}>
          {!deliveriesLoading && deliveries.webhookDeliveries.length === 0 ? (
            <p className="rounded-lg bg-muted px-6 py-10 text-center text-sm text-muted-foreground">{m.webhook_deliveries_empty()}</p>
          ) : (
            <Skeletonize loading={deliveriesLoading}>
              <Table>
                <TableHeader>
                  <TableRow className="hover:bg-transparent">
                    <TableHead>{m.webhook_event()}</TableHead>
                    <TableHead>{m.webhook_state()}</TableHead>
                    <TableHead className="max-md:hidden">{m.webhook_response()}</TableHead>
                    <TableHead className="max-md:hidden">{m.webhook_last_attempt()}</TableHead>
                    <TableHead className="w-12" />
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {deliveries.webhookDeliveries.map((d) => (
                    <DeliveryRow key={d.eventId} endpointId={endpoint.id} enabled={endpoint.enabled} delivery={d} />
                  ))}
                </TableBody>
              </Table>
              <div className="flex justify-end gap-2 pt-3">
                {pages.length > 0 && (
                  <Button variant="outline" size="sm" onClick={() => void navigate({ search: { pages: pages.slice(0, -1) }, replace: true })}>
                    {m.common_previous()}
                  </Button>
                )}
                {deliveries.nextPageToken && (
                  <Button variant="outline" size="sm" onClick={() => void navigate({ search: { pages: [...pages, deliveries.nextPageToken] }, replace: true })}>
                    {m.common_next()}
                  </Button>
                )}
              </div>
            </Skeletonize>
          )}
        </Section>

        <Section title={m.webhook_danger()}>
          <div className="flex max-w-2xl flex-col items-start gap-3 rounded-lg border p-4 sm:flex-row sm:items-center sm:justify-between">
            <p className="text-sm text-muted-foreground">{m.webhook_delete_hint()}</p>
            <Button variant="outline" className="text-destructive" onClick={() => setDeleting(true)}>
              {m.webhook_delete()}
            </Button>
          </div>
        </Section>
      </div>
      <EditDialog open={editing} onOpenChange={setEditing} />
      <DeleteDialog open={deleting} onOpenChange={setDeleting} />
    </Skeletonize>
  )
}

function SigningSecret({ endpointId }: { endpointId: string }) {
  const reveal = useMutation(revealWebhookSecret)
  const secret = reveal.data?.secret
  if (secret) {
    return (
      <span className="flex items-center gap-2">
        <code className="min-w-0 font-mono text-sm break-all select-all" dir="ltr">
          {secret}
        </code>
        <CopyButton value={secret} label={m.webhook_secret_copy()} variant="ghost" size="icon-sm" />
      </span>
    )
  }
  return (
    <span className="flex flex-wrap items-center gap-3">
      <code className="font-mono text-sm text-muted-foreground" dir="ltr">
        whsec_••••••••••••
      </code>
      <Button variant="link" className="h-auto p-0" disabled={reveal.isPending} onClick={() => reveal.mutate({ webhookEndpointId: endpointId }, { onError: (err) => toast.error(problemOf(err).message) })}>
        <Eye />
        {m.webhook_secret_reveal()}
      </Button>
    </span>
  )
}

function DeliveryRow({ endpointId, enabled, delivery }: { endpointId: string; enabled: boolean; delivery: WebhookDelivery }) {
  const refresh = useRefresh()
  const resend = useMutation(resendWebhookEvent)
  const response = delivery.responseStatus ? `HTTP ${delivery.responseStatus}` : failureText(delivery.failure)
  return (
    <TableRow className="hover:bg-transparent">
      <TableCell>
        <span className="flex flex-col gap-0.5">
          <code className="font-mono text-sm" dir="ltr">
            {delivery.eventType}
          </code>
          <span className="font-mono text-xs text-muted-foreground" dir="ltr">
            {delivery.eventId}
          </span>
        </span>
      </TableCell>
      <TableCell>
        <span className="flex flex-col items-start gap-1">
          <DeliveryState delivery={delivery} />
          {delivery.nextAttemptTime && <span className="text-xs text-muted-foreground">{m.webhook_next_attempt({ time: isolate(formatDateTime(delivery.nextAttemptTime)) })}</span>}
        </span>
      </TableCell>
      <TableCell className="max-w-64 text-muted-foreground max-md:hidden">
        {response ? (
          <span className="block truncate font-mono text-xs" dir="ltr" title={delivery.responseBody || response}>
            {response}
          </span>
        ) : (
          "—"
        )}
      </TableCell>
      <TableCell className="text-muted-foreground tabular-nums max-md:hidden">
        {delivery.lastAttemptTime ? formatDateTime(delivery.lastAttemptTime) : "—"}
        {delivery.attemptCount > 1 && <span className="block text-xs">{m.webhook_attempts({ count: delivery.attemptCount })}</span>}
      </TableCell>
      <TableCell className="text-end">
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label={m.webhook_resend_label({ event: isolate(delivery.eventId) })}
          title={enabled ? m.webhook_resend() : m.webhook_resend_off()}
          disabled={!enabled || resend.isPending}
          onClick={() =>
            resend.mutate(
              { webhookEndpointId: endpointId, eventId: delivery.eventId },
              {
                onSuccess: async () => {
                  toast.success(m.webhook_resent())
                  await refresh()
                },
                onError: (err) => toast.error(problemOf(err).message),
              },
            )
          }
        >
          <ArrowClockwise />
        </Button>
      </TableCell>
    </TableRow>
  )
}

function EditDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { endpointId } = Route.useParams()
  const { data: endpoint } = useLoaded(endpointQuery(endpointId), placeholderWebhookEndpoint)
  const refresh = useRefresh()
  const update = useMutation(updateWebhookEndpoint)
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{m.webhook_edit_title()}</DialogTitle>
          <DialogDescription>{m.webhook_edit_body()}</DialogDescription>
        </DialogHeader>
        {open && (
          <EndpointForm
            initial={{ url: endpoint.url, description: endpoint.description, eventTypes: endpoint.eventTypes }}
            submitLabel={m.common_save()}
            pendingLabel={m.common_saving()}
            submit={async (v) => {
              try {
                await update.mutateAsync({ webhookEndpointId: endpoint.id, webhookEndpoint: v, updateMask: { paths: ["url", "description", "event_types"] } })
                toast.success(m.webhook_saved())
                onOpenChange(false)
                await refresh()
                return undefined
              } catch (err) {
                return problemOf(err).message
              }
            }}
          />
        )}
      </DialogContent>
    </Dialog>
  )
}

function DeleteDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { accountId, mode: modeSegment, endpointId } = Route.useParams()
  const navigate = useNavigate()
  const refresh = useRefresh()
  const remove = useMutation(deleteWebhookEndpoint)
  return (
    <AlertDialog open={open} onOpenChange={onOpenChange}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{m.webhook_delete_title()}</AlertDialogTitle>
          <AlertDialogDescription>{m.webhook_delete_body()}</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>{m.common_cancel()}</AlertDialogCancel>
          <AlertDialogAction
            variant="destructive"
            disabled={remove.isPending}
            onClick={(e) => {
              e.preventDefault()
              remove.mutate(
                { webhookEndpointId: endpointId },
                {
                  onSuccess: async () => {
                    toast.success(m.webhook_deleted())
                    onOpenChange(false)
                    await refresh()
                    void navigate({ to: "/$accountId/{-$mode}/developers/webhooks", params: { accountId, mode: modeSegment } })
                  },
                  onError: (err) => toast.error(problemOf(err).message),
                },
              )
            }}
          >
            {m.webhook_delete()}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

function Section({ title, hint, children }: { title: string; hint?: string; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-4">
      <div className="flex flex-col gap-1 border-b pb-3">
        <h2 className="text-section">{title}</h2>
        {hint && <p className="text-sm text-muted-foreground">{hint}</p>}
      </div>
      {children}
    </section>
  )
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="grid grid-cols-[10rem_1fr] items-start gap-4 max-sm:grid-cols-1 max-sm:gap-0.5">
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="min-w-0 break-words">{children}</dd>
    </div>
  )
}

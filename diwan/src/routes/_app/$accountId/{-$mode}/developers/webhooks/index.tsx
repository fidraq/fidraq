import { useState } from "react"
import { createFileRoute, Link, useNavigate } from "@tanstack/react-router"
import { useQueryClient } from "@tanstack/react-query"
import { createConnectQueryKey, useMutation } from "@connectrpc/connect-query"
import { Plus, WebhooksLogo } from "@phosphor-icons/react"
import { createWebhookEndpoint, listWebhookEndpoints } from "@fidraq/proto/fidraq/dashboard/developer/v1/webhooks-WebhookEndpointService_connectquery"
import { WebhookEndpointService } from "@fidraq/proto/fidraq/dashboard/developer/v1/webhooks_pb"
import { queryOf, workspaceQuery } from "@/core/api/queries"
import { problemOf } from "@/core/errors"
import { developerEnvironment, type Mode } from "@/core/mode"
import { canManage } from "@/core/workspace/current"
import { EmptyState, PageHeader } from "@/components/app/states"
import { CopyButton } from "@/components/app/CopyButton"
import { Skeletonize } from "@/components/app/Skeletonize"
import { EndpointForm, EndpointState, ManagersOnly } from "@/components/app/WebhookEndpoint"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { formatDateTime } from "@/lib/format"
import { m } from "@/paraglide/messages"
import { useTimeZone } from "@/core/timezone"
import { useLoaded } from "@/hooks/use-loaded"
import { placeholderWebhookEndpoints } from "@/core/placeholders"

export const endpointsQuery = (accountId: string, mode: Mode) => queryOf(listWebhookEndpoints, { accountId, environment: developerEnvironment(mode) })

export const Route = createFileRoute("/_app/$accountId/{-$mode}/developers/webhooks/")({
  loader: async ({ context, params }) => {
    const workspace = await context.queryClient.ensureQueryData(workspaceQuery())
    if (canManage(workspace.organizations.find((o) => o.accounts.some((a) => a.id === params.accountId)))) {
      void context.queryClient.prefetchQuery(endpointsQuery(params.accountId, context.mode))
    }
  },
  component: Webhooks,
})

function Webhooks() {
  const { accountId } = Route.useParams()
  return (
    <ManagersOnly accountId={accountId}>
      <EndpointList />
    </ManagersOnly>
  )
}

function EndpointList() {
  useTimeZone()
  const { accountId, mode: modeSegment } = Route.useParams()
  const { mode } = Route.useRouteContext()
  const { data, loading } = useLoaded(endpointsQuery(accountId, mode), placeholderWebhookEndpoints)
  const [adding, setAdding] = useState(false)
  const endpoints = data.webhookEndpoints
  const full = endpoints.length >= data.maxWebhookEndpoints
  const add = (
    <div className="flex items-center gap-3">
      {full && <span className="text-sm text-muted-foreground">{m.webhooks_full({ max: data.maxWebhookEndpoints })}</span>}
      <Button onClick={() => setAdding(true)} disabled={full}>
        <Plus />
        {m.webhook_add()}
      </Button>
    </div>
  )
  return (
    <>
      <PageHeader title={m.nav_webhooks()} actions={!loading && endpoints.length > 0 ? add : undefined}>
        <p className="max-w-2xl text-sm text-muted-foreground">{mode === "test" ? m.webhooks_intro_test() : m.webhooks_intro()}</p>
      </PageHeader>
      {!loading && endpoints.length === 0 ? (
        <EmptyState title={m.webhooks_empty_title()} body={m.webhooks_empty_body()} action={add} />
      ) : (
        <Skeletonize loading={loading}>
          <Table>
            <TableHeader>
              <TableRow className="hover:bg-transparent">
                <TableHead>{m.webhook_url()}</TableHead>
                <TableHead className="max-md:hidden">{m.webhook_events()}</TableHead>
                <TableHead>{m.webhook_state()}</TableHead>
                <TableHead className="max-md:hidden">{m.webhook_created()}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {endpoints.map((e) => (
                <TableRow key={e.id} className="relative">
                  <TableCell className="max-w-0 w-1/2">
                    <Link to="/$accountId/{-$mode}/developers/webhooks/$endpointId" params={{ accountId, mode: modeSegment, endpointId: e.id }} className="flex min-w-0 flex-col gap-0.5 after:absolute after:inset-0">
                      <span className="truncate font-mono text-sm" dir="ltr">
                        {e.url}
                      </span>
                      {e.description && <span className="truncate text-sm text-muted-foreground">{e.description}</span>}
                    </Link>
                  </TableCell>
                  <TableCell className="text-muted-foreground max-md:hidden">{m.webhook_event_count({ count: e.eventTypes.length })}</TableCell>
                  <TableCell>
                    <EndpointState endpoint={e} />
                  </TableCell>
                  <TableCell className="text-muted-foreground tabular-nums max-md:hidden">{formatDateTime(e.createTime)}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </Skeletonize>
      )}
      <AddEndpointDialog open={adding} onOpenChange={setAdding} />
    </>
  )
}

function AddEndpointDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { accountId, mode: modeSegment } = Route.useParams()
  const { mode } = Route.useRouteContext()
  const queryClient = useQueryClient()
  const navigate = useNavigate()
  const create = useMutation(createWebhookEndpoint)
  const [made, setMade] = useState<{ id: string; secret: string }>()
  const close = () => {
    setMade(undefined)
    create.reset()
    onOpenChange(false)
  }
  return (
    <Dialog open={open} onOpenChange={(next) => (next ? onOpenChange(true) : made === undefined && !create.isPending && close())}>
      <DialogContent className="sm:max-w-lg" showCloseButton={made === undefined} onInteractOutside={(e) => made && e.preventDefault()}>
        {made === undefined ? (
          <>
            <DialogHeader>
              <DialogTitle>{m.webhook_add_title()}</DialogTitle>
              <DialogDescription>{m.webhook_add_body()}</DialogDescription>
            </DialogHeader>
            <EndpointForm
              initial={{ url: "", description: "", eventTypes: [] }}
              submitLabel={m.webhook_add()}
              pendingLabel={m.webhook_adding()}
              submit={async (v) => {
                try {
                  const e = await create.mutateAsync({ accountId, environment: developerEnvironment(mode), webhookEndpoint: v })
                  setMade({ id: e.id, secret: e.secret })
                  await queryClient.invalidateQueries({ queryKey: createConnectQueryKey({ schema: WebhookEndpointService, cardinality: undefined }) })
                  return undefined
                } catch (err) {
                  return problemOf(err).message
                }
              }}
            />
          </>
        ) : (
          <>
            <DialogHeader>
              <DialogTitle>{m.webhook_secret_title()}</DialogTitle>
              <DialogDescription>{m.webhook_secret_body()}</DialogDescription>
            </DialogHeader>
            <div className="flex items-center gap-2 rounded-md border bg-muted px-3 py-2">
              <code className="min-w-0 flex-1 font-mono text-sm break-all select-all" dir="ltr">
                {made.secret}
              </code>
              <CopyButton value={made.secret} label={m.webhook_secret_copy()} variant="ghost" size="icon-sm" />
            </div>
            <DialogFooter>
              <Button
                onClick={() => {
                  const id = made.id
                  close()
                  void navigate({ to: "/$accountId/{-$mode}/developers/webhooks/$endpointId", params: { accountId, mode: modeSegment, endpointId: id } })
                }}
              >
                <WebhooksLogo />
                {m.webhook_open()}
              </Button>
            </DialogFooter>
          </>
        )}
      </DialogContent>
    </Dialog>
  )
}

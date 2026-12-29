import { useState, type ReactNode } from "react"
import { createFileRoute } from "@tanstack/react-router"
import { useQueryClient, useSuspenseQuery } from "@tanstack/react-query"
import { createConnectQueryKey, useMutation } from "@connectrpc/connect-query"
import { Key, Plus, Trash, WarningCircle } from "@phosphor-icons/react"
import { toast } from "sonner"
import { createApiKey, deleteApiKey, getPublishableKey, listApiKeys } from "@fidraq/proto/fidraq/dashboard/developer/v1/api_keys-ApiKeyService_connectquery"
import { ApiKeyService, type ApiKey } from "@fidraq/proto/fidraq/dashboard/developer/v1/api_keys_pb"
import { queryOf, workspaceQuery } from "@/core/api/queries"
import { problemOf } from "@/core/errors"
import { developerEnvironment, type Mode } from "@/core/mode"
import { canManage } from "@/core/workspace/current"
import { useAppForm } from "@/components/form/form"
import { EmptyState, PageHeader } from "@/components/app/states"
import { CopyButton } from "@/components/app/CopyButton"
import { Skeletonize } from "@/components/app/Skeletonize"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { formatDateTime } from "@/lib/format"
import { m } from "@/paraglide/messages"
import { useTimeZone } from "@/core/timezone"
import { useLoaded } from "@/hooks/use-loaded"
import { placeholderApiKeys, placeholderPublishableKey } from "@/core/placeholders"
import agentPrompt from "@/../../docs/agent-prompt.md?raw"
import { isolate } from "@/lib/bidi"

const keysQuery = (accountId: string, mode: Mode) => queryOf(listApiKeys, { accountId, environment: developerEnvironment(mode) })
const publishableKeyQuery = (accountId: string, mode: Mode) => queryOf(getPublishableKey, { accountId, environment: developerEnvironment(mode) })

export const Route = createFileRoute("/_app/$accountId/{-$mode}/developers/api-keys")({
  loader: async ({ context, params }) => {
    const workspace = await context.queryClient.ensureQueryData(workspaceQuery())
    if (canManage(workspace.organizations.find((o) => o.accounts.some((a) => a.id === params.accountId)))) {
      void context.queryClient.prefetchQuery(publishableKeyQuery(params.accountId, context.mode))
      void context.queryClient.prefetchQuery(keysQuery(params.accountId, context.mode))
    }
  },
  component: ApiKeys,
})

function useRefreshKeys() {
  const queryClient = useQueryClient()
  return () => queryClient.invalidateQueries({ queryKey: createConnectQueryKey({ schema: ApiKeyService, cardinality: undefined }) })
}

function ApiKeys() {
  const { accountId } = Route.useParams()
  const { data: workspace } = useSuspenseQuery(workspaceQuery())
  const organization = workspace.organizations.find((o) => o.accounts.some((a) => a.id === accountId))
  if (!canManage(organization)) {
    return (
      <>
        <PageHeader title={m.nav_api_keys()} />
        <EmptyState title={m.api_keys_members_title()} body={m.api_keys_members_body()} />
      </>
    )
  }
  return <KeyList />
}

function KeyList() {
  useTimeZone()
  const { accountId } = Route.useParams()
  const { mode } = Route.useRouteContext()
  const { data, loading } = useLoaded(keysQuery(accountId, mode), placeholderApiKeys)
  const [creating, setCreating] = useState(false)
  const [revoking, setRevoking] = useState<ApiKey>()
  const create = (
    <Button onClick={() => setCreating(true)}>
      <Plus />
      {m.api_key_create()}
    </Button>
  )
  const keys = data.apiKeys
  return (
    <>
      <PageHeader title={m.nav_api_keys()} actions={!loading && keys.length > 0 ? create : undefined} />
      <div className="flex flex-col gap-10">
        <PublishableKey />
        <Section title={m.api_keys_secret_title()} hint={m.api_keys_intro()}>
          {!loading && keys.length === 0 ? (
            <EmptyState title={m.api_keys_empty_title()} body={m.api_keys_empty_body()} action={create} />
          ) : (
            <Skeletonize loading={loading}>
              <Table className="max-md:hidden">
                <TableHeader>
                  <TableRow className="hover:bg-transparent">
                    <TableHead>{m.api_key_name()}</TableHead>
                    <TableHead>{m.api_key_secret()}</TableHead>
                    <TableHead>{m.api_key_created_by()}</TableHead>
                    <TableHead>{m.api_key_created()}</TableHead>
                    <TableHead>{m.api_key_last_used()}</TableHead>
                    <TableHead className="w-12" />
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {keys.map((key) => (
                    <TableRow key={key.id} className="hover:bg-transparent">
                      <TableCell className="font-medium">
                        <span className="flex items-center gap-2">
                          <Key className="size-4 shrink-0 text-muted-foreground" />
                          {key.displayName}
                        </span>
                      </TableCell>
                      <TableCell>
                        <MaskedKey apiKey={key} mode={mode} />
                      </TableCell>
                      <TableCell className="text-muted-foreground">{key.creator?.displayName || key.creator?.email}</TableCell>
                      <TableCell className="text-muted-foreground tabular-nums">{formatDateTime(key.createTime)}</TableCell>
                      <TableCell className="text-muted-foreground tabular-nums">{key.lastUseTime ? formatDateTime(key.lastUseTime) : m.api_key_never_used()}</TableCell>
                      <TableCell className="text-end">
                        <RevokeButton apiKey={key} onClick={() => setRevoking(key)} />
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
              <ul className="divide-y border-b md:hidden">
                {keys.map((key) => (
                  <li key={key.id} className="flex items-center justify-between gap-3 py-3">
                    <span className="flex min-w-0 flex-col gap-1">
                      <span className="truncate font-medium">{key.displayName}</span>
                      <MaskedKey apiKey={key} mode={mode} />
                      <span className="text-sm text-muted-foreground">
                        {m.api_key_last_used()}: {key.lastUseTime ? formatDateTime(key.lastUseTime) : m.api_key_never_used()}
                      </span>
                    </span>
                    <RevokeButton apiKey={key} onClick={() => setRevoking(key)} />
                  </li>
                ))}
              </ul>
            </Skeletonize>
          )}
        </Section>
      </div>
      <AgentPrompt />
      <CreateKeyDialog open={creating} onOpenChange={setCreating} />
      <RevokeDialog apiKey={revoking} onClose={() => setRevoking(undefined)} />
    </>
  )
}

function Section({ title, hint, children }: { title: string; hint: string; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-4">
      <div className="flex flex-col gap-1 border-b pb-3">
        <h2 className="text-section">{title}</h2>
        <p className="max-w-2xl text-sm text-muted-foreground">{hint}</p>
      </div>
      {children}
    </section>
  )
}

function PublishableKey() {
  const { accountId } = Route.useParams()
  const { mode } = Route.useRouteContext()
  const { data, loading } = useLoaded(publishableKeyQuery(accountId, mode), () => placeholderPublishableKey(mode))
  return (
    <Section title={m.api_keys_publishable_title()} hint={m.api_keys_publishable_note()}>
      <Skeletonize loading={loading}>
        <div className="flex w-fit max-w-full items-center gap-2 rounded-md border bg-muted py-1 ps-3 pe-1">
          <code className="min-w-0 font-mono text-xs break-all select-all sm:text-sm" dir="ltr">
            {data.key}
          </code>
          <CopyButton value={data.key} label={m.api_keys_publishable_copy()} variant="ghost" size="icon-sm" />
        </div>
      </Skeletonize>
    </Section>
  )
}

function AgentPrompt() {
  return (
    <section className="mt-10 rounded-lg border">
      <div className="flex flex-wrap items-start justify-between gap-4 p-4">
        <div className="max-w-2xl">
          <h2 className="font-semibold">{m.api_keys_agent_title()}</h2>
          <p className="mt-1 text-sm text-muted-foreground">{m.api_keys_agent_body()}</p>
        </div>
        <div className="flex items-center gap-2">
          <Button variant="ghost" asChild>
            <a href="https://docs.fidraq.com/ai-agents/" hrefLang="en" target="_blank" rel="noreferrer">{m.api_keys_agent_docs()}</a>
          </Button>
          <CopyButton value={agentPrompt.trim()} label={m.api_keys_agent_copy()} variant="outline">
            {m.api_keys_agent_copy()}
          </CopyButton>
        </div>
      </div>
      <pre dir="ltr" className="max-h-56 overflow-auto border-t bg-muted/50 p-4 font-mono text-xs leading-relaxed whitespace-pre-wrap text-muted-foreground">{agentPrompt.trim()}</pre>
    </section>
  )
}

function MaskedKey({ apiKey, mode }: { apiKey: ApiKey; mode: Mode }) {
  return (
    <code className="font-mono text-sm text-muted-foreground" dir="ltr">
      sk_{mode}_…{apiKey.secretHint}
    </code>
  )
}

function RevokeButton({ apiKey, onClick }: { apiKey: ApiKey; onClick: () => void }) {
  return (
    <Button variant="ghost" size="icon-sm" aria-label={m.api_key_revoke_label({ name: isolate(apiKey.displayName) })} onClick={onClick}>
      <Trash />
    </Button>
  )
}

function CreateKeyDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { accountId } = Route.useParams()
  const { mode } = Route.useRouteContext()
  const refresh = useRefreshKeys()
  const create = useMutation(createApiKey)
  const [secret, setSecret] = useState<string>()
  const form = useAppForm({
    defaultValues: { displayName: "" },
    validators: {
      onSubmitAsync: async ({ value }) => {
        try {
          const key = await create.mutateAsync({ accountId, environment: developerEnvironment(mode), displayName: value.displayName })
          setSecret(key.secret)
        } catch (err) {
          return problemOf(err).message
        }
        await refresh()
        return undefined
      },
    },
  })
  const locked = secret !== undefined || create.isPending
  const close = () => {
    setSecret(undefined)
    form.reset()
    create.reset()
    onOpenChange(false)
  }
  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (next) onOpenChange(true)
        else if (!locked) close()
      }}
    >
      <DialogContent showCloseButton={!locked} onEscapeKeyDown={(e) => locked && e.preventDefault()} onInteractOutside={(e) => locked && e.preventDefault()}>
        {secret === undefined ? (
          <>
            <DialogHeader>
              <DialogTitle>{m.api_key_create_title()}</DialogTitle>
              <DialogDescription>{mode === "test" ? m.api_key_create_body_test() : m.api_key_create_body()}</DialogDescription>
            </DialogHeader>
            <form
              noValidate
              className="flex flex-col gap-4"
              onSubmit={(e) => {
                e.preventDefault()
                void form.handleSubmit()
              }}
            >
              <form.AppField name="displayName" validators={{ onChange: ({ value }) => (value.trim() ? undefined : m.form_required({ field: m.api_key_name() })) }}>
                {(field) => <field.TextField label={m.api_key_name()} placeholder={m.api_key_name_placeholder()} autoFocus autoComplete="off" maxLength={100} />}
              </form.AppField>
              <form.AppForm>
                <form.FormError />
                <DialogFooter>
                  <form.SubmitButton pending={m.api_key_creating()}>{m.api_key_create()}</form.SubmitButton>
                </DialogFooter>
              </form.AppForm>
            </form>
          </>
        ) : (
          <>
            <DialogHeader>
              <DialogTitle>{m.api_key_reveal_title()}</DialogTitle>
              <DialogDescription>{m.api_key_reveal_body()}</DialogDescription>
            </DialogHeader>
            <div className="flex items-center gap-2 rounded-md border bg-muted px-3 py-2">
              <code className="min-w-0 flex-1 font-mono text-sm break-all select-all" dir="ltr">
                {secret}
              </code>
              <CopyButton value={secret} label={m.api_key_copy()} variant="ghost" size="icon-sm" />
            </div>
            {mode === "live" && (
              <Alert>
                <WarningCircle />
                <AlertDescription>{m.api_key_create_body()}</AlertDescription>
              </Alert>
            )}
            <DialogFooter>
              <Button onClick={close}>{m.api_key_done()}</Button>
            </DialogFooter>
          </>
        )}
      </DialogContent>
    </Dialog>
  )
}

function RevokeDialog({ apiKey, onClose }: { apiKey: ApiKey | undefined; onClose: () => void }) {
  const refresh = useRefreshKeys()
  const revoke = useMutation(deleteApiKey)
  const name = apiKey?.displayName ?? ""
  return (
    <AlertDialog open={apiKey !== undefined} onOpenChange={(open) => !open && onClose()}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{m.api_key_revoke_title({ name: isolate(name) })}</AlertDialogTitle>
          <AlertDialogDescription>{m.api_key_revoke_body()}</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>{m.common_cancel()}</AlertDialogCancel>
          <AlertDialogAction
            variant="destructive"
            disabled={revoke.isPending}
            onClick={(e) => {
              e.preventDefault()
              if (!apiKey) return
              revoke.mutate(
                { apiKeyId: apiKey.id },
                {
                  onSuccess: async () => {
                    toast.success(m.api_key_revoked({ name: isolate(name) }))
                    onClose()
                    await refresh()
                  },
                  onError: (err) => toast.error(problemOf(err).message),
                },
              )
            }}
          >
            {m.api_key_revoke()}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

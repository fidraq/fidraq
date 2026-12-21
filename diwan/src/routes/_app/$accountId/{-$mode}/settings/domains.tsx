import { useState } from "react"
import { createFileRoute } from "@tanstack/react-router"
import { useQueryClient } from "@tanstack/react-query"
import { createConnectQueryKey, useMutation } from "@connectrpc/connect-query"
import { Globe, Plus } from "@phosphor-icons/react"
import { toast } from "sonner"
import { createPaymentMethodDomain, listPaymentMethodDomains, updatePaymentMethodDomain } from "@fidraq/proto/fidraq/payments/v1/payment_method_domains-PaymentMethodDomainService_connectquery"
import { PaymentMethodDomainService } from "@fidraq/proto/fidraq/payments/v1/payment_method_domains_pb"
import type { PaymentMethodDomain } from "@fidraq/proto/fidraq/payments/v1/types_pb"
import { queryOf } from "@/core/api/queries"
import { problemOf } from "@/core/errors"
import { paymentsEnvironment, type Mode } from "@/core/mode"
import { useAppForm } from "@/components/form/form"
import { EmptyState, PageHeader } from "@/components/app/states"
import { StatusBadge } from "@/components/app/StatusBadge"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Switch } from "@/components/ui/switch"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { formatDateTime } from "@/lib/format"
import { hostFrom } from "@/lib/host"
import { m } from "@/paraglide/messages"
import { useTimeZone } from "@/core/timezone"
import { Skeletonize } from "@/components/app/Skeletonize"
import { useLoaded } from "@/hooks/use-loaded"
import { placeholderDomains } from "@/core/placeholders"
import { isolate } from "@/lib/bidi"

const domainsQuery = (accountId: string, mode: Mode) => queryOf(listPaymentMethodDomains, { accountId, environment: paymentsEnvironment(mode), pageSize: 100 })

export const Route = createFileRoute("/_app/$accountId/{-$mode}/settings/domains")({
  loader: ({ context, params }) => {
    void context.queryClient.prefetchQuery(domainsQuery(params.accountId, context.mode))
  },
  component: Domains,
})

function useRefreshDomains() {
  const queryClient = useQueryClient()
  return () => queryClient.invalidateQueries({ queryKey: createConnectQueryKey({ schema: PaymentMethodDomainService, cardinality: undefined }) })
}

function Domains() {
  useTimeZone()
  const { accountId } = Route.useParams()
  const { mode } = Route.useRouteContext()
  const { data, loading } = useLoaded(domainsQuery(accountId, mode), placeholderDomains)
  const [adding, setAdding] = useState(false)
  const add = (
    <Button onClick={() => setAdding(true)}>
      <Plus />
      {m.domain_add()}
    </Button>
  )
  const domains = data.paymentMethodDomains
  return (
    <>
      <PageHeader title={m.nav_domains()} actions={!loading && domains.length > 0 ? add : undefined}>
        <p className="max-w-2xl text-sm text-muted-foreground">{m.domains_intro()}</p>
      </PageHeader>
      {!loading && domains.length === 0 ? (
        <EmptyState title={m.domains_empty_title()} body={m.domains_empty_body()} action={add} />
      ) : (
        <Skeletonize loading={loading}>
          <Table className="max-md:hidden">
            <TableHeader>
              <TableRow className="hover:bg-transparent">
                <TableHead>{m.domain_name()}</TableHead>
                <TableHead>{m.payments_status()}</TableHead>
                <TableHead>{m.domain_added()}</TableHead>
                <TableHead className="w-24 text-end">{m.domain_checkouts()}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {domains.map((domain) => (
                <TableRow key={domain.id} className="hover:bg-transparent">
                  <TableCell className="font-medium" dir="ltr">
                    <span className="flex items-center gap-2 rtl:justify-end">
                      <Globe className="size-4 shrink-0 text-muted-foreground" />
                      {domain.domainName}
                    </span>
                  </TableCell>
                  <TableCell>
                    <DomainState domain={domain} />
                  </TableCell>
                  <TableCell className="text-muted-foreground tabular-nums">{formatDateTime(domain.createTime)}</TableCell>
                  <TableCell className="text-end">
                    <DomainSwitch domain={domain} />
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
          <ul className="divide-y border-y md:hidden">
            {domains.map((domain) => (
              <li key={domain.id} className="flex items-center justify-between gap-3 py-3">
                <span className="flex min-w-0 flex-col gap-1">
                  <span className="truncate font-medium" dir="ltr">
                    {domain.domainName}
                  </span>
                  <span>
                    <DomainState domain={domain} />
                  </span>
                </span>
                <DomainSwitch domain={domain} />
              </li>
            ))}
          </ul>
        </Skeletonize>
      )}
      <AddDomainDialog open={adding} onOpenChange={setAdding} />
    </>
  )
}

function DomainState({ domain }: { domain: PaymentMethodDomain }) {
  return domain.enabled ? <StatusBadge tone="success">{m.domain_on()}</StatusBadge> : <StatusBadge tone="neutral">{m.domain_off()}</StatusBadge>
}

function DomainSwitch({ domain }: { domain: PaymentMethodDomain }) {
  const refresh = useRefreshDomains()
  const update = useMutation(updatePaymentMethodDomain)
  return (
    <Switch
      checked={domain.enabled ?? true}
      disabled={update.isPending}
      aria-label={m.domain_toggle({ domain: isolate(domain.domainName) })}
      onCheckedChange={(enabled) =>
        update.mutate(
          { paymentMethodDomainId: domain.id, paymentMethodDomain: { enabled }, updateMask: { paths: ["enabled"] } },
          {
            onSuccess: async () => {
              toast.success(enabled ? m.domain_turned_on({ domain: isolate(domain.domainName) }) : m.domain_turned_off({ domain: isolate(domain.domainName) }))
              await refresh()
            },
            onError: (err) => toast.error(problemOf(err).message),
          },
        )
      }
    />
  )
}

function AddDomainDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { accountId } = Route.useParams()
  const { mode } = Route.useRouteContext()
  const refresh = useRefreshDomains()
  const create = useMutation(createPaymentMethodDomain)
  const form = useAppForm({
    defaultValues: { domainName: "" },
    validators: {
      onSubmitAsync: async ({ value }) => {
        try {
          const domain = await create.mutateAsync({ accountId, environment: paymentsEnvironment(mode), paymentMethodDomain: { domainName: hostFrom(value.domainName) } })
          toast.success(m.domain_added_toast({ domain: isolate(domain.domainName) }))
        } catch (err) {
          return problemOf(err).message
        }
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
          create.reset()
        }
        onOpenChange(next)
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{m.domain_add_title()}</DialogTitle>
          <DialogDescription>{mode === "test" ? m.domain_add_body_test() : m.domain_add_body()}</DialogDescription>
        </DialogHeader>
        <form
          noValidate
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            void form.handleSubmit()
          }}
        >
          <form.AppField name="domainName" validators={{ onChange: ({ value }) => (value.trim() ? undefined : m.form_required({ field: m.domain_name() })) }}>
            {(field) => <field.TextField label={m.domain_name()} placeholder="shop.example.com" autoFocus autoComplete="off" spellCheck={false} dir="ltr" />}
          </form.AppField>
          <form.AppForm>
            <form.FormError />
            <DialogFooter>
              <form.SubmitButton pending={m.domain_adding()}>{m.domain_add()}</form.SubmitButton>
            </DialogFooter>
          </form.AppForm>
        </form>
      </DialogContent>
    </Dialog>
  )
}

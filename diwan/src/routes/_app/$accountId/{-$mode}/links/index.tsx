import { useState } from "react"
import { createFileRoute, Link, useNavigate } from "@tanstack/react-router"
import { listPaymentLinks } from "@fidraq/proto/fidraq/payments/v1/payment_links-PaymentLinkService_connectquery"
import type { PaymentLink } from "@fidraq/proto/fidraq/payments/v1/types_pb"
import { queryOf } from "@/core/api/queries"
import { paymentsEnvironment, type Mode } from "@/core/mode"
import { EmptyState, PageHeader } from "@/components/app/states"
import { LinkState } from "@/components/app/LinkState"
import { CopyButton } from "@/components/app/CopyButton"
import { Button } from "@/components/ui/button"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { formatShortDateTime, formatMoney } from "@/lib/format"
import { Plus } from "@phosphor-icons/react"
import { m } from "@/paraglide/messages"
import { Skeletonize } from "@/components/app/Skeletonize"
import { useLoaded } from "@/hooks/use-loaded"
import { placeholderLinkList } from "@/core/placeholders"
import { useTimeZone } from "@/core/timezone"

const pageSize = 25

type Search = { pages?: string[] }

const linksQuery = (accountId: string, mode: Mode, search: Search) =>
  queryOf(listPaymentLinks, { accountId, environment: paymentsEnvironment(mode), pageSize, pageToken: search.pages?.at(-1) ?? "" })

export const Route = createFileRoute("/_app/$accountId/{-$mode}/links/")({
  validateSearch: (search: Record<string, unknown>): Search => {
    const pages = Array.isArray(search.pages) ? search.pages.filter((p): p is string => typeof p === "string") : []
    return { pages: pages.length > 0 ? pages : undefined }
  },
  loaderDeps: ({ search }) => search,
  loader: ({ context, params, deps }) => {
    void context.queryClient.prefetchQuery(linksQuery(params.accountId, context.mode, deps))
  },
  component: Links,
})

function Links() {
  useTimeZone()
  const { accountId, mode: segment } = Route.useParams()
  const { mode } = Route.useRouteContext()
  const search = Route.useSearch()
  const navigate = useNavigate({ from: Route.fullPath })
  const { data, loading } = useLoaded(linksQuery(accountId, mode, search), () => placeholderLinkList(8))
  const pages = search.pages ?? []
  return (
    <>
      <PageHeader
        title={m.nav_links()}
        actions={
          <Button asChild>
            <Link to="/$accountId/{-$mode}/links/new" params={{ accountId, mode: segment }}>
              <Plus weight="bold" />
              {m.link_create_title()}
            </Link>
          </Button>
        }
      />
      {data.paymentLinks.length === 0 ? (
        <EmptyState
          title={m.links_empty_title()}
          body={m.links_empty_body()}
          action={
            <Button asChild>
              <Link to="/$accountId/{-$mode}/links/new" params={{ accountId, mode: segment }}>
                {m.link_create_title()}
              </Link>
            </Button>
          }
        />
      ) : (
        <>
          <Skeletonize loading={loading}>
            <LinksTable links={data.paymentLinks} />
          </Skeletonize>
          {!loading && (pages.length > 0 || data.nextPageToken) && (
            <div className="flex justify-end gap-2 pt-4">
              <Button variant="outline" disabled={pages.length === 0} onClick={() => void navigate({ search: { pages: pages.length > 1 ? pages.slice(0, -1) : undefined } })}>
                {m.common_previous()}
              </Button>
              <Button variant="outline" disabled={!data.nextPageToken} onClick={() => void navigate({ search: { pages: [...pages, data.nextPageToken] } })}>
                {m.common_next()}
              </Button>
            </div>
          )}
        </>
      )}
    </>
  )
}

function LinksTable({ links }: { links: PaymentLink[] }) {
  const [now] = useState(() => new Date())
  const { accountId, mode } = Route.useParams()
  const navigate = useNavigate()
  const open = (link: PaymentLink) => void navigate({ to: "/$accountId/{-$mode}/links/$linkId", params: { accountId, mode, linkId: link.id } })
  return (
    <>
      <Table className="max-md:hidden">
        <TableHeader>
          <TableRow className="hover:bg-transparent">
            <TableHead>{m.payments_description()}</TableHead>
            <TableHead>{m.link_price()}</TableHead>
            <TableHead>{m.payments_status()}</TableHead>
            <TableHead>{m.link_created()}</TableHead>
            <TableHead className="w-12">
              <span className="sr-only">{m.link_copy()}</span>
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {links.map((link) => (
            <TableRow key={link.id} className="cursor-pointer" onClick={() => open(link)}>
              <TableCell className="max-w-80 truncate">
                <Link to="/$accountId/{-$mode}/links/$linkId" params={{ accountId, mode, linkId: link.id }} className="font-medium outline-none focus-visible:underline" onClick={(e) => e.stopPropagation()}>
                  {link.description}
                </Link>
              </TableCell>
              <TableCell className="tabular-nums">{formatMoney(link.amount, link.currencyCode)}</TableCell>
              <TableCell>
                <LinkState link={link} />
              </TableCell>
              <TableCell className="text-muted-foreground tabular-nums">{formatShortDateTime(link.createTime, now)}</TableCell>
              <TableCell className="text-end">
                <CopyButton value={link.url} label={m.link_copy()} variant="ghost" size="icon" />
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      <ul className="divide-y border-y md:hidden">
        {links.map((link) => (
          <li key={link.id}>
            <Link to="/$accountId/{-$mode}/links/$linkId" params={{ accountId, mode, linkId: link.id }} className="flex flex-col gap-1 py-3">
              <span className="flex items-center justify-between gap-3">
                <span className="truncate font-medium">{link.description}</span>
                <LinkState link={link} />
              </span>
              <span className="flex items-center justify-between gap-3 text-sm text-muted-foreground">
                <span className="tabular-nums">{formatMoney(link.amount, link.currencyCode)}</span>
                <span className="shrink-0 tabular-nums">{formatShortDateTime(link.createTime, now)}</span>
              </span>
            </Link>
          </li>
        ))}
      </ul>
    </>
  )
}

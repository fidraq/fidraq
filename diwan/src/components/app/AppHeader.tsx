import { useEffect, useState, type ComponentType, type ReactNode } from "react"
import { Link, useNavigate, useParams } from "@tanstack/react-router"
import { Bank, CreditCard, CurrencyCircleDollar, EnvelopeSimple, GearSix, Globe, House, LinkSimple, MagnifyingGlass, Plus, Question, type IconProps } from "@phosphor-icons/react"
import { Command, CommandDialog, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList } from "@/components/ui/command"
import { Kbd } from "@/components/ui/kbd"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { SidebarTrigger } from "@/components/ui/sidebar"
import { Button } from "@/components/ui/button"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuShortcut, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { SetupGuide } from "@/components/app/SetupGuide"
import { CreatePaymentDialog } from "@/components/app/CreatePaymentDialog"
import { type PaymentFilterValues } from "@/components/app/PaymentFilters"
import { useCurrencies } from "@/hooks/use-currencies"
import { useMode } from "@/core/mode"
import { looksLikeEmail } from "@/lib/email"
import { amountProblem, westernDigits } from "@/lib/money"
import { formatMoney } from "@/lib/format"
import { m } from "@/paraglide/messages"

const paymentId = /^pi_[A-Za-z0-9]+$/

type Page = { to: "/$accountId/{-$mode}" | "/$accountId/{-$mode}/payments" | "/$accountId/{-$mode}/links" | "/$accountId/{-$mode}/settings" | "/$accountId/{-$mode}/settings/gateways" | "/$accountId/{-$mode}/settings/domains"; label: () => string; icon: ComponentType<IconProps>; key: string }

const pages: Page[] = [
  { to: "/$accountId/{-$mode}", label: m.nav_home, icon: House, key: "h" },
  { to: "/$accountId/{-$mode}/payments", label: m.nav_payments, icon: CreditCard, key: "p" },
  { to: "/$accountId/{-$mode}/links", label: m.nav_links, icon: LinkSimple, key: "l" },
  { to: "/$accountId/{-$mode}/settings", label: m.nav_settings, icon: GearSix, key: "s" },
  { to: "/$accountId/{-$mode}/settings/gateways", label: m.nav_gateways, icon: Bank, key: "w" },
  { to: "/$accountId/{-$mode}/settings/domains", label: m.nav_domains, icon: Globe, key: "d" },
]

function typingIn(target: EventTarget | null) {
  return target instanceof HTMLElement && (target.isContentEditable || ["INPUT", "TEXTAREA", "SELECT"].includes(target.tagName))
}

export function AppHeader({ title }: { title: string }) {
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState("")
  const [help, setHelp] = useState(false)
  const [creating, setCreating] = useState(false)
  const [paying, setPaying] = useState(false)
  const navigate = useNavigate()
  const { accountId = "", mode } = useParams({ strict: false })

  useEffect(() => {
    let leader = 0
    const onKey = (e: KeyboardEvent) => {
      if (e.metaKey || e.ctrlKey || e.altKey || typingIn(e.target) || document.querySelector("[role=dialog], [role=menu], [role=listbox]")) return
      if (e.code === "Slash" && !e.shiftKey) {
        e.preventDefault()
        setOpen(true)
      } else if (e.code === "Slash" && e.shiftKey) {
        e.preventDefault()
        setHelp(true)
      } else if (e.code === "KeyN" && !e.shiftKey && e.timeStamp - leader >= 1000) {
        e.preventDefault()
        setCreating(true)
      } else if (e.code === "KeyG" && !e.shiftKey) {
        leader = e.timeStamp
      } else if (e.timeStamp - leader < 1000) {
        const page = pages.find((p) => e.code === `Key${p.key.toUpperCase()}`)
        leader = 0
        if (page) {
          e.preventDefault()
          void navigate({ to: page.to, params: { accountId, mode } })
        }
      }
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
  }, [navigate, accountId, mode])

  const go = (to: Page["to"]) => {
    setOpen(false)
    void navigate({ to, params: { accountId, mode } })
  }
  const id = query.trim()
  const amountText = westernDigits(id)
  const { currencies } = useCurrencies(accountId, useMode())
  const amountCurrencies = currencies.filter((c) => !amountProblem(amountText, c))
  const findPayments = (search: PaymentFilterValues) => {
    setOpen(false)
    void navigate({ to: "/$accountId/{-$mode}/payments", params: { accountId, mode }, search })
  }

  return (
    <header className="sticky top-(--frame) z-20 flex h-15 shrink-0 items-center gap-2 bg-background/95 px-5 backdrop-blur supports-[backdrop-filter]:bg-background/80 lg:px-10">
      <SidebarTrigger className="-ms-1 size-9 md:hidden" />
      <span className="truncate text-sm font-semibold md:hidden">{title}</span>
      <button
        type="button"
        onClick={() => setOpen(true)}
        className="ms-auto flex size-9 items-center justify-center rounded-full text-muted-foreground transition-colors hover:bg-muted hover:text-foreground md:ms-0 md:h-9 md:w-full md:max-w-100 md:justify-start md:gap-2 md:rounded-lg md:bg-muted/70 md:px-2.5 md:text-sm"
      >
        <MagnifyingGlass className="size-4 shrink-0" />
        <span className="sr-only md:not-sr-only md:flex-1 md:text-start">{m.search_placeholder()}</span>
        <Kbd className="hidden md:inline-flex">/</Kbd>
      </button>
      <CommandDialog open={open} onOpenChange={(next) => {
        setOpen(next)
        if (!next) setQuery("")
      }} title={m.search_title()} description={m.search_description()}>
        <Command>
        <CommandInput value={query} onValueChange={setQuery} placeholder={m.search_input()} />
        <CommandList>
          <CommandEmpty>{m.search_empty()}</CommandEmpty>
          {paymentId.test(id) && (
            <CommandGroup heading={m.nav_payments()}>
              <CommandItem value={id} onSelect={() => {
                setOpen(false)
                void navigate({ to: "/$accountId/{-$mode}/payments/$paymentId", params: { accountId, mode, paymentId: id } })
              }}>
                <CreditCard />
                <span className="font-mono text-xs" dir="ltr">{id}</span>
              </CommandItem>
            </CommandGroup>
          )}
          {looksLikeEmail(id) && (
            <CommandGroup heading={m.nav_payments()}>
              <CommandItem value={`email ${id}`} keywords={[query]} onSelect={() => findPayments({ email: id })}>
                <EnvelopeSimple />
                <span>{m.search_payments_from()}</span>
                <span className="truncate text-muted-foreground" dir="ltr">{id}</span>
              </CommandItem>
            </CommandGroup>
          )}
          {/^[\d٠-٩۰-۹]/.test(id) && amountCurrencies.length > 0 && (
            <CommandGroup heading={m.nav_payments()}>
              {amountCurrencies.map((currency) => (
                <CommandItem key={currency} value={`amount ${amountText} ${currency}`} keywords={[query]} onSelect={() => findPayments({ amount: amountText, currency })}>
                  <CurrencyCircleDollar />
                  <span>{m.search_payments_of()}</span>
                  <span className="text-muted-foreground tabular-nums">{formatMoney(amountText, currency)}</span>
                </CommandItem>
              ))}
            </CommandGroup>
          )}
          <CommandGroup heading={m.search_pages()}>
            {pages.map((page) => (
              <CommandItem key={page.to} value={page.label()} onSelect={() => go(page.to)}>
                <page.icon />
                {page.label()}
              </CommandItem>
            ))}
          </CommandGroup>
        </CommandList>
        </Command>
      </CommandDialog>
      <div className="flex shrink-0 items-center gap-1 md:ms-auto">
        <SetupGuide />
        <HeaderIcon label={m.shortcuts_title()} onClick={() => setHelp(true)}>
          <Question />
        </HeaderIcon>
        <Tooltip>
          <TooltipTrigger asChild>
            <Button asChild variant="ghost" size="icon" className="rounded-full text-muted-foreground hover:text-foreground max-sm:hidden">
              <Link to="/$accountId/{-$mode}/settings" params={{ accountId, mode }} aria-label={m.nav_settings()}>
                <GearSix />
              </Link>
            </Button>
          </TooltipTrigger>
          <TooltipContent>{m.nav_settings()}</TooltipContent>
        </Tooltip>
        <DropdownMenu open={creating} onOpenChange={setCreating}>
          <Tooltip>
            <TooltipTrigger asChild>
              <DropdownMenuTrigger asChild>
                <Button size="icon" className="ms-1 size-8 rounded-full" aria-label={m.create_title()}>
                  <Plus weight="bold" />
                </Button>
              </DropdownMenuTrigger>
            </TooltipTrigger>
            <TooltipContent>
              {m.create_title()} <Kbd className="ms-1">N</Kbd>
            </TooltipContent>
          </Tooltip>
          <DropdownMenuContent
            align="end"
            className="w-56"
            onKeyDown={(e) => {
              if (e.metaKey || e.ctrlKey || e.altKey || (e.code !== "KeyP" && e.code !== "KeyL")) return
              e.preventDefault()
              setCreating(false)
              if (e.code === "KeyP") setPaying(true)
              else void navigate({ to: "/$accountId/{-$mode}/links/new", params: { accountId, mode } })
            }}
          >
            <DropdownMenuLabel className="text-xs font-normal text-muted-foreground">{m.create_title()}</DropdownMenuLabel>
            <DropdownMenuItem onSelect={() => setPaying(true)}>
              <CreditCard />
              {m.create_payment()}
              <DropdownMenuShortcut>P</DropdownMenuShortcut>
            </DropdownMenuItem>
            <DropdownMenuItem onSelect={() => void navigate({ to: "/$accountId/{-$mode}/links/new", params: { accountId, mode } })}>
              <LinkSimple />
              {m.create_link()}
              <DropdownMenuShortcut>L</DropdownMenuShortcut>
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
      <ShortcutsDialog open={help} onOpenChange={setHelp} />
      <CreatePaymentDialog open={paying} onOpenChange={setPaying} />
    </header>
  )
}

function HeaderIcon({ label, onClick, children }: { label: string; onClick: () => void; children: ReactNode }) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Button variant="ghost" size="icon" className="rounded-full text-muted-foreground hover:text-foreground max-sm:hidden" aria-label={label} onClick={onClick}>
          {children}
        </Button>
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  )
}

function Shortcut({ label, keys }: { label: string; keys: string[] }) {
  return (
    <li className="flex items-center justify-between gap-4 py-2">
      <span>{label}</span>
      <span className="flex items-center gap-1" dir="ltr">
        {keys.map((key) => (
          <Kbd key={key}>{key}</Kbd>
        ))}
      </span>
    </li>
  )
}

function ShortcutsDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-sm">
        <DialogHeader>
          <DialogTitle>{m.shortcuts_title()}</DialogTitle>
          <DialogDescription>{m.shortcuts_description()}</DialogDescription>
        </DialogHeader>
        <ul className="divide-y text-sm">
          <Shortcut label={m.shortcuts_search()} keys={["/"]} />
          <Shortcut label={m.shortcuts_help()} keys={["?"]} />
          <Shortcut label={m.create_title()} keys={["n"]} />
          {pages.map((page) => (
            <Shortcut key={page.key} label={m.shortcuts_go({ page: page.label() })} keys={["g", page.key]} />
          ))}
        </ul>
      </DialogContent>
    </Dialog>
  )
}

import { useState, type ComponentType } from "react"
import { Link, useNavigate, useParams } from "@tanstack/react-router"
import { useMutation } from "@connectrpc/connect-query"
import { Bank, Buildings, CaretUpDown, Check, Clock, CreditCard, Flask, Globe, House, Key, LinkSimple, Moon, SignOut, Storefront, Sun, Translate, WebhooksLogo, type IconProps } from "@phosphor-icons/react"
import { signOut as signOutCall } from "@fidraq/proto/fidraq/dashboard/auth/v1/auth-AuthService_connectquery"
import { type Account, type Workspace } from "@fidraq/proto/fidraq/dashboard/workspace/v1/workspace_pb"
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
} from "@/components/ui/sidebar"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { Switch } from "@/components/ui/switch"
import { useLanguage } from "@/components/LanguageProvider"
import { themes, useTheme } from "@/core/theme"
import { oneOf } from "@/lib/oneOf"
import { isSignedOut, signedOut } from "@/core/session/session"
import { toast } from "sonner"
import { problemOf } from "@/core/errors"
import { useMode, useSwitchMode } from "@/core/mode"
import { canManage } from "@/core/workspace/current"
import { useTimeZone } from "@/core/timezone"
import { TimeZoneDialog } from "@/components/app/TimeZoneDialog"
import { RenameAccountDialog, RenameOrganizationDialog } from "@/components/app/RenameDialogs"
import { zoneLabel } from "@/lib/time"
import { m } from "@/paraglide/messages"

type Destination = "/$accountId/{-$mode}" | "/$accountId/{-$mode}/payments" | "/$accountId/{-$mode}/links" | "/$accountId/{-$mode}/settings/gateways" | "/$accountId/{-$mode}/settings/domains" | "/$accountId/{-$mode}/developers/api-keys" | "/$accountId/{-$mode}/developers/webhooks"

export function AppSidebar({ workspace, account, className }: { workspace: Workspace; account: Account; className?: string }) {
  const { dir } = useLanguage()
  const organization = workspace.organizations.find((o) => o.accounts.some((a) => a.id === account.id))
  return (
    <Sidebar side={dir === "rtl" ? "right" : "left"} className={className}>
      <SidebarHeader className="px-3 pt-3">
        <AccountSwitcher workspace={workspace} account={account} />
      </SidebarHeader>
      <SidebarContent className="px-3">
        <SidebarGroup className="px-0">
          <SidebarGroupContent>
            <SidebarMenu className="gap-0.5">
              <NavItem to="/$accountId/{-$mode}" icon={House} label={m.nav_home()} exact />
              <NavItem to="/$accountId/{-$mode}/payments" icon={CreditCard} label={m.nav_payments()} />
              <NavItem to="/$accountId/{-$mode}/links" icon={LinkSimple} label={m.nav_links()} />
            </SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>
        <SidebarGroup className="px-0">
          <SidebarGroupLabel className="h-6.5 px-2 text-xs font-normal text-muted-foreground">{m.nav_settings()}</SidebarGroupLabel>
          <SidebarGroupContent>
            <SidebarMenu className="gap-0.5">
              <NavItem to="/$accountId/{-$mode}/settings/gateways" icon={Bank} label={m.nav_gateways()} />
              <NavItem to="/$accountId/{-$mode}/settings/domains" icon={Globe} label={m.nav_domains()} />
            </SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>
        {canManage(organization) && (
          <SidebarGroup className="px-0">
            <SidebarGroupLabel className="h-6.5 px-2 text-xs font-normal text-muted-foreground">{m.nav_developers()}</SidebarGroupLabel>
            <SidebarGroupContent>
              <SidebarMenu className="gap-0.5">
                <NavItem to="/$accountId/{-$mode}/developers/api-keys" icon={Key} label={m.nav_api_keys()} />
                <NavItem to="/$accountId/{-$mode}/developers/webhooks" icon={WebhooksLogo} label={m.nav_webhooks()} />
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>
        )}
      </SidebarContent>
      <SidebarFooter className="px-3 pb-3">
        <TestModeSwitch />
      </SidebarFooter>
    </Sidebar>
  )
}

function NavItem({ to, icon: Icon, label, exact }: { to: Destination; icon: ComponentType<IconProps>; label: string; exact?: boolean }) {
  const { accountId, mode } = useParams({ strict: false })
  return (
    <SidebarMenuItem>
      <SidebarMenuButton
        asChild
        className="h-7.5 gap-3 px-2 font-medium hover:bg-transparent hover:text-primary active:bg-transparent data-[active=true]:bg-transparent data-[active=true]:font-semibold data-[active=true]:text-primary max-md:h-9 max-md:text-base"
      >
        <Link to={to} params={{ accountId: accountId ?? "", mode }} activeOptions={{ exact }} activeProps={{ "data-active": true }}>
          <Icon className="size-4" />
          <span>{label}</span>
        </Link>
      </SidebarMenuButton>
    </SidebarMenuItem>
  )
}

function AccountAvatar({ name, className }: { name: string; className?: string }) {
  return (
    <span aria-hidden data-slot="avatar" className={`flex shrink-0 items-center justify-center rounded-full bg-primary font-semibold text-primary-foreground ${className ?? ""}`}>
      {name.slice(0, 1).toUpperCase()}
    </span>
  )
}

function AccountSwitcher({ workspace, account }: { workspace: Workspace; account: Account }) {
  const navigate = useNavigate()
  const mode = useMode()
  const switchMode = useSwitchMode()
  const signOut = useMutation(signOutCall)
  const { locale, changeLanguage } = useLanguage()
  const { theme, resolvedTheme, setTheme } = useTheme()
  const ThemeIcon = resolvedTheme === "dark" ? Moon : Sun
  const { zone } = useTimeZone()
  const [pickingZone, setPickingZone] = useState(false)
  const [renaming, setRenaming] = useState<"account" | "organization" | null>(null)
  const organization = workspace.organizations.find((o) => o.accounts.some((a) => a.id === account.id))
  const switchable = workspace.organizations.flatMap((o) => o.accounts).length > 1
  const canRename = canManage(organization)
  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <SidebarMenuButton className="h-11 gap-2 rounded-lg px-1.5">
              <AccountAvatar name={account.displayName} className="size-6 text-xs" />
              <span className="grid flex-1 text-start text-xs leading-4">
                <span className="truncate font-semibold">{mode === "test" ? m.test_mode() : account.displayName}</span>
                <span className="truncate text-muted-foreground">{mode === "test" ? account.displayName : organization?.displayName}</span>
              </span>
              <CaretUpDown className="size-4 text-muted-foreground" />
            </SidebarMenuButton>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" className="w-72 p-1">
            <div className="flex flex-col items-center gap-1 px-3 pt-4 pb-3 text-center">
              <AccountAvatar name={account.displayName} className="size-10 text-base" />
              <span className="mt-1 text-card-title">{account.displayName}</span>
              <span className="text-sm text-muted-foreground">{organization?.displayName}</span>
            </div>
            {canRename && (
              <>
                <DropdownMenuItem className="h-9 gap-2 px-2" onSelect={() => setRenaming("account")}>
                  <Storefront className="size-4" />
                  {m.account_rename()}
                </DropdownMenuItem>
                <DropdownMenuItem className="h-9 gap-2 px-2" onSelect={() => setRenaming("organization")}>
                  <Buildings className="size-4" />
                  {m.organization_rename()}
                </DropdownMenuItem>
              </>
            )}
            <DropdownMenuItem className="h-9 gap-2 px-2" onSelect={() => switchMode(mode === "test" ? "live" : "test")}>
              <Flask className="size-4" />
              {mode === "test" ? m.account_leave_test() : m.account_enter_test()}
            </DropdownMenuItem>
            {switchable &&
              workspace.organizations.map((o) => (
                <DropdownMenuGroup key={o.id}>
                  <DropdownMenuSeparator />
                  <DropdownMenuLabel className="truncate px-2 text-xs font-normal text-muted-foreground">{o.displayName}</DropdownMenuLabel>
                  {o.accounts.map((a) => (
                    <DropdownMenuItem
                      key={a.id}
                      className="h-9 gap-2 px-2"
                      aria-current={a.id === account.id ? "true" : undefined}
                      onSelect={() => {
                        if (a.id !== account.id) void navigate({ to: "/$accountId/{-$mode}", params: { accountId: a.id, mode: undefined } })
                      }}
                    >
                      <AccountAvatar name={a.displayName} className="size-6 rounded-md bg-muted text-xs text-foreground" />
                      <span className="flex-1 truncate text-sm">{a.displayName}</span>
                      {a.id === account.id && <Check className="size-4" />}
                    </DropdownMenuItem>
                  ))}
                </DropdownMenuGroup>
              ))}
            <DropdownMenuSeparator />
            <DropdownMenuLabel className="grid px-2 font-normal leading-4">
              <span className="truncate text-sm font-medium">{workspace.user?.displayName}</span>
              <span className="truncate text-xs text-muted-foreground">{workspace.user?.email}</span>
            </DropdownMenuLabel>
            <DropdownMenuSub>
              <DropdownMenuSubTrigger className="h-9 gap-2 px-2">
                <ThemeIcon className="size-4" />
                {m.theme_label()}
              </DropdownMenuSubTrigger>
              <DropdownMenuSubContent>
                <DropdownMenuRadioGroup
                  value={theme}
                  onValueChange={(v) => {
                    const next = oneOf(themes, v)
                    if (next) setTheme(next)
                  }}
                >
                  <DropdownMenuRadioItem value="system" onSelect={keepOpen}>{m.theme_system()}</DropdownMenuRadioItem>
                  <DropdownMenuRadioItem value="light" onSelect={keepOpen}>{m.theme_light()}</DropdownMenuRadioItem>
                  <DropdownMenuRadioItem value="dark" onSelect={keepOpen}>{m.theme_dark()}</DropdownMenuRadioItem>
                </DropdownMenuRadioGroup>
              </DropdownMenuSubContent>
            </DropdownMenuSub>
            <DropdownMenuItem className="h-9 gap-2 px-2" onSelect={() => setPickingZone(true)}>
              <Clock className="size-4" />
              <span className="flex-1">{m.timezone_title()}</span>
              <span className="max-w-28 truncate text-xs text-muted-foreground" dir="ltr">{zoneLabel(zone)}</span>
            </DropdownMenuItem>
            <DropdownMenuItem className="h-9 gap-2 px-2" onSelect={() => changeLanguage(locale === "ar" ? "en" : "ar")}>
              <Translate className="size-4" />
              <span lang={locale === "ar" ? "en" : "ar"}>{m.language_switch()}</span>
            </DropdownMenuItem>
            <DropdownMenuItem
              className="h-9 gap-2 px-2"
              onSelect={() =>
                signOut.mutate(
                  {},
                  {
                    onSuccess: signedOut,
                    onError: (err) => (isSignedOut(err) ? signedOut() : toast.error(problemOf(err).message)),
                  },
                )
              }
            >
              <SignOut className="size-4" />
              {m.sign_out()}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
        <TimeZoneDialog open={pickingZone} onOpenChange={setPickingZone} />
        <RenameAccountDialog account={account} open={renaming === "account"} onOpenChange={(open) => setRenaming(open ? "account" : null)} />
        {organization && <RenameOrganizationDialog organization={organization} open={renaming === "organization"} onOpenChange={(open) => setRenaming(open ? "organization" : null)} />}
      </SidebarMenuItem>
    </SidebarMenu>
  )
}

function keepOpen(e: Event) {
  e.preventDefault()
}

function TestModeSwitch() {
  const mode = useMode()
  const switchMode = useSwitchMode()
  return (
    <label className="flex h-9 cursor-pointer items-center gap-3 rounded-md px-2 text-sm font-medium">
      <Flask className="size-4" />
      <span className="flex-1">{m.test_mode()}</span>
      <Switch checked={mode === "test"} onCheckedChange={(on) => switchMode(on ? "test" : "live")} />
    </label>
  )
}

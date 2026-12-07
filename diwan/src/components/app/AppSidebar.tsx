import type { ComponentType } from "react"
import { Link, useNavigate, useParams } from "@tanstack/react-router"
import { useMutation } from "@connectrpc/connect-query"
import { Bank, CaretUpDown, Check, CreditCard, Globe, House, LinkSimple, Moon, SignOut, Sun, Translate, type IconProps } from "@phosphor-icons/react"
import { logout } from "@/gen/fidraq/dashboard/auth/v1/auth-AuthService_connectquery"
import type { Account, Workspace } from "@/gen/fidraq/dashboard/workspace/v1/workspace_pb"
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
import { useLanguage } from "@/components/LanguageProvider"
import { useTheme, themes } from "@/core/theme"
import { oneOf } from "@/lib/oneOf"
import { useSessionStore } from "@/core/session/store"
import { segmentOf, useMode } from "@/core/mode"
import { m } from "@/paraglide/messages"

type Destination = "/$accountId/{-$mode}" | "/$accountId/{-$mode}/payments" | "/$accountId/{-$mode}/links" | "/$accountId/{-$mode}/settings/gateways" | "/$accountId/{-$mode}/settings/domains"

export function AppSidebar({ workspace, account }: { workspace: Workspace; account: Account }) {
  const { dir } = useLanguage()
  return (
    <Sidebar side={dir === "rtl" ? "right" : "left"}>
      <SidebarHeader>
        <AccountSwitcher workspace={workspace} account={account} />
      </SidebarHeader>
      <SidebarContent>
        <SidebarGroup>
          <SidebarGroupContent>
            <SidebarMenu>
              <NavItem to="/$accountId/{-$mode}" icon={House} label={m.nav_home()} exact />
              <NavItem to="/$accountId/{-$mode}/payments" icon={CreditCard} label={m.nav_payments()} />
              <NavItem to="/$accountId/{-$mode}/links" icon={LinkSimple} label={m.nav_links()} />
            </SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>
        <SidebarGroup>
          <SidebarGroupLabel>{m.nav_settings()}</SidebarGroupLabel>
          <SidebarGroupContent>
            <SidebarMenu>
              <NavItem to="/$accountId/{-$mode}/settings/gateways" icon={Bank} label={m.nav_gateways()} />
              <NavItem to="/$accountId/{-$mode}/settings/domains" icon={Globe} label={m.nav_domains()} />
            </SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>
      </SidebarContent>
      <SidebarFooter>
        <TestModeSwitch />
        <UserMenu email={workspace.user?.email ?? ""} name={workspace.user?.displayName ?? ""} />
      </SidebarFooter>
    </Sidebar>
  )
}

function NavItem({ to, icon: Icon, label, exact }: { to: Destination; icon: ComponentType<IconProps>; label: string; exact?: boolean }) {
  const { accountId, mode } = useParams({ strict: false })
  return (
    <SidebarMenuItem>
      <SidebarMenuButton asChild>
        <Link to={to} params={{ accountId: accountId ?? "", mode }} activeOptions={{ exact }} activeProps={{ "data-active": true }}>
          <Icon className="size-4" />
          <span>{label}</span>
        </Link>
      </SidebarMenuButton>
    </SidebarMenuItem>
  )
}

function AccountSwitcher({ workspace, account }: { workspace: Workspace; account: Account }) {
  const navigate = useNavigate()
  const organization = workspace.organizations.find((o) => o.accounts.some((a) => a.id === account.id))
  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <SidebarMenuButton size="lg">
              <span className="flex size-8 items-center justify-center rounded-md bg-primary text-sm font-semibold text-primary-foreground">{account.displayName.slice(0, 1).toUpperCase()}</span>
              <span className="grid flex-1 text-start leading-tight">
                <span className="truncate text-sm font-semibold">{account.displayName}</span>
                <span className="truncate text-xs text-muted-foreground">{organization?.displayName}</span>
              </span>
              <CaretUpDown className="size-4" />
            </SidebarMenuButton>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" className="min-w-56">
            {workspace.organizations.map((org) => (
              <div key={org.id}>
                <DropdownMenuLabel className="text-xs text-muted-foreground">{org.displayName}</DropdownMenuLabel>
                {org.accounts.map((a) => (
                  <DropdownMenuItem key={a.id} onSelect={() => void navigate({ to: "/$accountId/{-$mode}", params: { accountId: a.id, mode: undefined } })}>
                    <span className="flex-1">{a.displayName}</span>
                    {a.id === account.id && <Check className="size-4" />}
                  </DropdownMenuItem>
                ))}
              </div>
            ))}
          </DropdownMenuContent>
        </DropdownMenu>
      </SidebarMenuItem>
    </SidebarMenu>
  )
}

function TestModeSwitch() {
  const mode = useMode()
  const navigate = useNavigate()
  const next = mode === "test" ? "live" : "test"
  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <SidebarMenuButton
          role="switch"
          aria-checked={mode === "test"}
          onClick={() => void navigate({ to: ".", params: (p: Record<string, string | undefined>) => ({ ...p, mode: segmentOf(next) }) })}
        >
          <span className="flex-1">{m.test_mode()}</span>
          <span className={`h-4 w-7 rounded-full p-0.5 transition-colors ${mode === "test" ? "bg-amber-500" : "bg-muted-foreground/30"}`}>
            <span className={`block size-3 rounded-full bg-background transition-transform ${mode === "test" ? "translate-x-3 rtl:-translate-x-3" : ""}`} />
          </span>
        </SidebarMenuButton>
      </SidebarMenuItem>
    </SidebarMenu>
  )
}

function UserMenu({ email, name }: { email: string; name: string }) {
  const navigate = useNavigate()
  const clear = useSessionStore((s) => s.actions.logout)
  const signOut = useMutation(logout)
  const { locale, changeLanguage } = useLanguage()
  const { theme, resolvedTheme, setTheme } = useTheme()
  const ThemeIcon = resolvedTheme === "dark" ? Moon : Sun
  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <SidebarMenuButton size="lg">
              <span className="grid flex-1 text-start leading-tight">
                <span className="truncate text-sm font-medium">{name}</span>
                <span className="truncate text-xs text-muted-foreground">{email}</span>
              </span>
              <CaretUpDown className="size-4" />
            </SidebarMenuButton>
          </DropdownMenuTrigger>
          <DropdownMenuContent side="top" align="start" className="min-w-56">
            <DropdownMenuSub>
              <DropdownMenuSubTrigger>
                <ThemeIcon />
                {m.theme_label()}
              </DropdownMenuSubTrigger>
              <DropdownMenuSubContent>
                <DropdownMenuRadioGroup value={theme} onValueChange={(v) => {
                  const next = oneOf(themes, v)
                  if (next) setTheme(next)
                }}>
                  <DropdownMenuRadioItem value="system">{m.theme_system()}</DropdownMenuRadioItem>
                  <DropdownMenuRadioItem value="light">{m.theme_light()}</DropdownMenuRadioItem>
                  <DropdownMenuRadioItem value="dark">{m.theme_dark()}</DropdownMenuRadioItem>
                </DropdownMenuRadioGroup>
              </DropdownMenuSubContent>
            </DropdownMenuSub>
            <DropdownMenuItem onSelect={() => changeLanguage(locale === "ar" ? "en" : "ar")}>
              <Translate className="size-4" />
              <span lang={locale === "ar" ? "en" : "ar"}>{m.language_switch()}</span>
            </DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem
              onSelect={() =>
                signOut.mutate(
                  {},
                  {
                    onSettled: () => {
                      clear()
                      void navigate({ to: "/sign-in" })
                    },
                  },
                )
              }
            >
              <SignOut className="size-4" />
              {m.sign_out()}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </SidebarMenuItem>
    </SidebarMenu>
  )
}

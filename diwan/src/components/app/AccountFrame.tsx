import { useEffect, type CSSProperties, type ReactNode } from "react"
import { useRouter } from "@tanstack/react-router"
import type { Account, Workspace } from "@fidraq/proto/fidraq/dashboard/workspace/v1/workspace_pb"
import { SidebarInset, SidebarProvider, useSidebar } from "@/components/ui/sidebar"
import { Button } from "@/components/ui/button"
import { AppSidebar } from "@/components/app/AppSidebar"
import { AppHeader } from "@/components/app/AppHeader"
import { TestFrame } from "@/components/app/TestFrame"
import { useMode, useSwitchMode } from "@/core/mode"
import { m } from "@/paraglide/messages"

export function AccountFrame({ workspace, account, children }: { workspace: Workspace; account: Account; children: ReactNode }) {
  const mode = useMode()
  const switchMode = useSwitchMode()
  const test = mode === "test"
  const frame: CSSProperties = { "--frame": test ? "var(--spacing-test-frame)" : "0px", "--sidebar-width": "15rem" }
  return (
    <SidebarProvider style={frame} className="bg-background pt-(--frame)">
      {test && (
        <div className="fixed inset-x-0 top-0 z-30">
          <TestFrame
            action={
              <Button size="sm" onClick={() => switchMode("live")}>
                {m.test_frame_switch()}
              </Button>
            }
          />
        </div>
      )}
      <CloseMenuOnNavigate />
      <AppSidebar workspace={workspace} account={account} className="top-(--frame) h-[calc(100svh-var(--frame))]" />
      <SidebarInset className="min-w-0">
        <AppHeader title={account.displayName} />
        <div className="flex-1 px-5 pb-10 lg:px-10">{children}</div>
      </SidebarInset>
    </SidebarProvider>
  )
}

function CloseMenuOnNavigate() {
  const router = useRouter()
  const { setOpenMobile } = useSidebar()
  useEffect(() => router.subscribe("onBeforeNavigate", () => setOpenMobile(false)), [router, setOpenMobile])
  return null
}

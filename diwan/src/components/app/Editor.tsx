import { useState, useSyncExternalStore, type ReactNode } from "react"
import { DesktopTower, DeviceMobile, LockSimple, X } from "@phosphor-icons/react"
import { cn } from "cn"
import { Button } from "@/components/ui/button"
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group"
import { oneOf } from "@/lib/oneOf"
import { m } from "@/paraglide/messages"

export function EditorLayout({ title, action, onClose, form, preview }: { title: string; action: ReactNode; onClose: () => void; form: ReactNode; preview: ReactNode }) {
  return (
    <div className="flex min-h-0 flex-1 flex-col bg-background">
      <header className="flex h-17 shrink-0 items-center gap-4 border-b border-border-subtle px-6">
        <Button variant="ghost" size="icon" onClick={onClose} aria-label={m.common_close()}>
          <X />
        </Button>
        <span aria-hidden className="h-5 w-px bg-border" />
        <h1 className="flex-1 truncate text-sm font-medium">{title}</h1>
        {action}
      </header>
      <div className="flex min-h-0 flex-1 flex-col overflow-y-auto lg:flex-row lg:overflow-hidden">
        <div className="shrink-0 px-6 py-6 lg:w-150 lg:overflow-y-auto lg:px-12">{form}</div>
        <div className="min-w-0 shrink-0 bg-muted px-6 py-6 lg:flex-1 lg:shrink lg:overflow-y-auto lg:px-12">{preview}</div>
      </div>
    </div>
  )
}

const devices = ["phone", "desktop"] as const
type Device = (typeof devices)[number]

const sizes: Record<Device, { width: number; height: number }> = {
  desktop: { width: 1062, height: 831 },
  phone: { width: 390, height: 780 },
}

export function PreviewPanel({ host, children }: { host: string; children: (device: Device) => ReactNode }) {
  const [device, setDevice] = useState<Device>("desktop")
  return (
    <div className="mx-auto flex max-w-[43rem] flex-col gap-6">
      <div className="flex items-center justify-between">
        <h2 className="text-section">{m.preview_title()}</h2>
        <ToggleGroup type="single" variant="outline" size="sm" aria-label={m.preview_device()} value={device} onValueChange={(v) => {
          const next = oneOf(devices, v)
          if (next) setDevice(next)
        }}>
          <ToggleGroupItem value="phone" aria-label={m.preview_phone()}>
            <DeviceMobile />
          </ToggleGroupItem>
          <ToggleGroupItem value="desktop" aria-label={m.preview_desktop()}>
            <DesktopTower />
          </ToggleGroupItem>
        </ToggleGroup>
      </div>
      <PreviewFrame host={host} device={device}>
        {children(device)}
      </PreviewFrame>
    </div>
  )
}

function useWidth(element: HTMLElement | null) {
  return useSyncExternalStore(
    (notify) => {
      if (!element) return () => undefined
      const observer = new ResizeObserver(notify)
      observer.observe(element)
      return () => observer.disconnect()
    },
    () => element?.clientWidth ?? 0,
    () => 0,
  )
}

function PreviewFrame({ host, device, children }: { host: string; device: Device; children: ReactNode }) {
  const { width, height } = sizes[device]
  const [viewport, setViewport] = useState<HTMLDivElement | null>(null)
  const scale = useWidth(viewport) / width
  return (
    <div className={cn("mx-auto overflow-hidden rounded-xl bg-background shadow-frame transition-[width] duration-200", device === "desktop" ? "w-full" : "w-80")}>
      <div className="flex h-5 items-center gap-1 px-2" dir="ltr">
        <span className="size-1.5 rounded-full bg-border" />
        <span className="size-1.5 rounded-full bg-border" />
        <span className="size-1.5 rounded-full bg-border" />
        <span className="mx-auto flex items-center gap-1 rounded-full bg-muted px-3 text-[0.625rem] leading-4 text-muted-foreground">
          <LockSimple className="size-2.5" />
          {host}
        </span>
      </div>
      <div ref={setViewport} className="relative overflow-hidden" style={{ aspectRatio: `${width} / ${height}` }}>
        <div className="absolute start-0 top-0 origin-top-left rtl:origin-top-right" style={{ width, height, transform: `scale(${scale})` }}>
          {children}
        </div>
      </div>
    </div>
  )
}

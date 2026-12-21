import { useState } from "react"
import { Check } from "@phosphor-icons/react"
import { Command, CommandDialog, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList } from "@/components/ui/command"
import { browserTimeZone, useTimeZone } from "@/core/timezone"
import { allZones, formatOffset, offsetMinutes, zoneLabel, zoneSearchText } from "@/lib/time"
import { m } from "@/paraglide/messages"
import { isolate } from "@/lib/bidi"

function Row({ value, label, selected, now, onSelect }: { value: string; label: string; selected: boolean; now: Date; onSelect: () => void }) {
  return (
    <CommandItem value={value} onSelect={onSelect} className="gap-3">
      <span className="flex-1 truncate">{label}</span>
      <span className="text-xs text-muted-foreground tabular-nums" dir="ltr">
        {formatOffset(offsetMinutes(now, value))}
      </span>
      <Check className={selected ? "size-4 text-primary" : "invisible size-4"} />
    </CommandItem>
  )
}

export function TimeZoneDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { zone, followsBrowser, setTimeZone } = useTimeZone()
  const [now] = useState(() => new Date())
  const [query, setQuery] = useState("")
  const words = query.trim().toLowerCase().replaceAll("_", " ").split(/[\s/]+/).filter(Boolean)
  const zones = allZones().filter((z) => words.every((w) => zoneSearchText(z).includes(w)))
  const pick = (next: string | undefined) => {
    setTimeZone(next)
    setQuery("")
    onOpenChange(false)
  }
  return (
    <CommandDialog open={open} onOpenChange={(next) => {
      if (!next) setQuery("")
      onOpenChange(next)
    }} title={m.timezone_title()} description={m.timezone_description()}>
      <Command shouldFilter={false}>
        <CommandInput value={query} onValueChange={setQuery} placeholder={m.timezone_search()} />
        <CommandList>
          <CommandEmpty>{m.timezone_empty()}</CommandEmpty>
          {words.length === 0 && (
          <CommandGroup>
            <Row value={browserTimeZone} label={m.timezone_browser({ zone: isolate(zoneLabel(browserTimeZone)) })} selected={followsBrowser} now={now} onSelect={() => pick(undefined)} />
          </CommandGroup>
          )}
          <CommandGroup heading={m.timezone_all()}>
            {zones.map((z) => (
              <Row key={z} value={z} label={zoneLabel(z)} selected={!followsBrowser && z === zone} now={now} onSelect={() => pick(z)} />
            ))}
          </CommandGroup>
        </CommandList>
      </Command>
    </CommandDialog>
  )
}


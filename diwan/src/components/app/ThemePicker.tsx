import { Desktop, Moon, Sun } from "@phosphor-icons/react"
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group"
import { themes, useTheme } from "@/core/theme"
import { oneOf } from "@/lib/oneOf"
import { m } from "@/paraglide/messages"

export function ThemePicker() {
  const { theme, setTheme } = useTheme()
  return (
    <ToggleGroup
      type="single"
      size="sm"
      spacing={0}
      aria-label={m.theme_label()}
      value={theme}
      onValueChange={(v) => {
        const next = oneOf(themes, v)
        if (next) setTheme(next)
      }}
      className="rounded-lg bg-muted p-0.5"
    >
      <ToggleGroupItem value="system" aria-label={m.theme_system()} className="size-6 rounded-md data-[state=on]:bg-background data-[state=on]:shadow-sm dark:data-[state=on]:bg-white/12">
        <Desktop />
      </ToggleGroupItem>
      <ToggleGroupItem value="light" aria-label={m.theme_light()} className="size-6 rounded-md data-[state=on]:bg-background data-[state=on]:shadow-sm dark:data-[state=on]:bg-white/12">
        <Sun />
      </ToggleGroupItem>
      <ToggleGroupItem value="dark" aria-label={m.theme_dark()} className="size-6 rounded-md data-[state=on]:bg-background data-[state=on]:shadow-sm dark:data-[state=on]:bg-white/12">
        <Moon />
      </ToggleGroupItem>
    </ToggleGroup>
  )
}

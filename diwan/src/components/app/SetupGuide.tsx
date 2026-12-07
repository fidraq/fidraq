import { CheckCircle, Circle } from "@phosphor-icons/react"
import { cn } from "cn"
import { Progress } from "@/components/ui/progress"
import { m } from "@/paraglide/messages"

export interface SetupStep {
  id: string
  label: string
  done: boolean
}

export function SetupGuide({ steps, className }: { steps: SetupStep[]; className?: string }) {
  const done = steps.filter((s) => s.done).length
  return (
    <section aria-label={m.setup_guide_title()} className={cn("w-73 rounded-2xl border border-border-subtle bg-popover p-3 text-popover-foreground shadow-float", className)}>
      <h2 className="py-2 text-sm font-semibold">{m.setup_guide_title()}</h2>
      <Progress value={steps.length === 0 ? 0 : (done / steps.length) * 100} aria-label={m.setup_progress({ done, total: steps.length })} className="h-1" />
      <ul className="mt-3 rounded-lg bg-muted p-1">
        {steps.map((step) => (
          <li key={step.id} className="flex h-9 items-center gap-2.5 rounded-md px-2 text-sm">
            {step.done ? <CheckCircle weight="fill" className="size-4 shrink-0 text-primary" /> : <Circle className="size-4 shrink-0 text-primary" />}
            <span className={cn(step.done && "text-muted-foreground line-through decoration-muted-foreground/40")}>{step.label}</span>
            {step.done && <span className="sr-only">{m.setup_step_done()}</span>}
          </li>
        ))}
      </ul>
    </section>
  )
}

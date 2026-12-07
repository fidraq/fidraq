import type { ReactNode } from "react"
import { cn } from "cn"
import { Badge } from "@/components/ui/badge"

export type Tone = "success" | "warning" | "danger" | "info" | "neutral"

const tones: Record<Tone, string> = {
  success: "bg-success-soft text-success",
  warning: "bg-warning-soft text-warning",
  danger: "bg-danger-soft text-danger",
  info: "bg-info-soft text-info",
  neutral: "bg-neutral-soft text-neutral",
}

export function StatusBadge({ tone, children }: { tone: Tone; children: ReactNode }) {
  return <Badge className={cn("font-semibold", tones[tone])}>{children}</Badge>
}

import { useState, type ComponentProps } from "react"
import { Check, Copy } from "@phosphor-icons/react"
import { toast } from "sonner"
import { Button } from "@/components/ui/button"
import { m } from "@/paraglide/messages"

export function CopyButton({ value, label, children, ...button }: { value: string; label: string } & Omit<ComponentProps<typeof Button>, "onClick">) {
  const [copied, setCopied] = useState(false)
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(value)
      setCopied(true)
      toast.success(m.common_copied())
      setTimeout(() => setCopied(false), 1500)
    } catch {
      toast.error(m.common_copy_failed())
    }
  }
  return (
    <Button
      aria-label={children ? undefined : label}
      onClick={(e) => {
        e.stopPropagation()
        void copy()
      }}
      {...button}
    >
      {copied ? <Check /> : <Copy />}
      {children}
    </Button>
  )
}

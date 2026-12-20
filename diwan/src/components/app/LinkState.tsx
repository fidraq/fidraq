import { useState } from "react"
import { timestampMs } from "@bufbuild/protobuf/wkt"
import type { PaymentLink } from "@fidraq/proto/fidraq/payments/v1/types_pb"
import { StatusBadge } from "@/components/app/StatusBadge"
import { m } from "@/paraglide/messages"

export function LinkState({ link }: { link: PaymentLink }) {
  const [now] = useState(() => Date.now())
  if (link.expireTime && timestampMs(link.expireTime) <= now) return <StatusBadge tone="neutral">{m.link_expired()}</StatusBadge>
  if (!link.active) return <StatusBadge tone="neutral">{m.link_inactive()}</StatusBadge>
  return <StatusBadge tone="success">{m.link_active()}</StatusBadge>
}

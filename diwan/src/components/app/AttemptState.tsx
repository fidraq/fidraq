import { Attempt_State } from "@fidraq/proto/fidraq/payments/v1/types_pb"
import { StatusBadge, type Tone } from "@/components/app/StatusBadge"
import { m } from "@/paraglide/messages"

const states: Record<Attempt_State, { label: () => string; tone: Tone }> = {
  [Attempt_State.STATE_UNSPECIFIED]: { label: m.intent_state_unknown, tone: "neutral" },
  [Attempt_State.CREATED]: { label: m.attempt_state_created, tone: "neutral" },
  [Attempt_State.REQUIRES_ACTION]: { label: m.intent_state_requires_action, tone: "warning" },
  [Attempt_State.PROCESSING]: { label: m.intent_state_processing, tone: "info" },
  [Attempt_State.CAPTURING]: { label: m.intent_state_processing, tone: "info" },
  [Attempt_State.SUCCEEDED]: { label: m.intent_state_succeeded, tone: "success" },
  [Attempt_State.FAILED]: { label: m.attempt_state_failed, tone: "danger" },
  [Attempt_State.EXPIRED]: { label: m.attempt_state_expired, tone: "neutral" },
  [Attempt_State.CANCELED]: { label: m.intent_state_canceled, tone: "neutral" },
}

export function AttemptState({ state }: { state: Attempt_State }) {
  const { label, tone } = states[state]
  return <StatusBadge tone={tone}>{label()}</StatusBadge>
}

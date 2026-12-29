import { PaymentIntent_State } from "@fidraq/proto/fidraq/payments/v1/types_pb"
import { StatusBadge, type Tone } from "@/components/app/StatusBadge"
import { m } from "@/paraglide/messages"

const states: Record<PaymentIntent_State, { label: () => string; tone: Tone }> = {
  [PaymentIntent_State.STATE_UNSPECIFIED]: { label: m.intent_state_unknown, tone: "neutral" },
  [PaymentIntent_State.REQUIRES_PAYMENT_METHOD]: { label: m.intent_state_incomplete, tone: "neutral" },
  [PaymentIntent_State.REQUIRES_ACTION]: { label: m.intent_state_requires_action, tone: "warning" },
  [PaymentIntent_State.PROCESSING]: { label: m.intent_state_processing, tone: "info" },
  [PaymentIntent_State.SUCCEEDED]: { label: m.intent_state_succeeded, tone: "success" },
  [PaymentIntent_State.CANCELED]: { label: m.intent_state_canceled, tone: "neutral" },
}

export function IntentState({ state }: { state: PaymentIntent_State }) {
  const { label, tone } = states[state]
  return <StatusBadge tone={tone}>{label()}</StatusBadge>
}

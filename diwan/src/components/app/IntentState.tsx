import { PaymentIntent_State } from "@/gen/fidraq/payments/v1/types_pb"
import { m } from "@/paraglide/messages"

const labels: Record<PaymentIntent_State, () => string> = {
  [PaymentIntent_State.UNSPECIFIED]: m.intent_state_unknown,
  [PaymentIntent_State.REQUIRES_PAYMENT_METHOD]: m.intent_state_incomplete,
  [PaymentIntent_State.REQUIRES_ACTION]: m.intent_state_requires_action,
  [PaymentIntent_State.PROCESSING]: m.intent_state_processing,
  [PaymentIntent_State.SUCCEEDED]: m.intent_state_succeeded,
  [PaymentIntent_State.CANCELED]: m.intent_state_canceled,
}

export function IntentState({ state }: { state: PaymentIntent_State }) {
  return <span className="text-sm">{labels[state]()}</span>
}

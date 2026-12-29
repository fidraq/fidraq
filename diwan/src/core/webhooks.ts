import { WebhookDelivery_Failure, type WebhookEndpoint } from "@fidraq/proto/fidraq/dashboard/developer/v1/webhooks_pb"
import { formatDateTime } from "@/lib/format"
import { m } from "@/paraglide/messages"
import { isolate } from "@/lib/bidi"

export const eventGroups = [
  {
    title: () => m.webhook_group_payment_intents(),
    events: [
      { type: "payment_intent.succeeded", body: () => m.webhook_event_intent_succeeded() },
      { type: "payment_intent.payment_failed", body: () => m.webhook_event_intent_failed() },
      { type: "payment_intent.canceled", body: () => m.webhook_event_intent_canceled() },
    ],
  },
  {
    title: () => m.webhook_group_checkout_sessions(),
    events: [
      { type: "checkout_session.completed", body: () => m.webhook_event_session_completed() },
      { type: "checkout_session.expired", body: () => m.webhook_event_session_expired() },
      { type: "checkout_session.canceled", body: () => m.webhook_event_session_canceled() },
    ],
  },
]

const failures: Record<WebhookDelivery_Failure, () => string> = {
  [WebhookDelivery_Failure.FAILURE_UNSPECIFIED]: () => "",
  [WebhookDelivery_Failure.TIMEOUT]: () => m.webhook_failure_timeout(),
  [WebhookDelivery_Failure.DNS]: () => m.webhook_failure_dns(),
  [WebhookDelivery_Failure.TLS]: () => m.webhook_failure_tls(),
  [WebhookDelivery_Failure.REFUSED]: () => m.webhook_failure_refused(),
  [WebhookDelivery_Failure.NOT_PUBLIC]: () => m.webhook_failure_not_public(),
  [WebhookDelivery_Failure.NOT_HTTPS]: () => m.webhook_failure_not_https(),
  [WebhookDelivery_Failure.CONNECTION]: () => m.webhook_failure_connection(),
}

export function failureText(failure: WebhookDelivery_Failure) {
  return failures[failure]()
}

export const allEvents = eventGroups.flatMap((g) => g.events.map((e) => e.type))

export function failingNote(endpoint: WebhookEndpoint) {
  if (!endpoint.enabled && endpoint.disableTime) return m.webhook_turned_off_note({ time: isolate(formatDateTime(endpoint.disableTime)) })
  if (endpoint.firstFailureTime && endpoint.turnOffTime) {
    return m.webhook_failing_note({ since: isolate(formatDateTime(endpoint.firstFailureTime)), off: isolate(formatDateTime(endpoint.turnOffTime)) })
  }
  return undefined
}

import { create } from "@bufbuild/protobuf"
import { timestampNow } from "@bufbuild/protobuf/wkt"
import { PaymentIntent_State, PaymentIntentSchema, PaymentLinkSchema, type PaymentIntent, type PaymentLink } from "@fidraq/proto/fidraq/payments/v1/types_pb"
import { ListPaymentLinksResponseSchema, type ListPaymentLinksResponse } from "@fidraq/proto/fidraq/payments/v1/payment_links_pb"
import { ListCheckoutSessionsResponseSchema, type ListCheckoutSessionsResponse } from "@fidraq/proto/fidraq/payments/v1/checkout_sessions_pb"
import { ListPaymentMethodDomainsResponseSchema, type ListPaymentMethodDomainsResponse } from "@fidraq/proto/fidraq/payments/v1/payment_method_domains_pb"
import { Organization_Role, WorkspaceSchema, type Workspace } from "@fidraq/proto/fidraq/dashboard/workspace/v1/workspace_pb"
import { Gateway_Type, ListGatewaysResponseSchema, type ListGatewaysResponse } from "@fidraq/proto/fidraq/dashboard/gateway/v1/gateway_pb"
import { ListGatewayRequestsResponseSchema, type ListGatewayRequestsResponse } from "@fidraq/proto/fidraq/dashboard/gateway/v1/gateway_requests_pb"
import { ListApiKeysResponseSchema, PublishableKeySchema, type ListApiKeysResponse, type PublishableKey } from "@fidraq/proto/fidraq/dashboard/developer/v1/api_keys_pb"
import type { Mode } from "@/core/mode"
import {
  ListWebhookDeliveriesResponseSchema,
  ListWebhookEndpointsResponseSchema,
  WebhookEndpointSchema,
  type ListWebhookDeliveriesResponse,
  type ListWebhookEndpointsResponse,
  type WebhookEndpoint,
} from "@fidraq/proto/fidraq/dashboard/developer/v1/webhooks_pb"
import {
  ListAttemptsResponseSchema,
  ListPaymentIntentsResponseSchema,
  type ListAttemptsResponse,
  type ListPaymentIntentsResponse,
} from "@fidraq/proto/fidraq/payments/v1/payment_intents_pb"
import { ActivitySummarySchema, type ActivitySummary } from "@fidraq/proto/fidraq/dashboard/activity/v1/activity_pb"

const descriptions = ["Order 1042 · 2 items", "Monthly subscription", "Gift card", "Order 1039", "Consultation booking", "Delivery fee"]
const emails = ["customer@example.com", "name.surname@example.com", "buyer@example.com", "hello@example.com"]

export function placeholderIntents(count: number): PaymentIntent[] {
  return Array.from({ length: count }, (_, i) =>
    create(PaymentIntentSchema, {
      id: `placeholder_${i}`,
      amount: ["125.000", "48.500", "9.750", "310.000"][i % 4],
      currencyCode: "BHD",
      state: PaymentIntent_State.SUCCEEDED,
      description: descriptions[i % descriptions.length],
      customerDetails: { email: emails[i % emails.length] },
      createTime: timestampNow(),
    }),
  )
}

export function placeholderIntentList(count: number): ListPaymentIntentsResponse {
  return create(ListPaymentIntentsResponseSchema, { paymentIntents: placeholderIntents(count) })
}

const curve = [0, 0, 0, 0, 0, 0, 0, 2, 5, 9, 12, 14, 13, 15, 17, 16, 14, 12, 10, 8, 6, 4, 2, 1]

export function placeholderSummary(timeZone: string, currencyCode: string): ActivitySummary {
  return create(ActivitySummarySchema, {
    timeZone,
    currencies: [
      {
        currencyCode: currencyCode || "BHD",
        todayAmount: "1250.500",
        yesterdayAmount: "980.250",
        todayCount: 12,
        yesterdayCount: 9,
        todayHourlyAmounts: curve.map((v) => `${v * 10}.000`),
        yesterdayHourlyAmounts: curve.map((v) => `${v * 8}.000`),
      },
    ],
  })
}

export function placeholderLink(i = 0): PaymentLink {
  return create(PaymentLinkSchema, {
    id: `placeholder_${i}`,
    amount: ["25.000", "120.000", "7.500"][i % 3],
    currencyCode: "BHD",
    description: descriptions[i % descriptions.length],
    active: true,
    url: "https://checkout.example.com/l/placeholder",
    createTime: timestampNow(),
  })
}

export function placeholderLinkList(count: number): ListPaymentLinksResponse {
  return create(ListPaymentLinksResponseSchema, { paymentLinks: Array.from({ length: count }, (_, i) => placeholderLink(i)) })
}

export function placeholderSessionList(count: number): ListCheckoutSessionsResponse {
  return create(ListCheckoutSessionsResponseSchema, {
    checkoutSessions: placeholderIntents(count).map((intent, i) => ({ id: `placeholder_${i}`, paymentIntent: intent })),
  })
}

export function placeholderIntent(): PaymentIntent {
  return placeholderIntents(1)[0]
}

export function placeholderAttempts(): ListAttemptsResponse {
  return create(ListAttemptsResponseSchema, {})
}

export function placeholderRequests(): ListGatewayRequestsResponse {
  return create(ListGatewayRequestsResponseSchema, {})
}

export function placeholderSessions(): ListCheckoutSessionsResponse {
  return create(ListCheckoutSessionsResponseSchema, {})
}

export function placeholderDomains(): ListPaymentMethodDomainsResponse {
  return create(ListPaymentMethodDomainsResponseSchema, {
    paymentMethodDomains: ["shop.example.com", "www.example.com"].map((domainName, i) => ({ id: `placeholder_${i}`, domainName, enabled: true, createTime: timestampNow() })),
  })
}

export function placeholderApiKeys(): ListApiKeysResponse {
  return create(ListApiKeysResponseSchema, {
    apiKeys: ["Shop server", "Order sync"].map((displayName, i) => ({ id: `placeholder_${i}`, displayName, secretHint: "aB3d", creator: { displayName: "Owner", email: "owner@example.com" }, createTime: timestampNow() })),
  })
}

export function placeholderPublishableKey(mode: Mode): PublishableKey {
  return create(PublishableKeySchema, { key: `pk_${mode}_${"0".repeat(28)}` })
}

export function placeholderGateways(): ListGatewaysResponse {
  return create(ListGatewaysResponseSchema, {
    gateways: [
      {
        id: "placeholder_0",
        type: Gateway_Type.MPGS,
        displayName: "Main gateway",
        host: "ap-gateway.mastercard.com",
        merchantId: "TEST000000000",
        passwordSet: true,
        routedCurrencyCodes: ["BHD"],
        capabilitiesCheckTime: timestampNow(),
        createTime: timestampNow(),
      },
    ],
  })
}

export function placeholderWorkspace(): Workspace {
  return create(WorkspaceSchema, {
    user: { displayName: "Your name", email: "you@example.com" },
    organizations: [{ id: "placeholder", displayName: "Your organization", role: Organization_Role.OWNER, accounts: [{ id: "placeholder", displayName: "Your business" }] }],
  })
}

export function placeholderWebhookEndpoints(): ListWebhookEndpointsResponse {
  return create(ListWebhookEndpointsResponseSchema, {
    webhookEndpoints: ["https://shop.example/webhooks/fidraq", "https://orders.example/hooks"].map((url, i) => ({ id: `placeholder_${i}`, url, enabled: true, eventTypes: ["payment_intent.succeeded", "checkout_session.completed"], createTime: timestampNow() })),
  })
}

export function placeholderWebhookEndpoint(): WebhookEndpoint {
  return create(WebhookEndpointSchema, { id: "placeholder", url: "https://shop.example/webhooks/fidraq", enabled: true, eventTypes: ["payment_intent.succeeded", "checkout_session.completed"], createTime: timestampNow() })
}

export function placeholderWebhookDeliveries(): ListWebhookDeliveriesResponse {
  return create(ListWebhookDeliveriesResponseSchema, {
    webhookDeliveries: [0, 1, 2].map((i) => ({ eventId: `placeholder_${i}`, eventType: "payment_intent.succeeded", responseStatus: 200, attemptCount: 1, lastAttemptTime: timestampNow(), createTime: timestampNow() })),
  })
}

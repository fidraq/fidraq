export type Locale = "auto" | "en" | "ar";

export interface FidraqOptions {
  locale?: Locale;
}

export interface Appearance {
  variables?: {
    colorPrimary?: string;
    colorBackground?: string;
    colorText?: string;
    colorDanger?: string;
    fontFamily?: string;
    fontSizeBase?: string;
    spacingUnit?: string;
    borderRadius?: string;
  };
}

export interface CustomerDetails {
  name?: string;
  email?: string;
  phone?: string;
}

/**
 * The session as the customer's browser sees it. Fields that state the same
 * fact as the API carry the API's name and value, but this is a smaller,
 * flatter object than the API's CheckoutSession: the amount and currency sit
 * on it directly, and it never holds the client secret or metadata.
 */
export interface CheckoutSession {
  id: string;
  environment: "TEST" | "LIVE";
  uiMode: "HOSTED_PAGE" | "EMBEDDED_PAGE" | "ELEMENTS";
  state: "OPEN" | "COMPLETE" | "EXPIRED" | "CANCELED";
  amount: string;
  currencyCode: string;
  description: string;
  merchantDisplayName: string;
  cardBrands: string[];
  customerDetails: CustomerDetails;
  returnUrl: string;
  expireTime: string;
}

export type CheckoutStatus =
  | "loading"
  | "open"
  | "unavailable"
  | "processing"
  | "requires_action"
  | "confirming"
  | "succeeded"
  | "failed"
  | "in_progress_elsewhere"
  | "exhausted"
  | "complete"
  | "expired"
  | "canceled"
  | "notice"
  | "error";

export type FidraqErrorCode =
  | "card_invalid"
  | "card_declined"
  | "card_form_unavailable"
  | "card_form_failed"
  | "customer_invalid"
  | "payment_in_progress"
  | "payment_canceled"
  | "attempts_exhausted"
  | "session_ended"
  | "confirm_in_progress"
  | "element_not_mounted"
  | "element_not_ready"
  | "publishable_key_invalid"
  | "publishable_key_wrong_mode"
  | "network"
  | "api_error";

export type FidraqUsageErrorCode =
  | "invalid_publishable_key"
  | "invalid_client_secret"
  | "invalid_mount_target"
  | "invalid_handler"
  | "element_exists"
  | "element_mounted"
  | "element_destroyed"
  | "embedded_mounted"
  | "embedded_destroyed"
  | "customer_field_in_element";

export interface FidraqUsageError extends Error {
  readonly name: "FidraqUsageError";
  readonly code: FidraqUsageErrorCode;
}

export interface FidraqError {
  code: FidraqErrorCode;
  message: string;
  field?: "number" | "expiry" | "cvc" | "name" | "email" | "phone";
}

export interface CheckoutChange {
  status: CheckoutStatus;
  error: FidraqError | null;
  cancelable: boolean;
  capturing: boolean;
  session: CheckoutSession | null;
}

export type ConfirmResult = { type: "success" } | { type: "error"; error: FidraqError };

export interface ConfirmOptions {
  customerDetails?: CustomerDetails;
  takeOver?: boolean;
  redirect?: "always" | "if_required";
}

export interface PaymentElement {
  mount(target: string | HTMLElement): void;
  unmount(): void;
  destroy(): void;
  focus(): void;
  on(event: "ready", handler: (event: { session: CheckoutSession | null }) => void): () => void;
  on(event: "loaderror", handler: (event: { error: FidraqError }) => void): () => void;
  on(event: "change", handler: (event: { complete: boolean }) => void): () => void;
  on(event: "focus" | "blur", handler: (event: Record<string, never>) => void): () => void;
}

export interface Checkout {
  readonly session: CheckoutSession | null;
  readonly status: CheckoutStatus;
  createPaymentElement(): PaymentElement;
  confirm(options?: ConfirmOptions): Promise<ConfirmResult>;
  cancel(): Promise<ConfirmResult>;
  on(event: "change", handler: (event: CheckoutChange) => void): () => void;
}

export interface EmbeddedCheckout {
  mount(target: string | HTMLElement): void;
  unmount(): void;
  destroy(): void;
}

export interface Fidraq {
  initCheckout(options: { clientSecret: string; appearance?: Appearance }): Promise<Checkout>;
  initEmbeddedCheckout(options: { clientSecret: string }): Promise<EmbeddedCheckout>;
}

declare global {
  interface Window {
    Fidraq: (publishableKey: string, options?: FidraqOptions) => Fidraq;
  }
  function Fidraq(publishableKey: string, options?: FidraqOptions): Fidraq;
}

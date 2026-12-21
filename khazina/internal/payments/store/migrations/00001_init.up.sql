-- ============================================================================
-- TYPES
-- ============================================================================

CREATE TYPE environment AS ENUM ('test', 'live');
CREATE TYPE gateway_type AS ENUM ('mpgs');
CREATE TYPE payment_intent_status AS ENUM (
    'requires_payment_method',
    'requires_action',
    'processing',
    'succeeded',
    'canceled'
);
CREATE TYPE checkout_session_status AS ENUM ('open', 'complete', 'expired', 'canceled');
CREATE TYPE checkout_ui_mode AS ENUM ('hosted_page', 'embedded_page', 'elements');
CREATE TYPE customer_field AS ENUM ('off', 'optional', 'required');
CREATE TYPE payment_method_type AS ENUM ('card', 'apple_pay');
CREATE TYPE payment_attempt_status AS ENUM (
    'created',
    'requires_action',
    'processing',
    'capturing',
    'succeeded',
    'failed',
    'expired',
    'canceled'
);
CREATE TYPE payment_intent_cancellation_reason AS ENUM ('merchant_canceled', 'expired');
CREATE TYPE payment_attempt_cancellation_reason AS ENUM ('merchant_canceled', 'customer_canceled');
CREATE TYPE authentication_method AS ENUM ('three_d_secure', 'device', 'none');
CREATE TYPE authentication_status AS ENUM ('authenticated', 'attempted', 'failed', 'unavailable');
CREATE TYPE webhook_delivery_status AS ENUM ('pending', 'succeeded', 'failed');

-- ============================================================================
-- GATEWAYS
-- ============================================================================

CREATE TABLE gateways (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id UUID NOT NULL REFERENCES identity.accounts(id),
    environment environment NOT NULL,

    type gateway_type NOT NULL,
    name VARCHAR(100) NOT NULL,

    -- What the merchant entered (for MPGS: host and merchant id); fixed once created.
    config JSONB NOT NULL DEFAULT '{}',
    secret BYTEA NOT NULL,
    -- What verification discovered from the gateway (card brands, currencies).
    capabilities JSONB NOT NULL DEFAULT '{}',
    capabilities_checked_at TIMESTAMPTZ,
    -- Set when the latest check with the stored password failed; cleared by the next one that passes.
    check_failed_at TIMESTAMPTZ,
    check_error TEXT,

    -- The secret the gateway sends with its notifications, sealed like the password but bound to its own purpose.
    -- Notifications only make Fidraq check a payment sooner; without a secret none are asked for.
    notification_secret BYTEA,
    notification_secret_set_at TIMESTAMPTZ,
    -- The last notification with the right secret, and the last one refused for a wrong secret; written at most once a minute.
    notification_received_at TIMESTAMPTZ,
    notification_refused_at TIMESTAMPTZ,

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at TIMESTAMPTZ,
    -- Only a verified gateway that is not deleted can take payments; gateway_routes points here through this column.
    routable BOOLEAN GENERATED ALWAYS AS (capabilities_checked_at IS NOT NULL AND deleted_at IS NULL) STORED,

    CONSTRAINT gateways_check_failure_has_reason CHECK ((check_failed_at IS NULL) = (check_error IS NULL)),
    CONSTRAINT gateways_notification_secret_has_time CHECK ((notification_secret IS NULL) = (notification_secret_set_at IS NULL)),
    CONSTRAINT gateways_notification_times_need_secret CHECK (notification_secret IS NOT NULL OR (notification_received_at IS NULL AND notification_refused_at IS NULL)),

    UNIQUE (id, account_id, environment),
    UNIQUE (id, account_id, environment, routable)
);

-- One gateway per merchant account: a failed connect is fixed, not connected again.
CREATE UNIQUE INDEX idx_gateways_one_per_merchant ON gateways (account_id, environment, type, (config->>'host'), (config->>'merchant_id'))
    WHERE deleted_at IS NULL;

-- Which gateway takes each currency's payments: one per currency, so a payment never has two places to go.
-- Changed only while the account's gateways are locked FOR UPDATE; an attempt locks its gateway FOR SHARE.
CREATE TABLE gateway_routes (
    account_id UUID NOT NULL,
    environment environment NOT NULL,
    currency VARCHAR(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    gateway_id UUID NOT NULL,
    gateway_routable BOOLEAN NOT NULL DEFAULT true CHECK (gateway_routable),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    PRIMARY KEY (account_id, environment, currency),
    CONSTRAINT gateway_routes_to_routable_gateway FOREIGN KEY (gateway_id, account_id, environment, gateway_routable)
        REFERENCES gateways(id, account_id, environment, routable)
);

CREATE INDEX idx_gateway_routes_gateway ON gateway_routes (gateway_id);

-- ============================================================================
-- SETTINGS
-- ============================================================================

CREATE TABLE account_settings (
    account_id UUID NOT NULL REFERENCES identity.accounts(id),
    environment environment NOT NULL,
    -- NULL until the merchant picks one; reads fall back to the currency routed first.
    default_currency VARCHAR(3) CHECK (default_currency ~ '^[A-Z]{3}$'),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    PRIMARY KEY (account_id, environment)
);

-- ============================================================================
-- PAYMENT INTENTS
-- ============================================================================

CREATE TABLE payment_intents (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id UUID NOT NULL REFERENCES identity.accounts(id),
    environment environment NOT NULL,

    amount_minor BIGINT NOT NULL CHECK (amount_minor > 0),
    currency VARCHAR(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),

    status payment_intent_status NOT NULL DEFAULT 'requires_payment_method',
    cancellation_reason payment_intent_cancellation_reason,

    description TEXT,
    external_id VARCHAR(255),
    metadata JSONB NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(metadata) = 'object'),

    succeeded_at TIMESTAMPTZ,
    canceled_at TIMESTAMPTZ,

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT payment_intents_succeeded_at CHECK (status != 'succeeded' OR succeeded_at IS NOT NULL),
    CONSTRAINT payment_intents_canceled_at CHECK (status != 'canceled' OR canceled_at IS NOT NULL),
    CONSTRAINT payment_intents_cancellation_reason CHECK ((status = 'canceled') = (cancellation_reason IS NOT NULL)),

    UNIQUE (id, account_id, environment)
);

CREATE INDEX idx_payment_intents_external_id ON payment_intents (account_id, environment, external_id)
    WHERE external_id IS NOT NULL;

CREATE INDEX idx_payment_intents_list ON payment_intents (account_id, environment, created_at DESC, id DESC);
CREATE INDEX idx_payment_intents_amount ON payment_intents (account_id, environment, currency, amount_minor);
CREATE INDEX idx_payment_intents_succeeded ON payment_intents (account_id, environment, succeeded_at)
    WHERE status = 'succeeded';

-- The dashboard's default view (succeeded only): link clicks leave many unpaid intents behind.
CREATE INDEX idx_payment_intents_list_by_status ON payment_intents (account_id, environment, status, created_at DESC, id DESC);

-- ============================================================================
-- PAYMENT LINKS
-- ============================================================================

CREATE TABLE payment_links (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id UUID NOT NULL REFERENCES identity.accounts(id),
    environment environment NOT NULL,

    amount_minor BIGINT NOT NULL CHECK (amount_minor > 0),
    currency VARCHAR(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    description TEXT NOT NULL,
    -- Copied onto every payment intent the link makes.
    metadata JSONB NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(metadata) = 'object'),

    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    expires_at TIMESTAMPTZ,

    name_field customer_field,
    email_field customer_field,
    phone_field customer_field,

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    UNIQUE (id, account_id, environment)
);

CREATE INDEX idx_payment_links_list ON payment_links (account_id, environment, created_at DESC, id DESC);

-- ============================================================================
-- CHECKOUT SESSIONS
-- ============================================================================

-- A site where an account's customers pay through an embedded page or
-- fidraq.js. Host names are stored lowercase, in ASCII (punycode for IDNs).
CREATE TABLE payment_method_domains (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id UUID NOT NULL REFERENCES identity.accounts(id),
    environment environment NOT NULL,
    domain_name VARCHAR(253) NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    UNIQUE (account_id, environment, domain_name),
    CONSTRAINT payment_method_domains_lowercase CHECK (domain_name = lower(domain_name)),
    CONSTRAINT payment_method_domains_localhost CHECK (domain_name != 'localhost' OR environment = 'test')
);

CREATE TABLE checkout_sessions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id UUID NOT NULL,
    environment environment NOT NULL,
    payment_intent_id UUID NOT NULL UNIQUE,
    payment_link_id UUID,

    status checkout_session_status NOT NULL DEFAULT 'open',
    ui_mode checkout_ui_mode NOT NULL DEFAULT 'hosted_page',
    return_url TEXT,

    -- Set by the merchant or by the link page before the session exists, and locked for the customer.
    customer_email VARCHAR(320),
    customer_name VARCHAR(100),
    -- E.164, for example +966501234567.
    customer_phone VARCHAR(20),

    name_field customer_field,
    email_field customer_field,
    phone_field customer_field,

    -- No default: the service sets it from the database clock, 24 hours or the link's expiry.
    expires_at TIMESTAMPTZ NOT NULL,
    completed_at TIMESTAMPTZ,
    canceled_at TIMESTAMPTZ,

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT checkout_sessions_completed_at CHECK (status != 'complete' OR completed_at IS NOT NULL),
    CONSTRAINT checkout_sessions_canceled_at CHECK (status != 'canceled' OR canceled_at IS NOT NULL),
    CONSTRAINT checkout_sessions_return_url CHECK (ui_mode = 'hosted_page' OR return_url IS NOT NULL),

    FOREIGN KEY (payment_intent_id, account_id, environment)
        REFERENCES payment_intents(id, account_id, environment),
    FOREIGN KEY (payment_link_id, account_id, environment)
        REFERENCES payment_links(id, account_id, environment)
);

CREATE INDEX idx_checkout_sessions_payment_link ON checkout_sessions (payment_link_id)
    WHERE payment_link_id IS NOT NULL;
CREATE INDEX idx_checkout_sessions_list ON checkout_sessions (account_id, environment, created_at DESC, id DESC);

-- ============================================================================
-- IDEMPOTENCY KEYS
-- ============================================================================

-- A key a merchant sent with a create, kept 24 hours like Stripe's. Within
-- that time the same key with the same request returns what it made; after
-- it, the key is free again. A UUID key, from the request field or the
-- Idempotency-Key header, is stored in lower case; any other header key is
-- printable ASCII stored as sent.
CREATE TABLE idempotency_keys (
    account_id UUID NOT NULL,
    environment environment NOT NULL,
    key VARCHAR(255) NOT NULL,
    operation VARCHAR(64) NOT NULL,
    request_hash BYTEA NOT NULL CHECK (octet_length(request_hash) = 32),
    resource_id UUID NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,

    PRIMARY KEY (account_id, environment, key),
    CONSTRAINT idempotency_keys_printable CHECK (key ~ '^[!-~]([ -~]*[!-~])?$'),
    CONSTRAINT idempotency_keys_expire_after_create CHECK (expires_at > created_at)
);

CREATE INDEX idx_idempotency_keys_expiry ON idempotency_keys (expires_at);

-- ============================================================================
-- PAYMENT ATTEMPTS
-- ============================================================================

CREATE TABLE payment_attempts (
    id UUID PRIMARY KEY,
    account_id UUID NOT NULL,
    environment environment NOT NULL,
    payment_intent_id UUID NOT NULL,
    gateway_id UUID NOT NULL,

    -- An attempt always charges its intent's amount and currency.
    payment_method_type payment_method_type NOT NULL,
    status payment_attempt_status NOT NULL DEFAULT 'created',
    cancellation_reason payment_attempt_cancellation_reason,

    -- The gateway order id is this attempt's id; gateway_data is the adapter's private state.
    gateway_data JSONB NOT NULL DEFAULT '{"v": 1}',
    -- The id the gateway knows this attempt by, so a person can find it in the gateway's portal.
    -- Set on insert for gateways whose ids we choose (MPGS: the attempt id as the order id).
    gateway_reference VARCHAR(100),
    -- What the customer must do now while requires_action; safe to send to the browser.
    next_action JSONB,
    -- What we show for this method, normalized by the adapter: card brand, last 4, ...
    payment_method_details JSONB,

    authentication_method authentication_method,
    authentication_status authentication_status,
    eci VARCHAR(2),
    liability_shift BOOLEAN,

    failure_code VARCHAR(50),
    -- The gateway's own code behind failure_code, kept here because the request log fails open.
    gateway_failure_code VARCHAR(100),

    payer_ip INET NOT NULL,
    payer_user_agent TEXT NOT NULL,

    idempotency_key VARCHAR(64) NOT NULL,
    -- SHA-256 of what the request asked for; a replayed key with a different request is refused.
    request_hash BYTEA NOT NULL CHECK (octet_length(request_hash) = 32),

    -- What the customer typed for this attempt, filling what the session left empty.
    customer_email VARCHAR(320),
    customer_name VARCHAR(100),
    customer_phone VARCHAR(20),

    -- No default: the insert sets 15 minutes from now, or the session's expiry if that is sooner.
    expires_at TIMESTAMPTZ NOT NULL,
    -- Raised by one in every UPDATE query, never set from Go; a gateway answer is applied only to the version it was asked about.
    version BIGINT NOT NULL DEFAULT 0,
    -- When we committed to sending the capture, just before the call. NULL while capturing means the gateway
    -- reported a payment we never asked for, so reconcile's not-found rule must never fail it: a person decides.
    capture_sent_at TIMESTAMPTZ,
    -- When Start was claimed: a second Start never reaches the gateway, so no transaction id is sent twice.
    started_at TIMESTAMPTZ,
    -- When the attempt entered capturing. Reconcile and the one-hour alert measure from it.
    capturing_at TIMESTAMPTZ,

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT payment_attempts_cancellation_reason CHECK ((status = 'canceled') = (cancellation_reason IS NOT NULL)),
    CONSTRAINT payment_attempts_capturing_at CHECK (status NOT IN ('capturing', 'succeeded') OR capturing_at IS NOT NULL),

    CONSTRAINT payment_attempts_idempotency_key UNIQUE (account_id, environment, idempotency_key),
    UNIQUE (id, account_id, environment),
    UNIQUE (id, payment_intent_id),
    FOREIGN KEY (payment_intent_id, account_id, environment)
        REFERENCES payment_intents(id, account_id, environment),
    CONSTRAINT payment_attempts_gateway_same_account FOREIGN KEY (gateway_id, account_id, environment)
        REFERENCES gateways(id, account_id, environment)
);

CREATE INDEX idx_payment_attempts_payment_intent ON payment_attempts (payment_intent_id);

CREATE UNIQUE INDEX idx_payment_attempts_one_active_per_intent ON payment_attempts (payment_intent_id)
    WHERE status IN ('created', 'requires_action', 'processing', 'capturing');

CREATE UNIQUE INDEX idx_payment_attempts_one_capture_per_intent ON payment_attempts (payment_intent_id)
    WHERE status IN ('capturing', 'succeeded');

CREATE INDEX idx_payment_attempts_capturing ON payment_attempts (capturing_at)
    WHERE status = 'capturing';

CREATE INDEX idx_payment_attempts_open_expiry ON payment_attempts (expires_at, id)
    WHERE status IN ('created', 'requires_action', 'processing');

CREATE INDEX idx_payment_attempts_gateway_captures ON payment_attempts (gateway_id, capture_sent_at)
    WHERE status = 'succeeded';

-- ============================================================================
-- GATEWAY REQUESTS
-- ============================================================================

-- Every HTTP call to a gateway, recorded by the adapters' HTTP transport. A log for
-- people and disputes; payment logic never reads it.
CREATE TABLE gateway_requests (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id UUID NOT NULL,
    environment environment NOT NULL,
    gateway_id UUID NOT NULL,
    payment_intent_id UUID,
    payment_attempt_id UUID,

    method VARCHAR(10) NOT NULL,
    url TEXT NOT NULL,
    -- Every header name; values only for headers on the allowlist, others read [redacted].
    request_headers TEXT NOT NULL,
    response_headers TEXT,
    -- Text, not JSONB: a failing gateway may answer with HTML, and that is the answer worth keeping.
    request_body TEXT,
    response_body TEXT,
    -- NULL when no response came back; error says why.
    http_status SMALLINT,
    error TEXT,

    started_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finished_at TIMESTAMPTZ,

    CONSTRAINT gateway_requests_attempt_has_intent CHECK (payment_attempt_id IS NULL OR payment_intent_id IS NOT NULL),

    FOREIGN KEY (gateway_id, account_id, environment)
        REFERENCES gateways(id, account_id, environment),
    FOREIGN KEY (payment_intent_id, account_id, environment)
        REFERENCES payment_intents(id, account_id, environment),
    FOREIGN KEY (payment_attempt_id, payment_intent_id)
        REFERENCES payment_attempts(id, payment_intent_id)
);

CREATE INDEX idx_gateway_requests_payment_intent ON gateway_requests (payment_intent_id, started_at DESC, id DESC)
    WHERE payment_intent_id IS NOT NULL;
CREATE INDEX idx_gateway_requests_gateway ON gateway_requests (gateway_id, started_at DESC, id DESC);

CREATE INDEX idx_checkout_sessions_customer_email ON checkout_sessions (account_id, environment, lower(customer_email))
    WHERE customer_email IS NOT NULL;
CREATE INDEX idx_payment_attempts_customer_email ON payment_attempts (account_id, environment, lower(customer_email))
    WHERE customer_email IS NOT NULL;

-- What happened, written in the same transaction as the change itself. data is the object as the API returned it at that moment, so a late delivery never shows newer state.
CREATE TABLE events (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id UUID NOT NULL REFERENCES identity.accounts(id),
    environment environment NOT NULL,
    type TEXT NOT NULL CHECK (type ~ '^[a-z_]+\.[a-z_]+$'),
    data JSONB NOT NULL CHECK (jsonb_typeof(data) = 'object'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- Catch-up reads events in (xact_id, seq) order, and only those whose transaction is older than the reader's snapshot xmin. Every such transaction has finished, so nothing can later appear behind the reader's place.
    seq BIGINT NOT NULL GENERATED ALWAYS AS IDENTITY,
    xact_id XID8 NOT NULL DEFAULT pg_current_xact_id(),

    UNIQUE (id, account_id, environment)
);

CREATE INDEX idx_events_account ON events (account_id, environment, xact_id, seq);
CREATE INDEX idx_events_created ON events (created_at);

CREATE TABLE webhook_endpoints (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id UUID NOT NULL REFERENCES identity.accounts(id),
    environment environment NOT NULL,

    url TEXT NOT NULL CHECK (url LIKE 'https://%' AND length(url) <= 2048),
    description TEXT NOT NULL DEFAULT '' CHECK (length(description) <= 500),
    event_types TEXT[] NOT NULL CHECK (cardinality(event_types) > 0),
    -- The whsec_ secret, encrypted like gateway passwords: a key version byte, then the sealed bytes bound to the endpoint id.
    secret BYTEA NOT NULL,

    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    -- Set when deliveries start failing and cleared by the next success; three days of it turns the endpoint off.
    failing_since TIMESTAMPTZ,
    disabled_at TIMESTAMPTZ,

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT webhook_endpoints_disabled CHECK (disabled_at IS NULL OR NOT enabled),
    UNIQUE (id, account_id, environment)
);

CREATE INDEX idx_webhook_endpoints_account ON webhook_endpoints (account_id, environment, created_at);

-- One row per event and endpoint; a resend reuses it, so the webhook-id stays the same.
CREATE TABLE webhook_deliveries (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    event_id UUID NOT NULL,
    endpoint_id UUID NOT NULL,
    account_id UUID NOT NULL,
    environment environment NOT NULL,

    status webhook_delivery_status NOT NULL DEFAULT 'pending',
    attempts SMALLINT NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    -- A resend starts a new generation; jobs of an older one stop without sending or recording.
    generation INTEGER NOT NULL DEFAULT 0 CHECK (generation >= 0),
    last_attempt_at TIMESTAMPTZ,
    next_attempt_at TIMESTAMPTZ,
    -- What the merchant's server answered last time; NULL with error set when no answer came.
    response_status SMALLINT,
    response_body TEXT CHECK (length(response_body) <= 1024),
    error TEXT CHECK (error IN ('timeout', 'dns', 'tls', 'refused', 'not_public', 'connection', 'not_https')),

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    UNIQUE (event_id, endpoint_id),
    FOREIGN KEY (event_id, account_id, environment)
        REFERENCES events(id, account_id, environment) ON DELETE CASCADE,
    FOREIGN KEY (endpoint_id, account_id, environment)
        REFERENCES webhook_endpoints(id, account_id, environment) ON DELETE CASCADE
);

CREATE INDEX idx_webhook_deliveries_endpoint ON webhook_deliveries (endpoint_id, created_at DESC, id DESC);

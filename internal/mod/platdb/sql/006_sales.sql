-- An account at an outside service that sends a project data. An id a service
-- gives is only unique within one of these.
CREATE TABLE core.connections (
	project_id uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	id         bigint GENERATED ALWAYS AS IDENTITY,
	provider   text NOT NULL,                  -- stripe; app is the project's own server, through revenue()
	account    text NOT NULL DEFAULT '',       -- the service's id for it; '' while there is only one
	live       boolean NOT NULL DEFAULT true,  -- false: the service's test mode
	created_at timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (project_id, id),
	UNIQUE (project_id, provider, account, live)
);
CALL core.guard('core.connections');

-- What was sold, for how much, and where the buyer came from, in one shape
-- whatever the service. Amounts are in the currency's smallest unit; external_id
-- is the service's own id. Links the service made between its objects (customer,
-- invoice, checkout) are kept as its ids: they often arrive before the object.
CREATE SCHEMA sales;

CREATE TABLE sales.products (
	project_id    uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	id            bigint GENERATED ALWAYS AS IDENTITY,
	connection_id bigint NOT NULL,
	external_id   text NOT NULL,
	name          text NOT NULL DEFAULT '', -- '' until the service told us
	active        boolean NOT NULL DEFAULT true,
	PRIMARY KEY (project_id, id),
	UNIQUE (project_id, connection_id, external_id),
	FOREIGN KEY (project_id, connection_id) REFERENCES core.connections (project_id, id) ON DELETE CASCADE
);
CALL core.guard('sales.products');

CREATE TABLE sales.prices (
	project_id    uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	id            bigint GENERATED ALWAYS AS IDENTITY,
	connection_id bigint NOT NULL,
	external_id   text NOT NULL,
	product_id    bigint NOT NULL,
	unit_amount   bigint, -- NULL: not fixed (tiered, metered), or only its id is known so far
	currency      text NOT NULL DEFAULT '',
	every         text CHECK (every IN ('once', 'day', 'week', 'month', 'year')), -- NULL: not known yet
	every_count   integer NOT NULL DEFAULT 1, -- 3 with month: a quarter
	PRIMARY KEY (project_id, id),
	UNIQUE (project_id, connection_id, external_id),
	FOREIGN KEY (project_id, connection_id) REFERENCES core.connections (project_id, id) ON DELETE CASCADE,
	FOREIGN KEY (project_id, product_id) REFERENCES sales.products (project_id, id) ON DELETE CASCADE
);
CALL core.guard('sales.prices');

-- The visit a buyer came back in from a payment page.
CREATE TABLE sales.checkouts (
	project_id  uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	external_id text NOT NULL,
	returned_at timestamptz NOT NULL,
	touch_id    bigint,
	PRIMARY KEY (project_id, external_id),
	FOREIGN KEY (project_id, touch_id) REFERENCES people.touches (project_id, id)
);
CREATE INDEX checkouts_touch ON sales.checkouts (project_id, touch_id) WHERE touch_id IS NOT NULL;
CALL core.guard('sales.checkouts');

-- Money that came in. amount is what the buyer paid; account_amount what it was
-- in the account's own currency, so sums never mix currencies.
CREATE TABLE sales.payments (
	project_id       uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	id               bigint GENERATED ALWAYS AS IDENTITY,
	connection_id    bigint NOT NULL,
	external_id      text NOT NULL,
	at               timestamptz NOT NULL,
	kind             text NOT NULL CHECK (kind IN ('payment', 'renewal')), -- renewal: a subscription went on
	amount           bigint NOT NULL,
	currency         text NOT NULL,
	account_amount   bigint NOT NULL,
	account_currency text NOT NULL,
	customer         text NOT NULL DEFAULT '',
	payment_intent   text NOT NULL DEFAULT '',
	invoice          text NOT NULL DEFAULT '',
	subscription     text NOT NULL DEFAULT '',
	checkout         text NOT NULL DEFAULT '',
	billing_reason   text NOT NULL DEFAULT '', -- why the service made the invoice
	named_user       text NOT NULL DEFAULT '', -- the account the payment itself named
	user_id          text NOT NULL DEFAULT '', -- the account it was matched to
	matched_by       text NOT NULL DEFAULT '' CHECK (matched_by IN ('', 'reference', 'email', 'checkout', 'visit', 'customer')),
	unmatched        text NOT NULL DEFAULT '', -- why it was not
	-- The credit: where the buyer first came from, and the visit they paid in.
	-- *_from says which visit that is; '' is no credit at all.
	first_from       text NOT NULL DEFAULT '' CHECK (first_from IN ('', 'first-visit', 'signup', 'checkout', 'visit')),
	first_touch_id   bigint,
	last_from        text NOT NULL DEFAULT '' CHECK (last_from IN ('', 'first-visit', 'signup', 'checkout', 'visit')),
	last_touch_id    bigint,
	PRIMARY KEY (project_id, id),
	UNIQUE (project_id, connection_id, external_id),
	FOREIGN KEY (project_id, connection_id) REFERENCES core.connections (project_id, id) ON DELETE CASCADE,
	FOREIGN KEY (project_id, first_touch_id) REFERENCES people.touches (project_id, id),
	FOREIGN KEY (project_id, last_touch_id) REFERENCES people.touches (project_id, id)
);
CREATE INDEX payments_at ON sales.payments (project_id, at);
CREATE INDEX payments_customer ON sales.payments (project_id, customer, at) WHERE customer <> '';
CREATE INDEX payments_user ON sales.payments (project_id, user_id, at) WHERE user_id <> '';
CREATE INDEX payments_subscription ON sales.payments (project_id, subscription, at) WHERE subscription <> '';
CREATE INDEX payments_checkout ON sales.payments (project_id, checkout) WHERE checkout <> '';
CREATE INDEX payments_first_touch ON sales.payments (project_id, first_touch_id) WHERE first_touch_id IS NOT NULL;
CREATE INDEX payments_last_touch ON sales.payments (project_id, last_touch_id) WHERE last_touch_id IS NOT NULL;
CALL core.guard('sales.payments');

-- What a payment was for.
CREATE TABLE sales.payment_lines (
	project_id  uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	payment_id  bigint NOT NULL,
	line        integer NOT NULL,
	product_id  bigint NOT NULL,
	price_id    bigint,
	description text NOT NULL DEFAULT '',
	quantity    bigint, -- NULL with amount: only the product is known (before v0.43)
	amount      bigint, -- after discounts, in the payment's currency
	PRIMARY KEY (project_id, payment_id, line),
	FOREIGN KEY (project_id, payment_id) REFERENCES sales.payments (project_id, id) ON DELETE CASCADE,
	FOREIGN KEY (project_id, product_id) REFERENCES sales.products (project_id, id) ON DELETE CASCADE,
	FOREIGN KEY (project_id, price_id) REFERENCES sales.prices (project_id, id) ON DELETE SET NULL (price_id)
);
CREATE INDEX payment_lines_product ON sales.payment_lines (project_id, product_id);
CALL core.guard('sales.payment_lines');

-- Money given back. Its credit is its payment's.
CREATE TABLE sales.refunds (
	project_id       uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	id               bigint GENERATED ALWAYS AS IDENTITY,
	connection_id    bigint NOT NULL,
	external_id      text NOT NULL,
	payment_id       bigint,                   -- NULL: it named none we know
	named_payment    text NOT NULL DEFAULT '', -- the payment's external_id, which may still come
	at               timestamptz NOT NULL,
	amount           bigint NOT NULL CHECK (amount >= 0),
	currency         text NOT NULL,
	account_amount   bigint NOT NULL,          -- also positive
	account_currency text NOT NULL,
	status           text NOT NULL CHECK (status IN ('succeeded', 'pending', 'requires_action', 'failed', 'canceled')),
	PRIMARY KEY (project_id, id),
	UNIQUE (project_id, connection_id, external_id),
	FOREIGN KEY (project_id, connection_id) REFERENCES core.connections (project_id, id) ON DELETE CASCADE,
	FOREIGN KEY (project_id, payment_id) REFERENCES sales.payments (project_id, id) ON DELETE CASCADE
);
CREATE INDEX refunds_at ON sales.refunds (project_id, at);
CREATE INDEX refunds_payment ON sales.refunds (project_id, payment_id);
CALL core.guard('sales.refunds');

-- A buyer asked their bank for the money back.
CREATE TABLE sales.disputes (
	project_id    uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	id            bigint GENERATED ALWAYS AS IDENTITY,
	connection_id bigint NOT NULL,
	external_id   text NOT NULL,
	payment_id    bigint,
	named_payment text NOT NULL DEFAULT '',
	at            timestamptz NOT NULL,
	amount        bigint NOT NULL,
	currency      text NOT NULL,
	reason        text NOT NULL DEFAULT '',
	status        text NOT NULL, -- the service's word for it: needs_response, under_review, won, lost, ...
	updated_at    timestamptz NOT NULL, -- of the newest news applied
	PRIMARY KEY (project_id, id),
	UNIQUE (project_id, connection_id, external_id),
	FOREIGN KEY (project_id, connection_id) REFERENCES core.connections (project_id, id) ON DELETE CASCADE,
	FOREIGN KEY (project_id, payment_id) REFERENCES sales.payments (project_id, id) ON DELETE CASCADE
);
CREATE INDEX disputes_payment ON sales.disputes (project_id, payment_id);
CALL core.guard('sales.disputes');

-- Subscriptions as they now are; subscription_changes is how they got there.
CREATE TABLE sales.subscriptions (
	project_id         uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	id                 bigint GENERATED ALWAYS AS IDENTITY,
	connection_id      bigint NOT NULL,
	external_id        text NOT NULL,
	customer           text NOT NULL DEFAULT '',
	named_user         text NOT NULL DEFAULT '', -- the account its checkout or metadata named
	status             text NOT NULL,            -- the service's word for it: trialing, active, past_due, canceled, ...
	monthly            bigint NOT NULL, -- list price per month
	currency           text NOT NULL,
	paid_share         double precision NOT NULL DEFAULT 1, -- of the list price while discounted; 0 is free
	discount_ends_at   timestamptz, -- NULL: no end
	started_at         timestamptz,
	trial_ends_at      timestamptz,
	cancels_at         timestamptz, -- told to end then
	ended_at           timestamptz,
	updated_at         timestamptz, -- of the newest news applied; NULL: only its account is known so far
	PRIMARY KEY (project_id, id),
	UNIQUE (project_id, connection_id, external_id),
	FOREIGN KEY (project_id, connection_id) REFERENCES core.connections (project_id, id) ON DELETE CASCADE
);
CALL core.guard('sales.subscriptions');

CREATE TABLE sales.subscription_items (
	project_id      uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	subscription_id bigint NOT NULL,
	item            integer NOT NULL,
	product_id      bigint NOT NULL,
	price_id        bigint,
	quantity        bigint NOT NULL DEFAULT 1,
	PRIMARY KEY (project_id, subscription_id, item),
	FOREIGN KEY (project_id, subscription_id) REFERENCES sales.subscriptions (project_id, id) ON DELETE CASCADE,
	FOREIGN KEY (project_id, product_id) REFERENCES sales.products (project_id, id) ON DELETE CASCADE,
	FOREIGN KEY (project_id, price_id) REFERENCES sales.prices (project_id, id) ON DELETE SET NULL (price_id)
);
CREATE INDEX subscription_items_product ON sales.subscription_items (project_id, product_id);
CALL core.guard('sales.subscription_items');

-- A row each time one of these changed; it held until the subscription's next.
CREATE TABLE sales.subscription_changes (
	project_id      uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	subscription_id bigint NOT NULL,
	at              timestamptz NOT NULL,
	status          text NOT NULL,
	monthly         bigint NOT NULL,
	currency        text NOT NULL,
	cancels_at      timestamptz,
	PRIMARY KEY (project_id, subscription_id, at),
	FOREIGN KEY (project_id, subscription_id) REFERENCES sales.subscriptions (project_id, id) ON DELETE CASCADE
);
CALL core.guard('sales.subscription_changes');

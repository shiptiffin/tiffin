-- What people bought on the project's site, and so what is open to them. An
-- order is one checkout. Stripe has the money; what it says is copied here, so
-- that "has this person paid?" is answered without asking it. (sales.payments
-- is analytics' account of the same money, and may be deleted with it.)
CREATE TABLE sales.orders (
	project_id     uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	id             bigint GENERATED ALWAYS AS IDENTITY,
	uid            text NOT NULL,             -- order_..., what Stripe, the app and people are told
	source         text NOT NULL DEFAULT '',  -- the Stripe account it was sold through; '' for access given by hand
	live           boolean NOT NULL,          -- false: Stripe's test mode
	-- What was bought, as it was offered then.
	offer          text NOT NULL,
	name           text NOT NULL DEFAULT '',
	gives          text[] NOT NULL,
	price          text NOT NULL DEFAULT '',  -- Stripe's id for it
	every          text NOT NULL DEFAULT '',  -- '' once, else day, week, month, year
	every_count    integer NOT NULL DEFAULT 1, -- every so many of them
	lasts          text NOT NULL DEFAULT '',
	until          timestamptz,               -- the end the app set for this sale
	quantity       bigint NOT NULL DEFAULT 1 CHECK (quantity > 0),
	amount         bigint,                    -- to pay before discounts; NULL: Stripe's price decides
	currency       text NOT NULL DEFAULT '',
	-- Who pays, and who it is for: not always the same.
	email          text NOT NULL DEFAULT '',  -- of the payer, lower case
	subject        text NOT NULL DEFAULT '',  -- user:<id>, firm:12, ...; '' for the payer, who has no account
	ref            text NOT NULL DEFAULT '',  -- the app's own id for it
	host           text NOT NULL DEFAULT '',
	back           text NOT NULL DEFAULT '/',
	-- Stripe's ids.
	session        text NOT NULL DEFAULT '',
	session_url    text NOT NULL DEFAULT '',
	session_ends   timestamptz,
	terms          text NOT NULL DEFAULT '',  -- a hash of what was asked for: the same again gets the same checkout
	intent         text NOT NULL DEFAULT '',
	subscription   text NOT NULL DEFAULT '',
	customer       text NOT NULL DEFAULT '',
	-- How it stands.
	status         text NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'clearing', 'paid', 'expired')), -- clearing: the bank is still busy
	created_at     timestamptz NOT NULL DEFAULT now(),
	paid_at        timestamptz,
	total          bigint NOT NULL DEFAULT 0, -- what was paid at first
	refunded       bigint NOT NULL DEFAULT 0,
	dispute        text NOT NULL DEFAULT '' CHECK (dispute IN ('', 'open', 'won', 'lost')),
	closes_at      timestamptz,               -- NULL: no end, or a subscription's own
	ended_at       timestamptz,               -- closed by hand
	sub_status     text NOT NULL DEFAULT '',  -- the subscription's: trialing, active, past_due, canceled, ...
	paid_until     timestamptz,               -- the end of its period
	cancels_at     timestamptz,               -- told to end then
	told_open      boolean NOT NULL DEFAULT false, -- what it gives was open when it last changed, and so what the app was told
	version        integer NOT NULL DEFAULT 0, -- goes up with every notice
	next_check     timestamptz,               -- when to ask Stripe again; NULL: never
	checks         integer NOT NULL DEFAULT 0,
	PRIMARY KEY (project_id, id),
	UNIQUE (uid)
);
CREATE INDEX orders_subject ON sales.orders (project_id, subject) WHERE subject <> '';
CREATE INDEX orders_email ON sales.orders (project_id, email) WHERE email <> '';
CREATE UNIQUE INDEX orders_session ON sales.orders (project_id, session) WHERE session <> '';
CREATE INDEX orders_intent ON sales.orders (project_id, intent) WHERE intent <> '';
CREATE INDEX orders_subscription ON sales.orders (project_id, subscription) WHERE subscription <> '';
CREATE INDEX orders_check ON sales.orders (next_check) WHERE next_check IS NOT NULL;
CREATE INDEX orders_new ON sales.orders (project_id, id DESC) WHERE status = 'paid';
CALL core.guard('sales.orders');

-- What lets a browser without an account in. hash is of a secret only the
-- browser (its cookie) or the buyer's mailbox (a link) has.
CREATE TABLE sales.browsers (
	project_id uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	hash       bytea NOT NULL,
	order_id   bigint NOT NULL,
	PRIMARY KEY (project_id, hash, order_id),
	FOREIGN KEY (project_id, order_id) REFERENCES sales.orders (project_id, id) ON DELETE CASCADE
);
CREATE INDEX browsers_order ON sales.browsers (project_id, order_id);
CALL core.guard('sales.browsers');

-- A link opens every purchase of its address, once.
CREATE TABLE sales.links (
	project_id uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	hash       bytea NOT NULL,
	email      text NOT NULL,
	ends_at    timestamptz NOT NULL,
	PRIMARY KEY (project_id, hash)
);
CALL core.guard('sales.links');

-- What has to be sent because of an order, written with the change that made
-- it, so that neither can be lost without the other.
CREATE TABLE sales.notices (
	project_id uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	id         bigint GENERATED ALWAYS AS IDENTITY,
	order_id   bigint NOT NULL,
	kind       text NOT NULL CHECK (kind IN ('email', 'app')), -- to the buyer, or to the site's notify path
	event      text NOT NULL CHECK (event IN ('paid', 'changed', 'ended')),
	body       jsonb NOT NULL DEFAULT '{}',
	created_at timestamptz NOT NULL DEFAULT now(),
	next_try   timestamptz NOT NULL DEFAULT now(),
	tries      integer NOT NULL DEFAULT 0,
	error      text NOT NULL DEFAULT '',
	sent_at    timestamptz,
	PRIMARY KEY (project_id, id),
	FOREIGN KEY (project_id, order_id) REFERENCES sales.orders (project_id, id) ON DELETE CASCADE
);
CREATE INDEX notices_order ON sales.notices (project_id, order_id);
CREATE INDEX notices_due ON sales.notices (next_try) WHERE sent_at IS NULL;
CALL core.guard('sales.notices');

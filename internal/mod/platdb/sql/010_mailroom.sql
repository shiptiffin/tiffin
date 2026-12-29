-- The people who gave a project's site their address, what they agreed to,
-- and the emails that go to them because of it. (Mail a person must get, such
-- as sign-in links and receipts, is email's and not here.)
CREATE SCHEMA mail;

CREATE TABLE mail.people (
	project_id uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	id         bigint GENERATED ALWAYS AS IDENTITY,
	uid        text NOT NULL,             -- psn_..., in links and for the app
	email      text NOT NULL,             -- lower case
	name       text NOT NULL DEFAULT '',
	facts      jsonb NOT NULL DEFAULT '{}', -- what the forms asked, confirmed; dates as 2027-01-20
	created_at timestamptz NOT NULL,
	stopped_at timestamptz,               -- wants none of it
	asked_at   timestamptz,               -- the last confirmation email, and how many in a row
	asks       integer NOT NULL DEFAULT 0,
	PRIMARY KEY (project_id, id),
	UNIQUE (project_id, email),
	UNIQUE (uid)
);
CREATE INDEX people_new ON mail.people (project_id, id DESC);
CALL core.guard('mail.people');

-- Addresses the owner deleted, as hashes: an old order does not bring the
-- person back.
CREATE TABLE mail.forgotten (
	project_id uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	hash       bytea NOT NULL,            -- sha256 of the address
	PRIMARY KEY (project_id, hash)
);
CALL core.guard('mail.forgotten');

-- A person and a topic: asked for, joined, left.
CREATE TABLE mail.joins (
	project_id uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	person_id  bigint NOT NULL,
	topic      text NOT NULL,
	asked_at   timestamptz,               -- typed in a form, not confirmed yet
	asked      jsonb NOT NULL DEFAULT '{}', -- and with it: name, facts, page, back
	joined_at  timestamptz,
	left_at    timestamptz,
	PRIMARY KEY (project_id, person_id, topic),
	FOREIGN KEY (project_id, person_id) REFERENCES mail.people (project_id, id) ON DELETE CASCADE
);
CREATE INDEX joins_topic ON mail.joins (project_id, topic, joined_at) WHERE joined_at IS NOT NULL AND left_at IS NULL;
CALL core.guard('mail.joins');

-- What happened with a person: also the record of what they agreed to, when,
-- where and in which words.
CREATE TABLE mail.history (
	project_id uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	id         bigint GENERATED ALWAYS AS IDENTITY,
	person_id  bigint NOT NULL,
	at         timestamptz NOT NULL,
	what       text NOT NULL CHECK (what IN ('asked', 'joined', 'changed', 'left', 'stopped', 'back', 'complained')),
	topic      text NOT NULL DEFAULT '',
	how        text NOT NULL DEFAULT '',  -- form, link, app, owner, mail service
	page       text NOT NULL DEFAULT '',
	words      text NOT NULL DEFAULT '',  -- what they were told they would get
	PRIMARY KEY (project_id, id),
	FOREIGN KEY (project_id, person_id) REFERENCES mail.people (project_id, id) ON DELETE CASCADE
);
CREATE INDEX history_person ON mail.history (project_id, person_id, id);
CALL core.guard('mail.history');

-- An email that goes out by itself, since when, and whether it is held.
-- Nothing that happened before since sets it off. The words are in the
-- project's config.
CREATE TABLE mail.emails (
	project_id uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	name       text NOT NULL,
	since      timestamptz NOT NULL,
	starts     text NOT NULL DEFAULT '',  -- what sets it off: another start is another email
	PRIMARY KEY (project_id, name)
);
CALL core.guard('mail.emails');

CREATE TABLE mail.pauses (
	project_id uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	name       text NOT NULL,             -- an email's; '' for all of the project's
	at         timestamptz NOT NULL,
	why        text NOT NULL DEFAULT '',  -- '' the owner's wish
	PRIMARY KEY (project_id, name)
);
CALL core.guard('mail.pauses');

CREATE TABLE mail.announcements (
	project_id uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	id         bigint GENERATED ALWAYS AS IDENTITY,
	uid        text NOT NULL,             -- ann_...
	topic      text NOT NULL DEFAULT '',
	subject    text NOT NULL DEFAULT '',
	preview    text NOT NULL DEFAULT '',
	words      text NOT NULL DEFAULT '',
	state      text NOT NULL DEFAULT 'draft' CHECK (state IN ('draft', 'scheduled', 'sending', 'sent', 'stopped')),
	at         timestamptz,               -- when it goes, or went
	done_at    timestamptz,
	created_at timestamptz NOT NULL,
	changed_at timestamptz NOT NULL,
	by         text NOT NULL DEFAULT '',
	PRIMARY KEY (project_id, id),
	UNIQUE (uid)
);
CREATE INDEX announcements_due ON mail.announcements (at) WHERE state = 'scheduled';
CALL core.guard('mail.announcements');

-- One email to one person: planned, then gone or left out, and why.
-- (person, email, cause) is there once, so nobody gets the same twice.
CREATE TABLE mail.sends (
	project_id uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	id         bigint GENERATED ALWAYS AS IDENTITY,
	uid        text NOT NULL,             -- msg_..., the id email sends it under, which takes one only once
	person_id  bigint NOT NULL,
	email      text NOT NULL,             -- the email's name; '' for an announcement
	cause      text NOT NULL,             -- what set it off: a date, an order, an offer, an announcement, the app's key
	about      jsonb NOT NULL DEFAULT '{}', -- of the cause: offer, order, until, the app's data
	at         timestamptz NOT NULL,      -- when it is due
	moved      integer NOT NULL DEFAULT 0, -- times put off for another email that day
	tries      integer NOT NULL DEFAULT 0,
	error      text NOT NULL DEFAULT '',  -- of the last try to write it
	next_try   timestamptz NOT NULL,
	version    integer NOT NULL DEFAULT 0, -- of what the app asked: only the version that was read goes
	state      text NOT NULL DEFAULT 'planned' CHECK (state IN ('planned', 'handed', 'sent', 'skipped')), -- handed: given to email
	taken      boolean NOT NULL DEFAULT false, -- email said it has it
	why        text NOT NULL DEFAULT '',  -- skipped: in words
	subject    text NOT NULL DEFAULT '',
	done_at    timestamptz,
	created_at timestamptz NOT NULL,
	PRIMARY KEY (project_id, id),
	UNIQUE (uid),
	UNIQUE (project_id, person_id, email, cause),
	FOREIGN KEY (project_id, person_id) REFERENCES mail.people (project_id, id) ON DELETE CASCADE
);
CREATE INDEX sends_due ON mail.sends (project_id, state, next_try) WHERE state IN ('planned', 'handed');
CREATE INDEX sends_gone ON mail.sends (project_id, done_at) WHERE state IN ('handed', 'sent');
CREATE INDEX sends_email ON mail.sends (project_id, email, state, done_at DESC);
CREATE INDEX sends_person ON mail.sends (project_id, person_id, id DESC);
CREATE INDEX sends_cause ON mail.sends (project_id, cause);
CALL core.guard('mail.sends');

-- A word that changes whenever emails go out, kept here and in the box's state
-- database: when the two differ, one of them came back from a backup.
CREATE TABLE mail.mark (
	one  boolean PRIMARY KEY DEFAULT true CHECK (one),
	word text NOT NULL
);

-- For the email about a checkout left unpaid: the buyer ticked that they want
-- a reminder, and Stripe closed the checkout without a payment (which is not
-- the same as expired: that is also a payment that failed).
ALTER TABLE sales.orders ADD COLUMN remind boolean NOT NULL DEFAULT false;
ALTER TABLE sales.orders ADD COLUMN lapsed_at timestamptz;
CREATE INDEX orders_lapsed ON sales.orders (project_id, lapsed_at) WHERE remind AND lapsed_at IS NOT NULL;
CREATE INDEX orders_paid ON sales.orders (project_id, paid_at) WHERE paid_at IS NOT NULL;
CREATE INDEX orders_closes ON sales.orders (project_id, closes_at) WHERE closes_at IS NOT NULL;
CREATE INDEX orders_cancels ON sales.orders (project_id, cancels_at) WHERE cancels_at IS NOT NULL;

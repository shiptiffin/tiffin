-- Who came, and from where. Someone is known here in one of two ways: by the
-- first-visit cookie of a browser (people), or by the account they made in the
-- app (signups). The two are not joined: a visitor's pages are not filed under
-- a customer's name.
CREATE SCHEMA people;

-- Where a visit came from: its first hit's source, campaign tags and page.
-- Kept for as long as something below or a payment gives it the credit, which
-- is longer than the visit itself (so visit_id has no foreign key).
CREATE TABLE people.touches (
	project_id   uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	id           bigint GENERATED ALWAYS AS IDENTITY,
	visit_id     bigint,      -- analytics.visits; NULL for a first visit the cookie remembers
	at           timestamptz, -- NULL when it was not kept (before v0.43)
	source       text NOT NULL DEFAULT '', -- '' is direct
	ref_host     text NOT NULL DEFAULT '',
	utm_source   text NOT NULL DEFAULT '',
	utm_medium   text NOT NULL DEFAULT '',
	utm_campaign text NOT NULL DEFAULT '',
	landing      text NOT NULL DEFAULT '',
	country      text NOT NULL DEFAULT '',
	created_at   timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (project_id, id)
);
CREATE INDEX touches_visit ON people.touches (project_id, visit_id) WHERE visit_id IS NOT NULL;
CALL core.guard('people.touches');

-- A browser the first-visit cookie remembers, by the random code in it.
-- Deleting a row unlinks its visits: that is what "don't remember me" does.
CREATE TABLE people.people (
	project_id uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	id         bigint GENERATED ALWAYS AS IDENTITY,
	cookie     text NOT NULL,
	first_at   timestamptz, -- the first visit, forgotten after 90 days like the cookie
	touch_id   bigint,      -- where that visit came from
	PRIMARY KEY (project_id, id),
	UNIQUE (project_id, cookie),
	FOREIGN KEY (project_id, touch_id) REFERENCES people.touches (project_id, id)
);
CREATE INDEX people_touch ON people.people (project_id, touch_id) WHERE touch_id IS NOT NULL;
CALL core.guard('people.people');

-- An account made in the app, by the app's own user id.
CREATE TABLE people.signups (
	project_id     uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	user_id        text NOT NULL,
	at             timestamptz NOT NULL,
	app            text NOT NULL DEFAULT '',
	matched        text NOT NULL CHECK (matched IN ('visit', 'none')), -- none: no visit was going on
	touch_id       bigint, -- the visit the account was made in
	first_touch_id bigint, -- the same browser's first visit
	PRIMARY KEY (project_id, user_id),
	FOREIGN KEY (project_id, touch_id) REFERENCES people.touches (project_id, id),
	FOREIGN KEY (project_id, first_touch_id) REFERENCES people.touches (project_id, id)
);
CREATE INDEX signups_at ON people.signups (project_id, at);
CREATE INDEX signups_touch ON people.signups (project_id, touch_id) WHERE touch_id IS NOT NULL;
CREATE INDEX signups_first_touch ON people.signups (project_id, first_touch_id) WHERE first_touch_id IS NOT NULL;
CALL core.guard('people.signups');

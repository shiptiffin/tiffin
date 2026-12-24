-- What happened on the sites. A visit is one sitting; events are what it did.
CREATE SCHEMA analytics;

CREATE TABLE analytics.visits (
	project_id uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	id         bigint NOT NULL, -- random, made when the visit begins
	app        text NOT NULL,
	started_at timestamptz NOT NULL,
	person_id  bigint, -- the browser it was made with, when the cookie remembers it
	country    text NOT NULL DEFAULT '',
	browser    text NOT NULL DEFAULT '',
	os         text NOT NULL DEFAULT '',
	device     text NOT NULL DEFAULT '',
	PRIMARY KEY (project_id, id),
	FOREIGN KEY (project_id, person_id) REFERENCES people.people (project_id, id) ON DELETE SET NULL (person_id)
);
CREATE INDEX visits_started ON analytics.visits (project_id, started_at);
CREATE INDEX visits_person ON analytics.visits (project_id, person_id) WHERE person_id IS NOT NULL;
CALL core.guard('analytics.visits');

-- pageview: a page was loaded. event: the site or its server said something
-- happened. auto: seen by the platform's own script (clicks, forms, errors).
CREATE TABLE analytics.events (
	project_id   uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	id           bigint NOT NULL, -- made by the platform, rising: writing a batch twice changes nothing
	visit_id     bigint NOT NULL,
	at           timestamptz NOT NULL,
	kind         text NOT NULL CHECK (kind IN ('pageview', 'event', 'auto')),
	name         text NOT NULL,
	host         text NOT NULL DEFAULT '',
	path         text NOT NULL DEFAULT '',
	source       text NOT NULL DEFAULT '', -- where this page view was linked from
	ref_host     text NOT NULL DEFAULT '',
	utm_source   text NOT NULL DEFAULT '',
	utm_medium   text NOT NULL DEFAULT '',
	utm_campaign text NOT NULL DEFAULT '',
	visitor      bigint NOT NULL, -- a hash whose salt is thrown away: the same person for one UTC day
	props        jsonb CHECK (jsonb_typeof(props) = 'object'),
	sent_by      text NOT NULL DEFAULT '', -- edge, script or server
	PRIMARY KEY (project_id, id),
	FOREIGN KEY (project_id, visit_id) REFERENCES analytics.visits (project_id, id) ON DELETE CASCADE
);
CREATE INDEX events_at ON analytics.events (project_id, at);
CREATE INDEX events_visit ON analytics.events (project_id, visit_id, at);
CREATE INDEX events_recent ON analytics.events (at); -- the last hour of every project, at start
CALL core.guard('analytics.events');

-- Each app's totals per UTC day, worked out from events again when a day gets more.
CREATE TABLE analytics.daily (
	project_id  uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	app         text NOT NULL,
	day         date NOT NULL,
	visitors    bigint NOT NULL,
	pageviews   bigint NOT NULL,
	visits      bigint NOT NULL,
	bounces     bigint NOT NULL,
	duration_ms bigint NOT NULL,
	events      bigint NOT NULL,
	updated_at  timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (project_id, app, day)
);
CALL core.guard('analytics.daily');

-- Page speed as visitors' browsers measured it: how many samples of a metric
-- fell in each bucket (5% wide). Single samples are not kept.
CREATE TABLE analytics.vitals (
	project_id uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	app        text NOT NULL,
	day        date NOT NULL,
	path       text NOT NULL,
	metric     text NOT NULL,
	bucket     integer NOT NULL,
	samples    bigint NOT NULL,
	PRIMARY KEY (project_id, app, day, path, metric, bucket)
);
CALL core.guard('analytics.vitals');

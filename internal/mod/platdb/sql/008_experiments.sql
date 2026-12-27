-- Two or more versions of something shown side by side, to see which one does
-- better. An experiment is the question ("does showing the price help?"). Each
-- try at it is a round with its own versions, dates and verdict: a verdict
-- holds for the site and the visitors of its day, so a later round never
-- changes an earlier one.
CREATE SCHEMA experiments;

CREATE TABLE experiments.experiments (
	project_id uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	id         bigint GENERATED ALWAYS AS IDENTITY,
	key        text NOT NULL, -- what the app's code calls it
	question   text NOT NULL,
	created_at timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (project_id, id),
	UNIQUE (project_id, key)
);
CALL core.guard('experiments.experiments');

-- A measure (goal, guard, steps) is page:/path, an event's name,
-- outcome:signed_up or outcome:bought.
CREATE TABLE experiments.rounds (
	project_id    uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	id            bigint GENERATED ALWAYS AS IDENTITY,
	experiment_id bigint NOT NULL,
	number        integer NOT NULL,
	state         text NOT NULL DEFAULT 'draft' CHECK (state IN ('draft', 'running', 'decided', 'closed')), -- closed: the losing code is gone
	change        text NOT NULL DEFAULT '',    -- what is different this time, and why
	pages         text[] NOT NULL DEFAULT '{}', -- where it is seen; none: every page
	goal          text NOT NULL,
	guard         text NOT NULL DEFAULT '',    -- what must not drop
	steps         text[] NOT NULL DEFAULT '{}', -- between the page and the goal
	lift          double precision NOT NULL CHECK (lift > 0), -- the smallest change worth finding: 0.5 is half as many again
	seed          bytea NOT NULL,              -- with a visitor's address or cookie it makes their version
	created_at    timestamptz NOT NULL DEFAULT now(),
	-- What was expected when it started.
	base_rate     double precision,            -- how many visitors reached the goal before it
	per_day       double precision,            -- visitors a day on its pages
	needed        integer,                     -- visitors each version needs
	started_at    timestamptz,
	ends_at       timestamptz,                 -- decided by then, whatever came
	-- The verdict, written once.
	decided_at    timestamptz,
	counted_to    timestamptz,                 -- visitors after this are not in it
	verdict       text CHECK (verdict IN ('won', 'lost', 'none', 'broken', 'stopped')), -- none: no real difference
	winner        text NOT NULL DEFAULT '',    -- the version everyone gets from then on
	why           text NOT NULL DEFAULT '',
	lesson        text NOT NULL DEFAULT '',
	closed_at     timestamptz,
	PRIMARY KEY (project_id, id),
	UNIQUE (project_id, experiment_id, number),
	CHECK ((state IN ('decided', 'closed')) = (verdict IS NOT NULL)),
	FOREIGN KEY (project_id, experiment_id) REFERENCES experiments.experiments (project_id, id) ON DELETE CASCADE
);
-- One round of an experiment at a time.
CREATE UNIQUE INDEX rounds_open ON experiments.rounds (project_id, experiment_id) WHERE state <> 'closed';
CALL core.guard('experiments.rounds');

-- The first version is how the site is today; the others are tried against it.
CREATE TABLE experiments.versions (
	project_id uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	round_id   bigint NOT NULL,
	key        text NOT NULL, -- a, b, c: what the app's code is told
	place      integer NOT NULL,
	name       text NOT NULL,
	PRIMARY KEY (project_id, round_id, key),
	FOREIGN KEY (project_id, round_id) REFERENCES experiments.rounds (project_id, id) ON DELETE CASCADE
);
CALL core.guard('experiments.versions');

-- Which version a visit was given. Deleted with the visit; what it added up to
-- is in results.
CREATE TABLE experiments.assignments (
	project_id uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	round_id   bigint NOT NULL,
	visit_id   bigint NOT NULL,
	version    text NOT NULL,
	PRIMARY KEY (project_id, round_id, visit_id, version),
	FOREIGN KEY (project_id, round_id, version) REFERENCES experiments.versions (project_id, round_id, key) ON DELETE CASCADE,
	FOREIGN KEY (project_id, visit_id) REFERENCES analytics.visits (project_id, id) ON DELETE CASCADE
);
CREATE INDEX assignments_visit ON experiments.assignments (project_id, visit_id);
CALL core.guard('experiments.assignments');

-- What a verdict was reached on: of a version's visitors, how many reached each measure.
CREATE TABLE experiments.results (
	project_id uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	round_id   bigint NOT NULL,
	version    text NOT NULL,
	place      integer NOT NULL, -- 0 goal, 1 guard, 2 and on the steps
	measure    text NOT NULL,
	visitors   integer NOT NULL,
	reached    integer NOT NULL,
	PRIMARY KEY (project_id, round_id, version, place),
	FOREIGN KEY (project_id, round_id, version) REFERENCES experiments.versions (project_id, round_id, key) ON DELETE CASCADE
);
CALL core.guard('experiments.results');

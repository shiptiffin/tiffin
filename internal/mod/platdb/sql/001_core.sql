-- What every other schema builds on: the projects their rows belong to, and
-- the rule that keeps one project's rows out of another's answers.
CREATE SCHEMA core;

-- The project the current transaction works for (DB.In sets it).
CREATE FUNCTION core.project() RETURNS uuid LANGUAGE sql STABLE PARALLEL SAFE
	RETURN nullif(current_setting('tiffin.project', true), '')::uuid;
-- Whether it works for the whole box instead (DB.Every sets it).
CREATE FUNCTION core.every_project() RETURNS boolean LANGUAGE sql STABLE PARALLEL SAFE
	RETURN coalesce(current_setting('tiffin.every', true), '') = 'on';

-- guard turns the rule on for a table with a project_id. FORCE: it holds for
-- the owner of the table too, which is who the platform connects as.
CREATE PROCEDURE core.guard(tbl regclass, col name DEFAULT 'project_id') LANGUAGE plpgsql AS $$
BEGIN
	EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY', tbl);
	EXECUTE format('ALTER TABLE %s FORCE ROW LEVEL SECURITY', tbl);
	EXECUTE format('CREATE POLICY one_project ON %s USING (%I = (SELECT core.project()) OR (SELECT core.every_project()))', tbl, col);
END $$;

-- The projects with data here. The list itself is the platform state's; id is
-- its projects.uid. Deleting a row deletes everything the project has here.
CREATE TABLE core.projects (
	id         uuid PRIMARY KEY,
	name       text NOT NULL,
	created_at timestamptz NOT NULL DEFAULT now()
);
CALL core.guard('core.projects', 'id');

-- Every time a version of an app went live, by a deploy or by going back. It
-- was live until the app's next row.
CREATE TABLE core.releases (
	id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	project_id uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	app        text NOT NULL,
	deploy     text NOT NULL,
	version    integer NOT NULL,
	kind       text NOT NULL CHECK (kind IN ('deploy', 'rollback')),
	commit_id  text NOT NULL DEFAULT '',
	message    text NOT NULL DEFAULT '',
	live_at    timestamptz NOT NULL,
	UNIQUE (project_id, app, live_at)
);
CALL core.guard('core.releases');

-- Data that came from the SQLite files before v0.43: when, and how many rows.
CREATE TABLE core.moves (
	name     text PRIMARY KEY,
	moved_at timestamptz NOT NULL DEFAULT now(),
	rows     jsonb NOT NULL
);

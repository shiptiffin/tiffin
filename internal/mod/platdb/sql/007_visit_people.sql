-- Two people can share a visit: one browser with a private window beside the
-- usual one, or two people behind the same address. So who was there is a
-- table of its own, not one column of the visit.
DROP INDEX analytics.visits_person;
ALTER TABLE analytics.visits DROP COLUMN person_id;

CREATE TABLE analytics.visit_people (
	project_id uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	visit_id   bigint NOT NULL,
	person_id  bigint NOT NULL, -- the browser, by the cookie that remembers it
	first_at   timestamptz NOT NULL, -- when this person was first seen in the visit
	PRIMARY KEY (project_id, visit_id, person_id),
	FOREIGN KEY (project_id, visit_id) REFERENCES analytics.visits (project_id, id) ON DELETE CASCADE,
	FOREIGN KEY (project_id, person_id) REFERENCES people.people (project_id, id) ON DELETE CASCADE
);
CREATE INDEX visit_people_person ON analytics.visit_people (project_id, person_id);
CALL core.guard('analytics.visit_people');

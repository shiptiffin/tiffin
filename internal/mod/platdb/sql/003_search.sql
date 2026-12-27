-- How each address does in search: Google's daily numbers and what crawlers read.
CREATE SCHEMA search;

-- An address and the project it belongs to now. It can move to another
-- project; its history goes with it (ON UPDATE CASCADE).
CREATE TABLE search.sites (
	id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	project_id uuid NOT NULL REFERENCES core.projects ON DELETE CASCADE,
	host       text NOT NULL UNIQUE,
	UNIQUE (project_id, id)
);
CALL core.guard('search.sites');

-- position_sum is position × impressions, so a range's average position is
-- sum(position_sum) / sum(impressions).
CREATE TABLE search.days (
	project_id   uuid NOT NULL,
	site_id      bigint NOT NULL,
	day          date NOT NULL,
	clicks       integer NOT NULL,
	impressions  integer NOT NULL,
	position_sum double precision NOT NULL,
	PRIMARY KEY (site_id, day),
	FOREIGN KEY (project_id, site_id) REFERENCES search.sites (project_id, id) ON UPDATE CASCADE ON DELETE CASCADE
);
CALL core.guard('search.days');

CREATE TABLE search.queries (
	project_id   uuid NOT NULL,
	site_id      bigint NOT NULL,
	day          date NOT NULL,
	query        text NOT NULL,
	clicks       integer NOT NULL,
	impressions  integer NOT NULL,
	position_sum double precision NOT NULL,
	PRIMARY KEY (site_id, day, query),
	FOREIGN KEY (project_id, site_id) REFERENCES search.sites (project_id, id) ON UPDATE CASCADE ON DELETE CASCADE
);
CALL core.guard('search.queries');

CREATE TABLE search.pages (
	project_id   uuid NOT NULL,
	site_id      bigint NOT NULL,
	day          date NOT NULL,
	page         text NOT NULL,
	clicks       integer NOT NULL,
	impressions  integer NOT NULL,
	position_sum double precision NOT NULL,
	PRIMARY KEY (site_id, day, page),
	FOREIGN KEY (project_id, site_id) REFERENCES search.sites (project_id, id) ON UPDATE CASCADE ON DELETE CASCADE
);
CALL core.guard('search.pages');

-- bot is the crawler's name; "~fake" counts claims from outside its addresses.
CREATE TABLE search.crawls (
	project_id uuid NOT NULL,
	site_id    bigint NOT NULL,
	day        date NOT NULL,
	bot        text NOT NULL,
	hits       integer NOT NULL,
	errors     integer NOT NULL,
	PRIMARY KEY (site_id, day, bot),
	FOREIGN KEY (project_id, site_id) REFERENCES search.sites (project_id, id) ON UPDATE CASCADE ON DELETE CASCADE
);
CALL core.guard('search.crawls');

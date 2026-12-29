// The Mailroom's People address, kept out of the page's own chunk so the
// router can read it without loading the page.

export const PEOPLE = ["joined", "bought", "left"] as const;
export type PeopleShow = (typeof PEOPLE)[number];

export type PeopleSearch = {
  q?: string;
  show?: PeopleShow;
  topic?: string;
  /** On the box's own Mailroom: one project's people. */
  project?: string;
  /** The open person, and on the box's own Mailroom whose. */
  person?: string;
  of?: string;
};

const str = (v: unknown) => (typeof v === "string" && v !== "" ? v : typeof v === "number" ? String(v) : undefined);

export const peopleSearch = (s: Record<string, unknown>): PeopleSearch => ({
  q: str(s.q),
  show: PEOPLE.find((x) => x === s.show),
  topic: str(s.topic),
  project: str(s.project),
  person: str(s.person),
  of: str(s.of),
});

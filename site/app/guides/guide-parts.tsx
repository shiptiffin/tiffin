// Server-rendered navigation, article metadata and reading components for /guides.
import Link from "next/link";
import type { ReactNode } from "react";
import { GUIDES } from "@/lib/guides";
import { jsonLd } from "@/lib/meta";
import "./guides.css";

const SITE = "https://shiptiffin.com";

/** A file, shown as it is. `title` is the file's name. */
export function Code({ title, children }: { title: string; children: string }) {
  return (
    <div className="code guide-code" role="group" aria-label={title}>
      <div className="code-bar">
        <span>{title}</span>
      </div>
      <pre>{children}</pre>
    </div>
  );
}

/** One step of a guide: an H2 with an anchor, then its body. */
export function Step({ id, title, children }: { id: string; title: string; children: ReactNode }) {
  return (
    <section id={id} className="guide-step" aria-labelledby={`${id}-title`}>
      <h2 id={`${id}-title`}>
        <a href={`#${id}`}>{title}</a>
      </h2>
      {children}
    </section>
  );
}

/** "On this page": the steps, as links. */
export function Toc({ items }: { items: [id: string, label: string][] }) {
  return (
    <nav className="guide-toc" aria-label="On this page">
      <p className="guide-toc-title">On this page</p>
      <ol>
        {items.map(([id, label]) => (
          <li key={id}>
            <a href={`#${id}`}>{label}</a>
          </li>
        ))}
      </ol>
    </nav>
  );
}

/** The other guides, at the foot of a guide. */
export function MoreGuides({ current }: { current: string }) {
  const others = GUIDES.filter((g) => g.slug !== current);
  if (others.length === 0) return null;
  return (
    <aside className="guide-more" aria-label="More guides">
      <p className="guide-toc-title">More guides</p>
      <ul>
        {others.map((g) => (
          <li key={g.slug}>
            <Link href={`/guides/${g.slug}`}>{g.title}</Link>
          </li>
        ))}
      </ul>
    </aside>
  );
}

/** TechArticle data for a guide (the BreadcrumbList comes from PageHead's crumbs). */
export function GuideLd({ guide }: { guide: (typeof GUIDES)[number] }) {
  const ld = {
    "@context": "https://schema.org",
    "@type": "TechArticle",
    headline: guide.title,
    description: guide.description,
    url: `${SITE}/guides/${guide.slug}`,
    dateModified: guide.updated,
    isPartOf: { "@type": "WebSite", name: "ShipTiffin", url: SITE },
    publisher: { "@type": "Organization", name: "ShipTiffin", url: SITE },
  };
  return <script type="application/ld+json" dangerouslySetInnerHTML={{ __html: jsonLd(ld) }} />;
}

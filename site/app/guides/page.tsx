import Link from "next/link";
import { longDate } from "@/lib/docs";
import { GUIDES, guidesUpdated } from "@/lib/guides";
import { pageMeta } from "@/lib/meta";
import { CtaBand, PageHead } from "../kit";
import "./guides.css";

export const dynamic = "force-static";

export const metadata = pageMeta({
  title: "Guides to running apps on your own server",
  description:
    "Deploy Next.js, Django, FastAPI, Flask, Astro, Nuxt or TanStack Start to your own VPS at any provider, size the server from measurements, or move off Vercel.",
  path: "/guides",
});

export default function Guides() {
  return (
    <>
      <PageHead kicker="Guides" title="Guides" crumbs={[["Guides", "/guides"]]} updated={guidesUpdated}>
        <p>
          Deploy your framework to a server at the provider you choose, size that server from measurements, or move an app
          over from Vercel. For every option and limit, see the{" "}
          <Link href="/docs">docs</Link>.
        </p>
      </PageHead>

      <div className="band">
        <div className="wrap">
          <ul className="guide-list">
            {GUIDES.map((g) => (
              <li key={g.slug}>
                <h2>
                  <Link href={`/guides/${g.slug}`}>{g.title}</Link>
                </h2>
                <p>{g.description}</p>
                <p className="guide-list-meta">
                  Updated <time dateTime={g.updated}>{longDate(g.updated)}</time>
                </p>
              </li>
            ))}
          </ul>
        </div>
      </div>

      <CtaBand title="Start with one box">
        $19 a month per box, plus your server at your provider&rsquo;s price. Or run it yourself, free.
      </CtaBand>
    </>
  );
}

import Link from "next/link";

export const DASHBOARD = "https://dashboard.shiptiffin.com";
export const EMAIL = "hello@shiptiffin.com";

/**
 * The mark: a stacked steel tin with a carry handle and a face on the middle
 * tier, on a 32-unit grid. Colours come from --mark-* tokens, so it follows
 * the theme. Same drawing as the dashboard's.
 */
export function Mark({ className = "mark" }: { className?: string }) {
  return (
    <svg viewBox="0 0 32 32" className={className} aria-hidden="true">
      <g fill="none" stroke="var(--mark-line)" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round">
        <path d="M11.5 9V6.5a3 3 0 0 1 3-3h3a3 3 0 0 1 3 3V9" stroke="var(--mark-handle)" />
        <circle cx="4.6" cy="20.5" r="1.9" fill="var(--mark-hand)" />
        <circle cx="27.4" cy="20.5" r="1.9" fill="var(--mark-hand)" />
        <path d="M7 12q0-3.2 9-3.2t9 3.2v13q0 3.5-9 3.5t-9-3.5z" fill="var(--mark-body)" />
        <path d="M7 12.6q9 2.6 18 0M7 17.4q9 2.6 18 0M7 24.2q9 2.6 18 0" />
        <circle cx="12.6" cy="21" r="1.15" fill="var(--mark-line)" stroke="none" />
        <circle cx="19.4" cy="21" r="1.15" fill="var(--mark-line)" stroke="none" />
        <path d="M14.9 22q1.1 1 2.2 0" strokeWidth="1.3" />
      </g>
    </svg>
  );
}

/** GitHub's mark (the octocat silhouette), in the nav's link colour. */
function GitHubMark() {
  return (
    <svg viewBox="0 0 16 16" width="20" height="20" aria-hidden="true" fill="currentColor">
      <path d="M8 0c4.42 0 8 3.58 8 8a8.013 8.013 0 0 1-5.45 7.59c-.4.08-.55-.17-.55-.38 0-.27.01-1.13.01-2.2 0-.75-.25-1.23-.54-1.48 1.78-.2 3.65-.88 3.65-3.95 0-.88-.31-1.59-.82-2.15.08-.2.36-1.02-.08-2.12 0 0-.67-.22-2.2.82-.64-.18-1.32-.27-2-.27-.68 0-1.36.09-2 .27-1.53-1.03-2.2-.82-2.2-.82-.44 1.1-.16 1.92-.08 2.12-.51.56-.82 1.28-.82 2.15 0 3.06 1.86 3.75 3.64 3.95-.23.2-.44.55-.51 1.07-.46.21-1.61.55-2.33-.66-.15-.24-.6-.83-1.23-.82-.67.01-.27.38.01.53.34.19.73.9.82 1.13.16.45.68 1.31 2.69.94 0 .67.01 1.3.01 1.49 0 .21-.15.45-.55.38A7.995 7.995 0 0 1 0 8c0-4.42 3.58-8 8-8Z" />
    </svg>
  );
}

const mainLinks = [
  ["Pricing", "/pricing"],
  ["Guides", "/guides"],
  ["Docs", "/docs"],
  ["Compare", "/compare"],
  ["Agents", "/agents"],
] as const;

export function Header() {
  return (
    <header className="site-header">
      <div className="wrap header-row">
        <Link href="/" className="wordmark" aria-label="ShipTiffin, home">
          <Mark />
          <span>ShipTiffin</span>
        </Link>
        <nav className="header-nav" aria-label="Main">
          {mainLinks.map(([label, href]) => (
            <Link key={href} href={href} className="nav-link desktop-nav-link">{label}</Link>
          ))}
          <a
            href="https://github.com/shiptiffin/tiffin"
            className="nav-link nav-icon desktop-nav-link"
            aria-label="ShipTiffin on GitHub"
            title="ShipTiffin on GitHub"
          >
            <GitHubMark />
          </a>
          <a href="/account" className="nav-link desktop-nav-link">
            Sign in
          </a>
          <button type="button" popoverTarget="site-menu" className="nav-link menu-trigger">Menu</button>
          <div id="site-menu" className="mobile-menu" popover="auto">
            {mainLinks.map(([label, href]) => (
              <a key={href} className="nav-link" href={href}>{label}</a>
            ))}
            <a href="https://github.com/shiptiffin/tiffin" className="nav-link">GitHub</a>
            <a href="/account" className="nav-link">Sign in</a>
          </div>
          <Link href="/start" className="btn btn-primary btn-sm">
            Get started
          </Link>
        </nav>
      </div>
    </header>
  );
}

const FOOTER: [string, [string, string][]][] = [
  [
    "Product",
    [
      ["Pricing", "/pricing"],
      ["Ask a question", "/#ask"],
      ["Compare", "/compare"],
      ["For coding agents", "/agents"],
      ["Security", "/security"],
      ["Open source", "/open-source"],
    ],
  ],
  [
    "Learn",
    [
      ["Docs", "/docs"],
      ["Quickstart", "/docs/quickstart"],
      ["Guides", "/guides"],
      ["What works today", "/docs/limits"],
      ["llms.txt", "/llms.txt"],
    ],
  ],
  [
    "Company",
    [
      ["Terms of service", "/terms"],
      ["Report abuse", "/abuse"],
      ["GitHub", "https://github.com/shiptiffin/tiffin"],
      ["Sign in", "/account"],
    ],
  ],
];

export function Footer() {
  return (
    <footer className="site-footer">
      <div className="wrap footer-grid">
        <div className="footer-brand">
          <Link href="/" className="wordmark" aria-label="ShipTiffin, home">
            <Mark />
            <span>ShipTiffin</span>
          </Link>
          <p className="footer-about">
            All your apps on one server you own, at any provider, with everything they need already on it.
          </p>
          <p className="footer-legal">
            © 2026 ShipTiffin · <a href={`mailto:${EMAIL}`}>{EMAIL}</a> ·{" "}
            <Link href="/privacy" className="footer-privacy">
              Privacy policy
            </Link>
          </p>
        </div>
        {FOOTER.map(([title, links]) => (
          <nav key={title} className="footer-col" aria-label={title}>
            <p className="footer-title">{title}</p>
            <ul>
              {links.map(([label, href]) => (
                <li key={href}>
                  {href.startsWith("/") && !href.endsWith(".txt") && href !== "/account" ? (
                    <Link href={href}>{label}</Link>
                  ) : (
                    <a href={href}>{label}</a>
                  )}
                </li>
              ))}
            </ul>
          </nav>
        ))}
      </div>
    </footer>
  );
}

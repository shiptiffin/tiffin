import { Link } from "@tanstack/react-router";
import { ChevronRight } from "lucide-react";
import type { ReactNode } from "react";
import { cn } from "@/lib/cn";
import { ProjectIcon } from "@/components/project-icon";

/**
 * One frame for every page, so nothing jumps sideways between pages: every
 * page starts at the same left edge (48 px from the sidebar on a desktop,
 * 16 px on a phone). Width only limits how far right a page reaches:
 *   default  52 rem   reading pages, forms, settings
 *   wide     72 rem   lists and tables
 *   full     the whole frame (the Box, logs)
 */
export function Page({ children, className, wide, full }: { children: ReactNode; className?: string; wide?: boolean; full?: boolean }) {
  return (
    <div className="w-full max-w-[84rem] px-4 pt-8 pb-24 sm:px-8 sm:pt-10 lg:px-12">
      <div className={cn("w-full", full ? "" : wide ? "max-w-[72rem]" : "max-w-[52rem]", className)}>{children}</div>
    </div>
  );
}

/** "shop › Storage": where a page sits. The last part is the page itself, so it isn't repeated. */
export function Crumbs({ items }: { items: Array<{ label: ReactNode; to?: string; params?: Record<string, string>; mono?: boolean }> }) {
  return (
    <nav aria-label="Breadcrumb" className="flex min-w-0 items-center gap-1.5 text-[0.8125rem] text-ink-3">
      {items.map((c, i) => (
        <span key={i} className="flex min-w-0 items-center gap-1.5">
          {i > 0 && (
            <ChevronRight aria-hidden className="size-3.5 shrink-0 text-ink-4" strokeWidth={2.25} />
          )}
          {c.to ? (
            <Link to={c.to as "/"} params={c.params as never} className="truncate transition-colors hover:text-ink">
              {c.to === "/projects/$project" && typeof c.label === "string" && c.params?.project ? <ProjectLabel project={c.params.project} /> : c.label}
            </Link>
          ) : (
            <span className="truncate">{c.label}</span>
          )}
        </span>
      ))}
    </nav>
  );
}

/** A project in the breadcrumb wears its enamel, as in the sidebar. */
function ProjectLabel({ project }: { project: string }) {
  return (
    <span className="inline-flex items-center gap-1.5">
      <ProjectIcon project={project} size={16} />
      {project}
    </span>
  );
}

/**
 * How many things a list page holds, muted beside its title ("Projects 44").
 * Only pages whose body is a list of things you own get one; the sidebar never
 * shows totals (its right-hand slot is for what needs a look).
 */
export function TitleCount({ n }: { n?: number }) {
  // The space keeps the heading's name "Projects 44" for screen readers and find, not "Projects44".
  return n === undefined ? null : (
    <>
      {" "}
      <span className="ml-1 font-[400] text-ink-3 tnum">{n.toLocaleString()}</span>
    </>
  );
}

/** Crumbs or a small line above, the title (a noun, in Instrument Sans), one line of why, actions on the right. */
export function PageHeader({
  eyebrow,
  title,
  count,
  lede,
  actions,
  children,
}: {
  eyebrow?: ReactNode;
  title: ReactNode;
  /** A list page's total, muted beside the title. */
  count?: number;
  lede?: ReactNode;
  actions?: ReactNode;
  children?: ReactNode;
}) {
  return (
    <header>
      <div className="flex flex-col gap-4 sm:flex-row sm:items-end sm:justify-between">
        <div className="min-w-0">
          {eyebrow && <div className="mb-2 text-[0.8125rem] text-ink-3">{eyebrow}</div>}
          <h1 className="title text-ink">
            {title}
            <TitleCount n={count} />
          </h1>
          {lede && <p className="mt-1.5 max-w-[40rem] text-[0.9375rem] leading-[1.375rem] text-ink-2">{lede}</p>}
        </div>
        {actions && <div className="flex shrink-0 flex-wrap gap-2 self-start sm:self-auto">{actions}</div>}
      </div>
      {children}
    </header>
  );
}

/** Link tabs under a page header. */
export function Tabs({ items, label = "Sections" }: { label?: string; items: Array<{ to: string; params?: Record<string, string>; /** What of the address to keep (none by default). */ search?: (prev: Record<string, unknown>) => Record<string, unknown>; label: string; exact?: boolean; count?: number }> }) {
  return (
    <nav className="mt-7 -mb-px flex gap-1 overflow-x-auto border-b border-rule [scrollbar-width:none]" aria-label={label}>
      {items.map((t) => (
        <Link
          key={t.to}
          to={t.to as "/"}
          params={t.params as never}
          search={t.search as never}
          activeOptions={{ exact: !!t.exact, includeSearch: false }}
          className="relative flex h-10 shrink-0 items-center gap-2 px-3 text-[0.875rem] text-ink-3 transition-colors first:pl-0 first:after:left-0 hover:text-ink data-[status=active]:font-[550] data-[status=active]:text-ink after:absolute after:inset-x-2 after:-bottom-px after:h-[2px] after:rounded-full after:bg-transparent data-[status=active]:after:bg-ink"
        >
          {t.label}
          {t.count !== undefined && <span className="text-xs text-ink-3 tnum">{t.count}</span>}
        </Link>
      ))}
    </nav>
  );
}

/** Nothing here yet: a dashed outline (like "room left" in the Box), a sentence, and what to do. */
export function Empty({ icon, title, children, className }: { icon?: ReactNode; title: ReactNode; children?: ReactNode; className?: string }) {
  return (
    <div className={cn("rounded-[10px] border border-dashed border-rule-3 px-6 py-9 text-center", className)}>
      {icon && <div className="mx-auto mb-3 grid size-8 place-items-center text-ink-3 [&_svg]:size-5">{icon}</div>}
      <p className="text-md text-ink">{title}</p>
      {children && <div className="mx-auto mt-1.5 max-w-[30rem] text-base text-ink-3">{children}</div>}
    </div>
  );
}

/** One numbered step of a setup guide, inside an <ol>; a rule joins it to the next. */
export function Step({ n, title, children, last }: { n: number; title: ReactNode; children?: ReactNode; last?: boolean }) {
  return (
    <li className="relative grid grid-cols-[1.5rem_minmax(0,1fr)] gap-x-3.5">
      {!last && <span aria-hidden className="absolute top-7 bottom-0 left-[0.71875rem] w-px bg-rule-2" />}
      <span aria-hidden className="grid size-6 place-items-center rounded-full border border-rule-2 bg-paper-raised text-[0.75rem] font-[550] text-ink-2 tnum">
        {n}
      </span>
      <div className={cn("min-w-0", !last && "pb-7")}>
        <h3 className="pt-0.5 text-[0.875rem] font-[550] text-ink">{title}</h3>
        {children && <div className="mt-1 text-[0.84375rem] text-ink-2">{children}</div>}
      </div>
    </li>
  );
}

/** Content written by apps, visitors or senders: shown as text, labelled as such. */
export function Untrusted({
  children,
  label = "Written by your apps and their visitors. Shown as plain text.",
  className,
}: {
  children: ReactNode;
  label?: string;
  className?: string;
}) {
  return (
    <div className={cn("overflow-hidden [:where(&)]:rounded-[10px] [:where(&)]:border border-rule-2 bg-paper-sunk", className)}>
      <p className="flex items-center gap-2 border-b border-rule px-3 py-1.5 text-xs text-ink-3">
        <span aria-hidden className="shrink-0 font-mono whitespace-nowrap text-ink-3">
          {"{ }"}
        </span>
        {label}
      </p>
      {children}
    </div>
  );
}

export function Skeleton({ className }: { className?: string }) {
  return <div className={cn("animate-pulse [:where(&)]:rounded-[6px] bg-paper-sunk", className)} />;
}

/** For pages whose module only runs on a real box (tiffin serve --box). */
export function NotOnBox({ what }: { what: string }) {
  return (
    <Page>
      <h1 className="title text-ink">{what} live on a running box.</h1>
      <p className="mt-3 max-w-[34rem] text-md text-ink-2">
        This dashboard is talking to a local development server. Start the box with <code className="font-mono text-ink">tiffin serve --box</code> (or{" "}
        <code className="font-mono text-ink">tiffin up</code>) to use them.
      </p>
    </Page>
  );
}

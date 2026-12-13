import type { Recovery } from "@/api/access";
import type { BackupOffsite } from "@/api/modules";

/** No passkey, no SSH key, no emailed link and no Google or GitHub: once this session ends, there's no way back in. */
export function noWayBack(r: Recovery | undefined): boolean {
  return !!r && r.passkeys === 0 && r.sshKeys === 0 && !r.email && r.providers === 0;
}

/** First-run milestones. A private bucket has no passphrase acknowledgement.
 * This records the first copy only. Backups shows age and current health. */
export function firstSteps(r: Recovery | undefined, live: boolean, storage?: Pick<BackupOffsite, "enabled" | "state" | "lastOkAt" | "managed" | "passphraseUnsaved">) {
  const access = !!r && !noWayBack(r);
  const active = storage?.enabled && storage.state === "active";
  const copied = !!active && !!storage?.lastOkAt;
  const saved = !!active && !!storage?.managed && !storage.passphraseUnsaved;
  const steps = [
    { label: "Return access", done: access },
    { label: "First app live", done: live },
    { label: "First off-box copy", done: copied },
    { label: "Passphrase saved", done: saved },
  ];
  const next = !access || !live ? undefined : storage?.passphraseUnsaved ? "Save passphrase" : !copied ? "Check backups" : !storage?.managed ? "Keep your passphrase off this server" : undefined;
  return { steps, next };
}

/**
 * Where a sign-in with a link goes next: someone with no passkey yet, on a
 * browser that can make one, first gets the step that offers it
 * (/welcome/passkey), which then goes on to `next`. Unknown (the box didn't
 * say) counts as having one, so nobody is held up.
 */
export function afterLinkSignIn(r: Recovery | undefined, canPasskey: boolean, next: string | undefined): string {
  const to = next ?? "/";
  if (!r || !canPasskey || r.passkeys > 0) return to;
  return `/welcome/passkey${to !== "/" ? `?next=${encodeURIComponent(to)}` : ""}`;
}

import { Clock, Database, FolderOpen, Mail, UserRound, Webhook, Zap, type LucideIcon } from "lucide-react";
import type { Service } from "@/lib/services";

/** Each service's mark, the same in the sidebar, its Add menu and the Overview. */
export const SERVICE_ICON: Record<Service, LucideIcon> = {
  postgres: Database,
  valkey: Zap,
  storage: FolderOpen,
  email: Mail,
  auth: UserRound,
  jobs: Clock,
  webhooks: Webhook,
};

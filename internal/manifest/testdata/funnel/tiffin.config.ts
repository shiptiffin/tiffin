import { defineConfig } from "@shiptiffin/sdk";

export default defineConfig({
  project: "shop",
  services: {
    analytics: {
      retentionDays: 91,
      attribution: { campaigns: false, signups: false, firstVisitCookie: "ask-eu" },
      excludedEvents: ["paid_trial", "paid_arrival"],
      funnel: {
        name: "  Managed setup ",
        steps: ["page:/", " page:/start ", "signed_in", "page:/start"],
      },
    },
  },
});

export default {
  project: "shop",
  apps: { web: {} },
  hooks: {
    github: { verify: "github", path: "/api/github/" },
    resend: { verify: "standard", path: "/api/resend/" },
    signed: { verify: "hmac", header: "X-Signature", idHeader: "X-Event-Id", path: "/api/signed/" },
    stripe: { source: "gpthotline", match: "shop-app", products: ["price_2", "prod_1", "price_2"], path: "/api/stripe/event/" },
    revenue: { source: "gpthotline" },
  },
};

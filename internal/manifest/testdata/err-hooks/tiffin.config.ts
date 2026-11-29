export default {
  project: "badhooks",
  apps: { web: {}, api: {} },
  hooks: {
    both: { verify: "github", source: "box" },
    neither: { path: "/x" },
    lonematch: { verify: "stripe", match: "x", products: ["prod_1"] },
    nohead: { verify: "hmac" },
    extra: { verify: "github", header: "X-Sig" },
    noapp: { verify: "github", app: "nope", path: "/x" },
    apponly: { verify: "github", app: "web" },
    ambiguous: { verify: "github", path: "/x" },
  },
};

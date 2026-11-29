export default {
  project: "badhooks",
  apps: { web: {} },
  hooks: {
    badprod: { source: "box", products: ["sku_1"] },
    badsrc: { source: "Box.Name" },
    badenc: { verify: "hmac", header: "X-Sig", encoding: "base32" },
  },
};

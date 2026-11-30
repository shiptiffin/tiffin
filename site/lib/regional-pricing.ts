import { money, monthlyCents } from "./cloud/money";

// Monthly USD cents before VAT. Server and IPv4 prices are from the public
// Hetzner catalog. The block-storage calculator quotes $0.0767 per GB.
export const HETZNER_READ = "30 November 2026";
export const VOLUME_CENTS = Math.round(40 * 0.0767 * 100);

export const SERVER_SIZES = {
  cx23: { cpu: "2 vCPU, x86", memory: "4 GB", disk: "40 GB", where: "Germany, Finland", traffic: "20 TB", serverCents: 709 },
  cax11: { cpu: "2 vCPU, Arm", memory: "4 GB", disk: "40 GB", where: "Germany, Finland", traffic: "20 TB", serverCents: 759 },
  cx33: { cpu: "4 vCPU, x86", memory: "8 GB", disk: "80 GB", where: "Germany, Finland", traffic: "20 TB", serverCents: 1059 },
  cax21: { cpu: "4 vCPU, Arm", memory: "8 GB", disk: "80 GB", where: "Germany, Finland", traffic: "20 TB", serverCents: 1309 },
  cpx21: { cpu: "3 vCPU, x86", memory: "4 GB", disk: "80 GB", where: "Virginia, Oregon", traffic: "2 TB", serverCents: 3809 },
} as const;

const EXAMPLES = { EU: "cx23", US: "cpx21" } as const;
export const regions = ["EU", "US"] as const;
export type Region = (typeof regions)[number];

export function regionalEstimate(region: Region) {
  const type = EXAMPLES[region];
  const size = SERVER_SIZES[type];
  const serverCents = size.serverCents + VOLUME_CENTS;
  return {
    type, size, serverCents,
    totalCents: monthlyCents(false) + serverCents,
    foundingCents: monthlyCents(true) + serverCents,
  };
}

export const wholeDollars = (cents: number) => money(Math.round(cents / 100) * 100);

const eu = regionalEstimate("EU");
const us = regionalEstimate("US");
export const regionalTotals = `about ${wholeDollars(eu.totalCents)}/month in the EU or ${wholeDollars(us.totalCents)}/month in the US`;
export const regionalServers = `about ${wholeDollars(eu.serverCents)}/month in the EU or ${wholeDollars(us.serverCents)}/month in the US`;

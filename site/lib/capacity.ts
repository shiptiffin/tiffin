// The guide reports whole percentages. Use decimal MB throughout so that
// rounding the display never changes which side of the reserve we're on.
export const fields = {
  ram: { label: "Server RAM (GB)", initial: 8, min: 1, max: 1024 },
  usage: { label: "RAM in use (%)", initial: 65, min: 0, max: 100 },
  count: { label: "Extra processes", initial: 2, min: 0, max: 10000 },
  size: { label: "MB per process", initial: 250, min: 1, max: 1000000 },
  build: { label: "Build spike (MB)", initial: 500, min: 0, max: 1000000 },
  reserve: { label: "Keep free (%)", initial: 20, min: 0, max: 100 },
};

export type Field = keyof typeof fields;
export const keys = Object.keys(fields) as Field[];
export type Workload = Record<Field, number>;

export function estimate(input: Workload) {
  for (const key of keys) {
    const { min, max } = fields[key];
    if (!Number.isInteger(input[key]) || input[key] < min || input[key] > max) return null;
  }
  const total = input.ram * 1000;
  const current = total * input.usage / 100;
  const processes = input.count * input.size;
  const reserved = total * input.reserve / 100;
  const used = current + processes + input.build;
  const free = total - used;
  return { total, current, processes, build: input.build, used, reserved, free, headroom: free - reserved };
}

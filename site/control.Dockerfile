FROM oven/bun:1.4.5
WORKDIR /app
COPY package.json bun.lock ./
COPY vendor ./vendor
RUN bun install --frozen-lockfile --production
COPY tsconfig.json control-worker.ts ./
COPY emails ./emails
COPY lib ./lib
USER bun
CMD ["bun", "run", "control-worker.ts"]

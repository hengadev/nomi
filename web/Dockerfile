# adapter-node build, run as a standalone server behind Caddy. Caddy splits
# /api/* to the nomi-api container and everything else here — see the
# server.proxy.'/api' entry in vite.config.ts for the dev-time equivalent.
FROM node:22-alpine AS build
WORKDIR /app
RUN corepack enable && corepack prepare pnpm@10 --activate
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
RUN pnpm install --frozen-lockfile
COPY . .
RUN pnpm build

FROM node:22-alpine
WORKDIR /app
ENV NODE_ENV=production
RUN corepack enable && corepack prepare pnpm@10 --activate
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
RUN pnpm install --frozen-lockfile --prod
COPY --from=build /app/build ./build
RUN chown -R node:node /app
USER node
EXPOSE 3000
ENV PORT=3000
CMD ["node", "build"]

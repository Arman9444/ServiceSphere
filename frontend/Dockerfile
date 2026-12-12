# syntax=docker/dockerfile:1.7
# ServiceSphere web frontend — Next.js standalone build, run as a non-root user.
#
#   docker build -t servicesphere-web --build-arg API_ORIGIN=http://api:8080 .
#   docker run -p 3000:3000 -e API_ORIGIN=http://api:8080 servicesphere-web
#
# API_ORIGIN is needed at build time (the /api and /uploads rewrites are compiled
# into the build) AND at run time (server components and the SSE route handlers
# read it per request). Use the same value for both.

ARG NODE_VERSION=24-alpine

# ---- deps: install exactly what the lockfile says --------------------------
FROM node:${NODE_VERSION} AS deps
WORKDIR /app
RUN apk add --no-cache libc6-compat
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund

# ---- build -----------------------------------------------------------------
FROM node:${NODE_VERSION} AS build
WORKDIR /app
ARG API_ORIGIN=http://localhost:8080
ARG NEXT_PUBLIC_APP_NAME=ServiceSphere
ENV API_ORIGIN=${API_ORIGIN} \
    NEXT_PUBLIC_APP_NAME=${NEXT_PUBLIC_APP_NAME} \
    NEXT_TELEMETRY_DISABLED=1
COPY --from=deps /app/node_modules ./node_modules
COPY . .
# `npm run build` runs `next build` and then scripts/prepare-standalone.mjs,
# which copies .next/static and public/ into .next/standalone.
RUN npm run build

# ---- runtime ---------------------------------------------------------------
FROM node:${NODE_VERSION} AS runner
WORKDIR /app
ARG API_ORIGIN=http://localhost:8080
ENV NODE_ENV=production \
    NEXT_TELEMETRY_DISABLED=1 \
    PORT=3000 \
    HOSTNAME=0.0.0.0 \
    API_ORIGIN=${API_ORIGIN}

RUN addgroup -S -g 1001 nodejs && adduser -S -u 1001 -G nodejs nextjs

# The standalone folder already contains server.js, the traced node_modules,
# .next/static and public/ (see the build stage).
COPY --from=build --chown=nextjs:nodejs /app/.next/standalone ./

USER nextjs
EXPOSE 3000

HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
  CMD node -e "fetch('http://127.0.0.1:'+(process.env.PORT||3000)+'/').then(r=>process.exit(r.ok?0:1)).catch(()=>process.exit(1))"

CMD ["node", "server.js"]

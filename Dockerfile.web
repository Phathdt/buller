# Build stage
FROM node:22-alpine AS builder

WORKDIR /app

# Install pnpm
RUN corepack enable && corepack prepare pnpm@latest --activate

# Copy package files
COPY web/package.json web/pnpm-lock.yaml ./

# Install dependencies (skip postinstall scripts, not needed)
RUN pnpm install --frozen-lockfile --ignore-scripts

# Copy OpenAPI spec (needed for orval)
COPY openapi.yaml ../openapi.yaml

# Copy source code
COPY web/ .

# Generate API client and build (this runs all necessary compilation)
RUN pnpm build

# Runtime stage
FROM nginx:alpine

# Copy built files from builder
COPY --from=builder /app/dist /usr/share/nginx/html

# Copy nginx config
COPY web/nginx.conf /etc/nginx/conf.d/default.conf

EXPOSE 80

CMD ["nginx", "-g", "daemon off;"]

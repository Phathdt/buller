# Buller Web UI

React 19 web interface for Buller job queue system.

## Features

- Jobs list with auto-refresh (2s interval)
- Filter jobs by status (queued, running, success, failure)
- Job detail view with metadata
- Real-time log streaming via SSE
- Logs grouped by step
- Status badges with animations
- Responsive design

## Tech Stack

- React 19
- TypeScript
- Vite
- TailwindCSS
- React Router v6
- date-fns

## Development

```bash
# Install dependencies
npm install

# Start dev server (with proxy to :8080)
npm run dev

# Type check
npm run typecheck

# Build for production
npm run build

# Preview production build
npm run preview
```

## API Integration

The app connects to the control-plane API at `http://localhost:8080`:

- `GET /jobs?status=&limit=&offset=` - List jobs
- `GET /jobs/:id` - Get job detail
- `GET /jobs/:id/logs` - Get job logs
- `GET /jobs/:id/logs/stream` - SSE log stream

## Docker

Nginx serves the static build and proxies `/jobs` to control-plane:8080.

```bash
docker build -t buller-web -f Dockerfile.web .
```

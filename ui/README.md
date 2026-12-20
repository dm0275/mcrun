# MC Run frontend

[Project overview](../README.md) · [Dashboard user guide](../docs/user-guide.md) · [HTTP API](../docs/backend/README.md#http-api)

The dashboard uses React, TypeScript, TanStack Query and Vite. Use Node.js 24 with npm to match CI. Running the backend also requires the Go toolchain in [go.mod](../go.mod). Start Docker with Compose to manage real worlds.

## Run the dashboard and API together

From the repository root with a JDK such as Java 21 or 25 installed, run the Gradle wrapper. Leave ports 5173 and 8080 free.

```bash
(cd ui && npm ci)
go run -mod=readonly . admin set admin  # only for setup or password reset
./gradlew dev
```

Open [the development dashboard](http://127.0.0.1:5173). [The dev script](../scripts/dev.sh) starts the Go API and Vite, installing dependencies if Vite is missing. Press Ctrl+C to stop both. Minecraft containers keep running.

For an isolated inventory, set `MCRUN_DIR` to a separate absolute path before creating the account and starting the API. Use HTTPS for access beyond loopback. The development dashboard can change real worlds on the connected Docker host.

## Run Vite separately

Start the [standalone API](../docs/backend/README.md#run-the-api) on `127.0.0.1:8080` in one terminal. In another, run these commands from the repository root.

```bash
cd ui
npm ci
npm run dev
```

[Vite](vite.config.ts) forwards `/api/servers` to `http://127.0.0.1:8080/servers`, stripping the `/api` prefix. In production, the Go handler serves both the dashboard and `/api` on one port.

Vite listens on loopback by default. For a trusted development network, set `MCRUN_DEV_HOST` to the interface address and, if needed, `MCRUN_DEV_HMR_HOST` to the browser-facing hostname for hot reload. Export them or add them to `.local/.env.development` at the repository root.

## Find the code

| File | Responsibility |
| --- | --- |
| [src/main.tsx](src/main.tsx) | Application entry point and query client |
| [src/App.tsx](src/App.tsx) | Server list, creation form and world workspace |
| [src/api.ts](src/api.ts) | Request types, uploads and API errors |
| [src/ModManager.tsx](src/ModManager.tsx) | Mod selection and management |
| [src/ServerLogs.tsx](src/ServerLogs.tsx) | Log display and refresh |

## Build and test

Run the following commands in `ui/` after `npm ci`. Use macOS or Linux and [install Chromium for Playwright](https://playwright.dev/docs/browsers) before the first browser run.

```bash
npx playwright install chromium
npm run build
npm test
npm run test:integration
```

- `npm run build` checks TypeScript and writes the production bundle to `ui/dist/`. Serve it with the [Go binary](../docs/backend/README.md#run-the-api).
- `npm test` runs the [API client tests](unit/) and [browser scenarios](tests/) against Vite on port 5174 with mocked API responses. Use `npm run test:unit` for just the client tests. Node reports coverage for `src/api.ts` only.
- `npm run test:integration` rebuilds the dashboard and runs [Chromium](integration/dashboard.spec.ts) against the [Go handler](../pkg/api/dashboard_integration_test.go) on a temporary loopback port. It exercises sign-in, sign-out, creation, a port conflict, refresh, stop, start and deletion using temporary data and a simulated Docker CLI.

Neither browser suite needs a running Docker daemon or a Minecraft installation. CI runs both test commands on pull requests to `main`.

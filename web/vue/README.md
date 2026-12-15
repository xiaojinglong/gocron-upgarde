# gocron

> 定时任务管理系统

## Development and production build

Use Node.js 24 and npm. This frontend uses Vue 3, Element Plus, and Vite.

```sh
npm ci
npm run dev      # http://localhost:8080; forwards /api to Go on port 5920
npm run build    # emits dist/index.html and dist/static/
npm test         # verifies the production asset mount
```

The Go scheduler serves the compiled `index.html` at `/` and the bundled assets at `/public/static/`. Routes use URL hashes and API requests go to `/api` on the same origin. Serve the built app through Go rather than opening `dist/index.html` directly.

## Browser smoke tests

Set `GOCRON_BROWSER_PATH` to the path to an existing Chrome or Chromium executable, or install Playwright Chromium with `npx playwright-core install chromium`. Then run `npm run test:browser`. It serves the production bundle over HTTP and uses fixtures for API responses; no application database or Go server is needed.

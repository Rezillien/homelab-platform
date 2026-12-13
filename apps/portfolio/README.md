# portfolio

The public portfolio site: SvelteKit 3 with Svelte 5
runes, TypeScript and `adapter-static`. Every page is prerendered, so the
build is plain files. CI packs them into an `nginx-unprivileged` image
(`Dockerfile`, `nginx.conf`), and the edge VM runs that image itself. It doesn't go through the
homelab tunnel and stays up when the homelab is down.

Right now it's a single "work in progress" page. The terminal look takes
its idea from the old site; no code is
reused from it.

```sh
npm ci
npm run dev        # http://localhost:5173
npm run check      # svelte-check
npm run lint       # prettier + eslint
npm run build      # static site in build/
npm run preview    # serve build/ locally
```

`npm run check && npm run lint && npm run build` is what CI runs.

With Docker or podman, the image as the edge runs it:

```sh
docker build -t portfolio . && docker run --rm --read-only --tmpfs /tmp -p 8080:8080 portfolio
```

## Layout

- `src/app.css`: design tokens on `:root` (dark first, light follows the OS)
  and the few global rules. Component styles stay in their components.
- `src/lib/components/Terminal.svelte`: the window frame with the
  `rezilli@kazior ~ $` prompt and the blinking cursor (off under
  `prefers-reduced-motion`).
- `src/routes/`: one directory per page; `+layout.ts` turns on prerendering.
- `vite.config.ts`: the adapter (`404.html` fallback for unknown paths) and a
  hash-based CSP that SvelteKit writes into each page as a `<meta>`. Headers
  a `<meta>` can't carry (`frame-ancestors`) come from the edge.

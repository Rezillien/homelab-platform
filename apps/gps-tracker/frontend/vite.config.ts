import { fileURLToPath } from "node:url";
import { dirname, resolve } from "node:path";
import { defineConfig } from "vite";

const root = dirname(fileURLToPath(import.meta.url));

// Proxies API and WebSocket calls to the Go backend during development so
// the browser sees everything as same-origin — no CORS config needed.
export default defineConfig({
  server: {
    proxy: {
      "/api": {
        target: "http://localhost:8080",
        changeOrigin: true,
      },
      "/ws": {
        target: "ws://localhost:8080",
        ws: true,
      },
    },
  },
  build: {
    rollupOptions: {
      // Multi-page app, each with its own JS bundle: index.html/board.html/
      // fog.html are the admin/spectator views (every tracker, unscoped);
      // admin.html is game/team setup; join.html is the QR-code landing
      // page; team.html is a player's own team-scoped view. Vite's dev
      // server serves any .html file it finds without this, but a
      // production `vite build` only emits index.html unless every entry
      // is listed explicitly here. nginx maps the clean URLs to these files
      // -- see nginx.conf/nginx.prod.conf.
      input: {
        main: resolve(root, "index.html"),
        board: resolve(root, "board.html"),
        fog: resolve(root, "fog.html"),
        admin: resolve(root, "admin.html"),
        join: resolve(root, "join.html"),
        team: resolve(root, "team.html"),
      },
    },
  },
});

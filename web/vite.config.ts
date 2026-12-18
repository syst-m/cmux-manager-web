// `vitest/config` re-exports vite's `defineConfig` with the extra `test` key
// typed — the build half of this file is byte-identical either way, and it is
// what lets `npm test` (which CI calls verbatim) find the suite.
import { defineConfig } from 'vitest/config';
import react from '@vitejs/plugin-react';

// The build output is a committed artifact: web/dist is what go:embed ships and
// what the Dockerfile COPYs with no Node toolchain (docs/deployment.md §2, §5.2).
//
// Filenames are therefore pinned *without* content hashes — dist/index.html,
// dist/assets/index.js, dist/assets/index.css. A hashed bundle makes every
// rebuild a rename of every file and the committed diff unreadable; this is the
// same pin the sibling repos (pgsql-insights, freeidp) carry and that their
// embed.go files document.
export default defineConfig({
  plugins: [react()],
  server: {
    // The tests import `../../../api/openapi.yaml?raw` — the contract lives at
    // the repo root, above vite's root (`web`). Dev-server-only: `vite build`
    // ignores `server`, so the committed dist is unaffected.
    fs: { allow: ['..'] },
  },
  test: {
    // jsdom, not node: the suite mounts real components (M5's blank-page class
    // is only catchable by rendering). Only *.test.ts(x) under src are tests.
    environment: 'jsdom',
    include: ['src/**/*.test.{ts,tsx}'],
    // Type-level tests (`expectTypeOf`), run by tsc as part of the same command.
    // `src/api/client.test-d.ts` pins every client method's *return type* — the
    // half `client.test.ts`'s `Record<…, () => Promise<unknown>>` erases. The
    // include is narrowed to `*.test-d.ts` and `ignoreSourceErrors` is on so a
    // type error in a *rendering* test file can't fail the suite here: those are
    // already gated by `npm run typecheck` / `make typecheck`, which cover all of src.
    typecheck: {
      enabled: true,
      include: ['src/**/*.test-d.ts'],
      ignoreSourceErrors: true,
    },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    assetsDir: 'assets',
    // The fonts are committed under public/fonts and served from the same
    // origin; no CDN, no third-party request at boot.
    rollupOptions: {
      output: {
        entryFileNames: 'assets/[name].js',
        chunkFileNames: 'assets/[name].js',
        assetFileNames: 'assets/[name].[ext]',
      },
    },
  },
});
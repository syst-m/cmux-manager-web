import { defineConfig } from 'vite';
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
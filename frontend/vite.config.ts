import { fileURLToPath, URL } from 'node:url';
import tailwindcss from '@tailwindcss/vite';
import react from '@vitejs/plugin-react';
import { defineConfig } from 'vitest/config';

// In development the panel runs on Vite and proxies the API (including the
// WebSocket) to a local marmot; set MARMOT_API to point elsewhere.
const api = process.env.MARMOT_API ?? 'http://127.0.0.1:7443';

export default defineConfig({
  plugins: [
    react(),
    tailwindcss(),
    {
      name: 'stable-panel-color',
      apply: 'build',
      enforce: 'pre',
      transform(css, id) {
        if (!id.endsWith('/src/styles.css')) return;
        // The native color conversion rounds this 90% background differently on Linux.
        // Match the approved stylesheet before Vite hashes the asset.
        const linux = 'oklab(14.0765% .00119585 -.00421971/.9)';
        if (css.includes(linux)) return css.replace(linux, 'oklab(14.0765% .00119591 -.00421972/.9)');
      },
    },
  ],
  resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
  server: {
    proxy: { '/api': { target: api, ws: true, changeOrigin: false } },
  },
  // The panel may be served under api.base_path, which a page loaded later must
  // not miss: scripts name their files relative to themselves. The server
  // rewrites index.html and the stylesheet.
  experimental: {
    renderBuiltUrl: (_, { hostType }) => (hostType === 'js' ? { relative: true } : undefined),
  },
  build: { assetsInlineLimit: 0, outDir: 'dist', sourcemap: false, chunkSizeWarningLimit: 700 },
  test: {
    environment: 'jsdom',
    globals: true,
    setupFiles: ['./src/test/setup.ts'],
    css: false,
  },
});

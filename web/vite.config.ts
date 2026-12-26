import { defineConfig } from 'vitest/config';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';

export default defineConfig({
  plugins: [react(), tailwindcss()],
  // The content security policy allows only same-origin files, never data: URLs.
  build: { assetsInlineLimit: 0 },
  html: { cspNonce: "__SLIPGRAPH_NONCE__" },
  server: { proxy: { '/api': { target: 'http://localhost:8080', ws: true, rewrite: (path) => path.replace(/^\/api/, '') } } },
  // Separate processes and one worker bound local test memory use.
  test: { pool: 'forks', maxWorkers: 1, environment: 'jsdom', setupFiles: ['./src/test/setup.ts'], restoreMocks: true, include: ['src/**/*.test.{ts,tsx}'] },
});

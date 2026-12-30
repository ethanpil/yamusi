import { fileURLToPath } from 'node:url';
import { svelte } from '@sveltejs/vite-plugin-svelte';
import { svelteTesting } from '@testing-library/svelte/vite';
import { defineConfig } from 'vitest/config';

const server = 'http://localhost:8480';

export default defineConfig({
  plugins: [svelte(), svelteTesting()],
  resolve: {
    alias: { $lib: fileURLToPath(new URL('./src/lib', import.meta.url)) },
  },
  build: {
    // The Content-Security-Policy allows no data: fonts or scripts, so never inline assets.
    assetsInlineLimit: 0,
    // Only "make notices" wants this list. The web app must not contain it.
    license: process.env.NOTICES ? { fileName: 'licenses.json' } : false,
  },
  server: {
    proxy: { '/api': server, '/media': server },
  },
  test: {
    environment: 'jsdom',
    setupFiles: ['./src/test/setup.ts'],
    restoreMocks: true,
    unstubGlobals: true,
  },
});

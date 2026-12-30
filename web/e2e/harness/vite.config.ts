import { svelte, vitePreprocess } from '@sveltejs/vite-plugin-svelte';
import { fileURLToPath } from 'node:url';
import { defineConfig } from 'vite';

/** A page of its own for shared-sheet behaviour that no screen in the app exercises on its own. */
export default defineConfig({
  root: fileURLToPath(new URL('.', import.meta.url)),
  cacheDir: fileURLToPath(new URL('../.results/vite', import.meta.url)),
  plugins: [svelte({ configFile: false, preprocess: vitePreprocess() })],
  server: { fs: { allow: [fileURLToPath(new URL('../..', import.meta.url))] } },
});

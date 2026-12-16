import { defineConfig } from "astro/config";
import cloudflare from "@astrojs/cloudflare";

// SSR: frontmatter runs per request in the orvalho workers isolate.
// Same CF adapter generation path as pesquisarr (Astro 7 + @astrojs/cloudflare 15).
export default defineConfig({
  output: "server",
  adapter: cloudflare(),
  outDir: "dist",
});

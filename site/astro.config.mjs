// The website's build: Starlight on the pages site/sync.mjs makes from the repo (make site runs both). The address,
// the repository and the author come from tools/about.mjs (lib/settings.mjs), the menu from site/nav.json
// (lib/nav.mjs). The repo is SPIFFA_SITE_ROOT's when that is set (a test's copy of a repo), as in sync.mjs.
import starlight from "@astrojs/starlight";
import { defineConfig } from "astro/config";
import starlightLinksValidator from "starlight-links-validator";
import { playback } from "./lib/clips.mjs";
import { expandNav, loadNav, sidebar } from "./lib/nav.mjs";
import { loadSettings } from "./lib/settings.mjs";
import { ROOT, TITLE, listFiles } from "./sync.mjs";

const settings = loadSettings(ROOT);

// virtual:spiffa/settings: the site's title and settings for its own components (the footer)
const SETTINGS_ID = "virtual:spiffa/settings";
const settingsModule = {
  name: "spiffa-settings",
  resolveId: (id) => (id === SETTINGS_ID ? `\0${SETTINGS_ID}` : undefined),
  load: (id) => (id === `\0${SETTINGS_ID}` ? `export const title = ${JSON.stringify(TITLE)};\nexport const settings = ${JSON.stringify(settings)};\n` : undefined),
};

// The docs read as GitHub shows them: no curly quotes, and no dashes made of -- (a flag such as --images stays as
// written), so each heading's id is GitHub's too. Set on Astro's Markdown processor, where Starlight sets its own.
const asOnGitHub = {
  name: "spiffa-markdown-as-on-github",
  hooks: {
    "astro:config:setup": ({ config }) => {
      const { processor } = config.markdown;
      if (processor.name !== "satteri") throw new Error(`site/astro.config.mjs: the Markdown processor ${processor.name} is not the one whose punctuation it turns off`);
      processor.options.features.smartPunctuation = false;
    },
  },
};

export default defineConfig({
  site: settings.url,
  base: settings.base,
  trailingSlash: "always",
  build: { format: "directory" },
  vite: { plugins: [settingsModule] },
  integrations: [
    starlight({
      title: TITLE,
      logo: { light: "./src/generated/logo-light.svg", dark: "./src/generated/logo-dark.svg", replacesTitle: true },
      favicon: "/favicon.svg",
      social: [{ icon: "github", label: "GitHub", href: settings.repo }],
      customCss: ["@fontsource-variable/inter", "@fontsource-variable/geist-mono", "./src/styles/theme.css"],
      sidebar: sidebar(expandNav(loadNav(ROOT), listFiles(ROOT))),
      expressiveCode: { styleOverrides: { borderRadius: "0.75rem" } },
      components: { Footer: "./src/components/Footer.astro", ThemeSelect: "./src/components/ThemeSelect.astro", SocialIcons: "./src/components/SocialIcons.astro" },
      head: [
        { tag: "meta", attrs: { property: "og:image", content: `${settings.siteUrl}og.png` } },
        { tag: "meta", attrs: { name: "twitter:card", content: "summary_large_image" } },
        { tag: "script", content: playback },
      ],
      plugins: [starlightLinksValidator({ errorOnInvalidHashes: true, errorOnLocalLinks: true })],
      lastUpdated: false,
    }),
    asOnGitHub,
  ],
});

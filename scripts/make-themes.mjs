// Writes the colours of every theme for the web and the app from a few seed colours, with
// Google's Material 3 colour library, so both look the same and all text has enough contrast.
//   docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp -v "$PWD":/w -w /tmp node:22-alpine sh -c \
//     'npm i --silent @material/material-color-utilities@0.3.0 esbuild@0.24.0 && cp /w/scripts/make-themes.mjs . &&
//      npx esbuild make-themes.mjs --bundle --platform=node --format=esm --outfile=out.mjs --log-level=error && node out.mjs /w'
import { writeFileSync } from "node:fs";
import { argbFromHex, Hct, hexFromArgb, MaterialDynamicColors as M, SchemeNeutral, SchemeTonalSpot } from "@material/material-color-utilities";

const PALETTES = [
  ["teal", "Teal", "#0f766e"], ["blue", "Blue", "#1a73e8"], ["violet", "Violet", "#6d4aff"],
  ["sunset", "Sunset", "#c2410c"], ["graphite", "Graphite", "#475569", SchemeNeutral],
];
const ROLES = ["primary", "onPrimary", "primaryContainer", "onPrimaryContainer", "secondary", "onSecondary", "secondaryContainer", "onSecondaryContainer",
  "tertiary", "onTertiary", "tertiaryContainer", "onTertiaryContainer", "error", "onError", "errorContainer", "onErrorContainer",
  "surface", "onSurface", "surfaceVariant", "onSurfaceVariant", "surfaceContainerLowest", "surfaceContainerLow", "surfaceContainer", "surfaceContainerHigh", "surfaceContainerHighest",
  "outline", "outlineVariant", "inverseSurface", "inverseOnSurface", "inversePrimary"];
const note = "Made by scripts/make-themes.mjs. Change the seeds there, not the colours here.";
const kebab = (s) => s.replace(/[A-Z]/g, (c) => "-" + c.toLowerCase());

let css = `/* ${note} */\n`, kt = `// ${note}\npackage app.openplaces.ui\n\nimport androidx.compose.material3.ColorScheme\nimport androidx.compose.material3.darkColorScheme\nimport androidx.compose.material3.lightColorScheme\nimport androidx.compose.ui.graphics.Color\n\n`;
kt += `/** The app's own colours, for phones and people that don't use the wallpaper's. */\nenum class Palette(val label: String, val light: ColorScheme, val dark: ColorScheme, val lightContrast: ColorScheme, val darkContrast: ColorScheme) {\n`;
for (const [id, label, seed, Scheme = SchemeTonalSpot] of PALETTES) {
  kt += `    ${id.toUpperCase()}(\n        "${label}",\n`;
  for (const contrast of [0, 1]) for (const dark of [false, true]) {
    const s = new Scheme(Hct.fromInt(argbFromHex(seed)), dark, contrast);
    const c = ROLES.map((r) => [r, hexFromArgb(M[r].getArgb(s))]);
    const at = `:root${id === "teal" ? "" : `[data-colour="${id}"]`}${dark ? '[data-mode="dark"]' : ""}${contrast ? '[data-contrast="high"]' : ""}`;
    css += `${at} { color-scheme: ${dark ? "dark" : "light"}; ${c.map(([r, v]) => `--${kebab(r)}: ${v};`).join(" ")} }\n`;
    kt += `        ${dark ? "dark" : "light"}ColorScheme(${c.map(([r, v]) => `${r} = Color(0xFF${v.slice(1).toUpperCase()})`).join(", ")}, background = Color(0xFF${c.find(([r]) => r === "surface")[1].slice(1).toUpperCase()}), onBackground = Color(0xFF${c.find(([r]) => r === "onSurface")[1].slice(1).toUpperCase()})),\n`;
  }
  kt += "    ),\n";
}
kt += "}\n";
writeFileSync(process.argv[2] + "/server/internal/web/static/themes.css", css);
writeFileSync(process.argv[2] + "/android/app/src/main/java/app/openplaces/ui/Palettes.kt", kt);

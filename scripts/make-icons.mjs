// Writes the web's icons as one SVG sprite, from Google's Material Symbols (Apache 2.0).
//   docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp -v "$PWD":/w -w /tmp node:22-alpine sh -c \
//     'npm i --silent @material-symbols/svg-400@0.51.0 && node /w/scripts/make-icons.mjs /tmp/node_modules/@material-symbols/svg-400/rounded /w'
import { readFileSync, writeFileSync } from "node:fs";

const ICONS = `search close arrow_back explore explore-fill directions directions-fill bookmark bookmark-fill settings settings-fill layers my_location map list view_sidebar
  add edit delete call language share content_copy link menu_book info open_in_new check swap_vert sort star-fill photo_camera download admin_panel_settings mobile_2
  light_mode dark_mode brightness_auto contrast keyboard_arrow_up keyboard_arrow_down
  restaurant shopping_bag medical_services park museum hotel train directions_car directions_bike directions_walk directions_bus account_balance location_on`.split(/\s+/);
const [, , from, to] = process.argv;
const symbols = ICONS.map((i) => `<symbol id="${i}" viewBox="0 -960 960 960">${readFileSync(`${from}/${i}.svg`, "utf8").match(/<path[^>]*\/>/g).join("")}</symbol>`);
writeFileSync(`${to}/server/internal/web/static/icons.svg`, `<svg xmlns="http://www.w3.org/2000/svg">\n<!-- Material Symbols by Google, Apache License 2.0. Made by scripts/make-icons.mjs. -->\n${symbols.join("\n")}\n</svg>\n`);

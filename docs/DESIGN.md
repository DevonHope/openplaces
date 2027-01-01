# Design

One design for the web and the app, on [Material 3](https://m3.material.io/) and
[WCAG 2.2](https://www.w3.org/TR/WCAG22/) level AA. When something isn't covered here, do what Material 3 does.

## Sizes

On the web 1 dp is 1 px (written in `rem`, so the browser's text size counts).

| Thing | Size |
|---|---|
| Anything to tap | 48 × 48 dp, 8 dp apart. What is drawn can be smaller; the target can't. On the web 44 px at least in dense rows (links inside running text are exempt) |
| Button | 40 high, 24 at the sides (16 on the side with an icon), full corners, label 14/20 medium |
| Icon button | 48 target, 24 icon |
| Button on the map | 48, corners 16; the main one (my location on the phone) 56 |
| Chip | 32 high in a 48 target, corners 8 |
| Search bar | 56 high, full corners |
| Text field | 56 high, corners 4 on top (app) or 8 all round (web) |
| List row | 56 with one line, 72 with two; icon 40 round in front |
| Bottom bar | 80 high, 3-5 entries with labels; rail 80 wide |
| Sheet | corners 28 on top, grip 32 × 4 |
| Card | corners 12, 16 inside |
| Spacing | multiples of 4; 16 at the edges of a phone, 24 on wider screens |

Text: title 22/28, section title 16/24 medium, body 16/24, second line 14/20, label 14/20 medium, small label 12/16.
Nothing smaller than 12.

## Places to go

Four, always in this order and with these names: **Explore** (map, search, places around), **Directions**, **Saved** (lists),
**Settings**. Phone: a bar at the bottom. From 600 dp: a rail on the left. The current one is marked by a filled icon and
a pill behind it, not by colour alone.

- A detail (place, address, stop, line, list) opens over where the user was. **Back**, on the screen and on the device or in the browser,
  leads there again; the map stays where it is.
- On a phone it lies in a sheet over the map: it opens at half height, and drawing it down, or tapping the map beside it,
  leaves its name on one line at the bottom. There it **stays until its ✕**, a tonal round button at the top right, is
  pressed. The same goes for what a search found. Something else opened takes its place. In the app the name stands
  beside the ✕ at every height, after the sign of its kind or line.
- Tapping the current entry of the bar goes to its start.
- One filled button per screen, for what people came for: *Directions* on a place, *Start* on a route, *Save* in a form.
  Next to it tonal or outlined ones. Text buttons for the rest.
- Order of actions on a place: Directions, Save, Call, Website, Share, then the rest.
- Deleting asks first, or offers *Undo*. Nothing else asks.
- Every list says what to do when it is empty. Loading shows within 100 ms, an error says what to do next, in words.
- Results come in while typing; Enter takes the first. In the app Enter searches (below).

## Views of the places

| View | Shows |
|---|---|
| Map | the map, everything else out of the way |
| Split (from 840 dp) | list beside the map |
| List | the places of the visible map as rows (on wide screens in columns), sorted by best known, rating or distance |

On the web, below 840 dp, there is no switch: the sheet over the map is the list. One line of it shows; drawn up, or tapped,
it takes half of the screen, then all below the search bar. *Saved* and *Settings* are whole pages there. The kinds
show only while nothing is open. Fingers zoom without buttons; the credits fold into the ⓘ after a few seconds.

The choice is remembered on the device. The list follows the map; a filter (kind, rating of 4 and more) counts for both.

### Search in the app

The map comes first. While typing, what is saved, transit lines and addresses are offered under the search bar. Enter
closes that list, and:

- the map shows only what was found, and stays local. When it already shows some of it from close by, it doesn't move;
  else it goes to the nearest few within 30 km of its middle. It goes elsewhere only for a single result, or the only one
  called just what was searched for. When everything is elsewhere it stays, and the header says so and how far the
  nearest is. The web does the same. Once the user moves the map it stays theirs;
- a small header at the bottom says how many there are and which is the nearest. Drawn up, or tapped, it becomes the
  list at half and then full height; moving the map, tapping it, or Back makes it small again;
- the list starts with the nearest to the user. When the map is elsewhere it goes by the middle of the map and says so;
  without the phone's position too, and then it offers *Use my location*;
- a place opens over the results, and its ✕ or Back leads to them again. Back once more, or their ✕, ends the search.

From 840 dp, in the split view, the results take the place of the list beside the map.

### Directions in the app

A sheet like all others. While a stop is typed it is at full height and shows only the stops and the suggestions, above
the keyboard. A chosen stop passes the cursor on to the next empty one; when none is left the keyboard goes and the map
comes back. Moving the map leaves one line: how one goes, how long it takes, and *Start*. The steps of a chosen trip are
right below it. While the details of a stop or place are open, the sheet makes way for them, and comes back as it was.

### A route on the map

While a trip is planned or followed, the route is what the map is about, whatever layers are on. A veil (white at 75%, on
dark looks and photos black at 65%) dims everything else: the base map, places, and every layer, with their markers. Only
the route, its stops and the user's position lie above it. The lines have a dark outline (white on dark looks); rides
have the colour of their line, walks are dots on a line of their own, other routes are grey. The layers stay on and
can still be tapped. On the web the veil goes when another page is opened, and the route stays.

## Looks of the map

From `looks` in [`/config`](API.md), chosen in the **Layers** sheet as pictures with names, above the switches of the
layers: *Automatic* (the default: Standard by day, Dark in the dark theme), Standard, Light, Dark, Terrain, Satellite.
Names and markers of ours follow the look's `dark`, not the theme.

A phone has to draw it 60 times a second, zoomed in as well: buildings are flat (in 3D they took half the time of a
frame), only the 300 best known places in view try for a name, and the web draws at most 2 × 2 pixels to a point.

## Themes

Settings → Appearance, kept on the device:

- **Theme**: Automatic (as the device), Light, Dark.
- **Colour**: Teal (ours, the default on the web), Blue, Violet, Sunset, Graphite; in the app also *Wallpaper* (the default from Android 12).
- **High contrast**: on, off; starts as the device asks for.

`scripts/make-themes.mjs` makes the colours for both (`themes.css`, `Palettes.kt`) from one seed each. Use roles
(`primary`, `surfaceContainer`, `onSurfaceVariant` …), never a colour value, except for what stands for something outside
the app: kinds of places, line colours, traffic.

## For everybody

- Text has a contrast of 4.5:1, icons and edges of fields 3:1, in every theme.
- Everything works by keyboard, in the order it is seen, with a 3 px ring in `primary` on what has the focus. Dragging
  always has a button that does the same.
- Icons have a label or a name for screen readers. State is never shown by colour only.
- Text can grow to 200% without being cut off.
- Movement is short (200-300 ms) and stops for people who ask for less of it.
- Icons are Material Symbols, rounded.

# apman brand

| File | Use |
|---|---|
| `apman-logo*.svg` | Primary logo: symbol + wordmark, horizontal |
| `apman-symbol*.svg` | Symbol on its own (favicons, avatars, small spaces) |
| `apman-wordmark*.svg` | Typographic logo on its own |
| `icon/apman.svg`, `icon/png/apman-{16…512}.png` | Desktop app icon: free-form, no tile (hicolor sizes) |
| `banner-light.png`, `banner-dark.png` | README banner, 2560×800 (from `banner.html`; tagline options shown in `preview-9.png`) |
| `preview-concepts.png`, `preview-1…8.png` | Directions explored on the way here (the final one is variant 3 · Hex orbit in `preview-8.png`) |

Each mark comes in three variants: default (light backgrounds), `-dark` (dark backgrounds) and `-mono` (`currentColor`, single colour).

## Symbol: Hex orbit

The symbol is an app package (a soft isometric box) held inside an orbit of six rounded segments that follow the box's own hexagon. The package is the AppImage; the orbit is apman managing it (integrating, updating, removing). Because the ring is parallel to the box edges, the gap is the same all the way round.

- The box has rounded corners, and each face has a light-to-dark orange gradient: light on top, mid on the left, deep on the right. The seams between faces are real gaps.
- The orbit is near-black on light backgrounds and off-white on dark ones. The desktop icon has no tile, so it uses a soft slate gradient that reads on both dark and light docks.
- The main element is always at the exact centre.

## Wordmark

The wordmark is custom-drawn and set in lowercase only. Each letter is built from one ring and one stem at a single stroke weight (x-height 40, stroke 9). The top-right corners of both "a" stems are cut at 45°. Don't retype it in a font.

## Colour

| Name | Hex | Role |
|---|---|---|
| Ember | `#FF5B2E` | Brand accent; the box (gradient `#FFA47A` → `#B5360F` across its faces) |
| Ink | `#15161B` | Orbit and wordmark on light |
| Paper | `#F4F1EA` | Orbit and wordmark on dark |
| Slate | `#737884` → `#3B3E47` | Orbit in the free-form desktop icon |

## Rules

- Keep clear space around the logo equal to half the wordmark's x-height.
- Keep orange for the box. The orbit stays neutral.
- Don't rotate, stretch or re-space the orbit segments. Keep the box centred.
- Below 24 px, use the desktop icon or symbol instead of the full logo.

## Regenerating

All of the SVGs are generated from exact geometry by `python3 generate.py`; the sizes and colours are constants at the top of its symbol section. To render the PNGs, open `icon/apman.svg` in headless Chrome at each size with a transparent background.

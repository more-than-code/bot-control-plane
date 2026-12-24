# The Deploybot logo

A white robot head with two eyes, its arm holding a plug, on a blue tile. One drawing is used everywhere.

- **Master:** `console/static/brand/favicon.svg`, on a 64-unit square: tile corner 14, blue `#2F509C`, glyph white. Every other file here is made from it by script, never by hand; deploybot-site keeps copies in its `static/brand/`.
- **No mask, clip or filter** in any brand SVG: a browser that skipped the old logo's `<mask>` showed a solid square (DD 5ew5).

| File | Where | Note |
|---|---|---|
| `favicon.svg`, `favicon-16.png`, `favicon-32.png`, `../favicon.ico` | browser tab; `favicon.svg` also in the phone header | rounded tile, clear corners |
| `lockup-light.svg`, `lockup-dark.svg` | console header | the same tile; the name in `#171D26` or `#E7ECF3`, letters outlined |
| `apple-touch-icon.png` | iPhone home screen | 180 px, full square: iOS rounds it |
| `icon-192.png`, `icon-512.png` | installed app | rounded tile |
| `icon-maskable-512.png` | installed app on Android (`purpose: maskable`) | full square, robot at 84% so no mask cuts it |

`tests/brand.test.ts` checks the files, the absence of masks and that the lockups hold the same mark.

## History

- 2026-12-23: this drawing replaced the bare blue robot, after a review found that the tab icon had lost the eyes, the bare blue was weak on dark backgrounds and two drawings were in use (DD hj0e).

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
| `github-app-512.png` | the logo of the GitHub app for sign-in, uploaded by hand in the app's settings on GitHub | full square, robot at 92% of the width and centred; badge background colour `#2F509C` |

GitHub shows that logo at about half the width of a round badge, so it needs a tight crop: with the room of the other icons the robot looks lost, and a badge colour other than the tile's blue leaves a visible square. To make it again, take `favicon.svg`, set `viewBox="5.913 4.913 52.174 52.174"`, let the blue rectangle fill the whole square without rounded corners, and render it at 512 px.

**The assistant's icon** (`src/lib/components/AssistantIcon.svelte`; Joe, 2026-12-29) is a variant, not the logo: the robot's face, two eyes in a rounded head, with the tail of a speech bubble. It is drawn on Lucide's 24-unit grid with a 2-unit line in the text colour, so it stands beside the bell. Turned down: the whole robot as lines (crowded at 16 px) and the logo itself (twice in a phone's header).

`tests/brand.test.ts` checks the files, the absence of masks and that the lockups hold the same mark.

## History

- 2026-12-23: this drawing replaced the bare blue robot, after a review found that the tab icon had lost the eyes, the bare blue was weak on dark backgrounds and two drawings were in use (DD hj0e).
- 2026-12-26: `github-app-512.png` added for GitHub sign-in.

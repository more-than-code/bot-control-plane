# Console on phone screens

**Status:** approved by Joe on 2026-12-06 ("Approve, build all three PRs", bell as a bottom sheet). **Tier:** 3 (user-visible flows). **Contract:** none. **Migration:** none.
**DD:** DEF-20261206-console-make-the-phone-experience-usable-ua0u. **Date:** 2026-12-06.

## Recommendation

Adopt five phone rules for everything below 640 px (`sm`), and apply them in three small PRs. Nothing changes at 640 px and wider.

1. **Anything that pops up comes from the bottom.** The bell, the project switcher, the account menu, row "⋯" menus and small dialogs open as a bottom sheet: full width, rounded top, title, close button, rows at least 48 px high, text that wraps, scrolling inside the sheet.
2. **One header row, and it stays on screen.** Logo mark, project switcher, bell, avatar. Account links, theme and Sign out move into the avatar's sheet.
3. **Tables become stacked rows.** The first column is the row's title; the other columns read "Label value" under it. No sideways scrolling, no hidden columns.
4. **Every control is at least 44 px high.**
5. **Tabs are one row** that scrolls sideways; they never wrap to two rows.

Screens are 390×844. "Proposed" is a mock-up built on the real console with sample data; it shows the pattern, not final polish.

## 1. What is wrong today, ranked

| # | Problem | Where | Fix |
|---|---|---|---|
| 1 | The project menu runs off the right edge; long names are cut and the menu sits far from the thumb | header | rule 1 |
| 2 | The bell is a small popover; each notice is cut to one line | header | rule 1 |
| 3 | Tables scroll sideways with no hint: Role, Version and the row actions are off screen; a long host name wraps to six lines and a date to four | Projects, Hosts, Members, org pages, host Access, Processes, Disk usage | rule 3 |
| 4 | The header takes three rows (about 130 px, 15% of the screen) on every page and scrolls away | every page | rule 2 |
| 5 | Controls are too small to hit: buttons and tabs are 28 to 32 px high, selects 32 px, host links 20 px | every page | rule 4 |
| 6 | Row menus and the account menu float mid-screen and repeat the row's name on every item ("Deploy api", "Edit api", …) | Catalog, header | rule 1; the sheet's title carries the name |
| 7 | Small dialogs open in the middle of the screen, where the keyboard covers their buttons | Add member, New project, confirms, Health checks, Rename | rule 1 |
| 8 | Tabs wrap to two rows | project, org, host pages | rule 5 |
| 9 | Env set rows wrap values letter by letter and stack four icons per row | project Settings | rule 3, actions in a "⋯" sheet |
| 10 | Long commands, image names and digests are cut with "…"; the full text is only in a hover tooltip, which a phone does not have | Catalog, Processes | tap the text to see it in full, with Copy |
| 11 | The host page repeats Edge, Alerts and Access under every tab, so Processes and Config files are very long | host page | not in this spec: file separately (it also changes the desktop page) |
| 12 | A tooltip opens by itself when a drawer opens ("Check readiness again") and covers the text | Edit and Deploy drawers | no tooltips on touch |

Already fine on a phone, left alone: the Edit, Deploy and Logs drawers (full screen with a fixed Save/Cancel bar), the charts, the catalog list, form fields (16 px text, so iOS does not zoom).

## 2. Before and proposed

### 2.1 Bell

![Bell](images/console-phone/bell.png)

### 2.2 Project switcher

![Project switcher](images/console-phone/project-switcher.png)

Projects come first (the common switch), organizations second.

### 2.3 Row actions

![Row actions](images/console-phone/row-actions.png)

### 2.4 Header and account

![Account](images/console-phone/account.png)

### 2.5 Tables

![Hosts table](images/console-phone/table-hosts.png)

![Members table](images/console-phone/table-members.png)

### 2.6 Small dialogs

![Dialog](images/console-phone/dialog.png)

## 3. The patterns

### 3.0 The boundary: when a sheet, when a popover

**One rule: the screen's width.** Below 640 px wide (Tailwind `sm`) the phone layout applies; from 640 px up nothing changes. The width decides because the problem is room, not the finger: a tablet or a touch laptop has room for a popover next to its button, and a narrow desktop window has not. The rule lives in one place (the kit's `phone` for components that swap, `max-sm:` classes and one block in `src/app.css` for sizes), so no component picks its own boundary.

| Element | Below 640 px | 640 px and wider |
|---|---|---|
| Menu of actions or places (project switcher, account menu, row "⋯") | bottom sheet | dropdown at its button |
| Bell | bottom sheet | popover at the bell |
| Small dialog (one short form or a confirm) | sheet anchored to the bottom | centred dialog |
| Large editor (Edit, Deploy, Logs, Image versions) | full-screen drawer, as today | side drawer, as today |
| Select (Host, Kind, Role, Lines) | dropdown, as today | dropdown |
| Toast | bottom, as today | bottom |
| Table | stacked rows | table |
| Header | one sticky row | as today |

One thing follows the input instead of the width: **tooltips**. A device that cannot hover (`hover: none`) shows none, whatever its width, because a tooltip there only appears by accident. Text that a line cuts follows the same rule: where there is no tooltip to show it (below 640 px, or a screen that cannot hover) a tap opens it in full with Copy; on a wide screen with a mouse it is unchanged.

How to choose for a new element: if it is a short list to pick from or a short form, it is a sheet on a phone; if it needs the whole screen to work in, it is a full-screen drawer; if it is one value in a form, it stays a select.

### 3.1 Bottom sheet

One shared component, `PhoneSheet`, on the existing `ui/sheet` (`side="bottom"`): at most 85% of the screen height, content scrolls inside, bottom padding follows the phone's safe area, Escape, the close button or a tap outside closes it, and focus returns to the control that opened it. Used by:

- `NotificationsBell`: same list and behaviour; title and detail wrap to two lines each.
- `HeaderNav`: "Switch project". Projects of the current org, New project, All projects, then organizations and New organization.
- The account menu: Connected apps, Open requests, What's new, Desktop notifications, Theme, Sign out.
- `RowMenu`: the sheet is titled with the row ("api", "api on us1"); items drop the repeated name. A blocked item shows its reason under it.
- `FormDialog`, `ConfirmAction` and the other small dialogs: same content, anchored to the bottom.

From 640 px up these stay the popover, dropdown and centred dialog they are today. Selects (Host, Kind, Role, Lines) keep their dropdown in this round.

### 3.2 Header

Below 640 px: logo mark (links to Projects), project switcher, bell, avatar, in one 56 px row that sticks to the top. Signed out, the header keeps the full logo and the theme switch.

### 3.3 Stacked rows

`DataTable` lays each row out as a block below 640 px. Each table names its title column (Processes uses the process name, not the PID). Empty cells are left out. Row actions sit at the end of the row; a row with more than two actions gets a "⋯" sheet instead. The column headers are hidden, so a **Sort** button above the list opens a sheet with the sortable columns. Search and filters stay as they are. The catalog list keeps its own phone layout.

### 3.4 Sizes

Below 640 px buttons, inputs, selects, tabs, theme toggles and icon buttons are at least 44 px high (icon buttons also 44 px wide). Set once in `src/app.css`, not per component.

### 3.5 Tabs

Below 640 px the tabs of a page are Product Kit's bottom tab bar (`AppNav`), as on SKF Cloud's Console: icon over label, one equal column per tab, never scrolling. Up to five tabs all show; past five the bar shows the first four and More, which opens a bottom sheet with the rest. The current tab, or More when the page is in its sheet, has a tinted pill and a bold label. A page with one tab shows no bar. (Joe, 2026-12-29; until then the tabs were one row that scrolled sideways.)

## 4. Work plan

| PR | Content | Problems fixed |
|---|---|---|
| 1 | `PhoneSheet`; bell, project switcher, account sheet, one-row sticky header, 44 px controls, one-row tabs | 1, 2, 4, 5, 8 |
| 2 | Stacked table rows with the Sort sheet; env set rows | 3, 9 |
| 3 | Row "⋯" sheets, small dialogs from the bottom, tap-to-expand for cut text, no tooltips on touch | 6, 7, 10, 12 |

Each PR carries before and after screenshots at 390×844 in light and dark, and updates `console/docs/design.md`. `CHANGELOG.md` has no unreleased section, so each PR body carries the bullet for the release that ships it.

## 5. Acceptance

- At 390×844 no page scrolls sideways and no menu, sheet or dialog leaves the screen.
- Every link, button and field a finger must hit is at least 44 px high, measured by a script on every page.
- Every table shows all its columns and actions without sideways scrolling.
- Keyboard and screen-reader behaviour is unchanged: sheets trap focus, have a title, close on Escape and return focus.
- At 640 px and wider the console looks and behaves as before (existing tests stay green; new tests cover the phone branches).

## 6. Decisions for Joe

1. **Bell: bottom sheet or side drawer?** Recommended: bottom sheet, the same as every other menu, and within thumb reach.
2. **Scope:** all three PRs (recommended), or only PR 1 first.
3. **Host page length (problem 11):** file it as its own item? Recommended: yes.

## 7. Not in scope

Desktop and tablet layouts, new features, the public site, installable-app (PWA) behaviour, swipe gestures (drag to close can come later).

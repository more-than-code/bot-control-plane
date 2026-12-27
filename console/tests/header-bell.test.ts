import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, test } from "node:test";
import { createRawSnippet } from "svelte";
import { render } from "svelte/server";
import type { Notification } from "../src/lib/api-types.ts";
import {
  headerNav,
  mobileOrgItems,
  type NavOrg,
  type NavProject,
} from "../src/lib/header-nav.ts";
import { bellLabel, readBody } from "../src/lib/notifications.ts";
import {
  bellUnread,
  canMarkAll,
  createBell,
  initialBellState,
  type BellState,
} from "../src/lib/notifications-bell.ts";
import {
  parseNotification,
  parseNotificationList,
} from "../src/lib/notification-shape.ts";
import { parseMe, parseProject } from "../src/lib/shape.ts";
import NotificationsBell from "../src/lib/components/NotificationsBell.svelte";
import { bellIcon, bellRows } from "../src/lib/bell-rows.ts";
import ServerCog from "@lucide/svelte/icons/server-cog";
import Sparkles from "@lucide/svelte/icons/sparkles";
import RootLayout from "../src/routes/+layout.svelte";
import {
  envelope,
  installFetch,
  USER,
} from "./harness.ts";
import { setPageUrl, setRouteId } from "./stubs/app-state.ts";

// spec-header-org-project-bell §3 and §6; api-v1 v1.37.

const A = "00000000-0000-4000-8000-0000000000a1";
const B = "00000000-0000-4000-8000-0000000000b1";
const OTHER = "00000000-0000-4000-8000-0000000000c1";
const P1 = "00000000-0000-4000-8000-000000000101";
const P2 = "00000000-0000-4000-8000-000000000102";
const P3 = "00000000-0000-4000-8000-000000000103";
const P9 = "00000000-0000-4000-8000-000000000109";

const ORGS: NavOrg[] = [
  { id: B, name: "Zeta Org", role: "member" },
  { id: A, name: "Alpha Org", role: "owner" },
];
const PROJECTS: NavProject[] = [
  { id: P2, name: "web", org_id: A, org_name: "Alpha Org" },
  { id: P1, name: "api", org_id: A, org_name: "Alpha Org" },
  { id: P3, name: "docs", org_id: B, org_name: "Zeta Org" },
  { id: P9, name: "shared", org_id: OTHER, org_name: "Partner Org" },
];

const nav = (
  path: string,
  orgs = ORGS,
  projects = PROJECTS,
  pageOrgId: string | null = null,
) => headerNav({ path, orgs, projects, pageOrgId });

describe("header model: current org and project", () => {
  test("org owner on a project page: its org with settings, its projects sorted, New project", () => {
    const model = nav(`/projects/${P2}`);
    assert.deepEqual(model.org, { id: A, name: "Alpha Org", menu: true });
    assert.equal(model.projectLabel, "web");
    assert.deepEqual(
      model.projects.map((p) => [p.name, p.current]),
      [
        ["api", false],
        ["web", true],
      ],
    );
    assert.deepEqual(model.orgPage, {
      label: "Organization settings",
      href: `/orgs/${A}?tab=settings`,
    });
    assert.equal(model.createOrgs.length, 1);
  });

  test('org member: "Organization" link and no New project', () => {
    const model = nav(`/projects/${P3}/`);
    assert.deepEqual(model.org, { id: B, name: "Zeta Org", menu: true });
    assert.deepEqual(model.orgPage, {
      label: "Organization",
      href: `/orgs/${B}`,
    });
    assert.equal(model.createOrgs.length, 0);
    assert.deepEqual(
      model.projects.map((p) => p.name),
      ["docs"],
    );
  });

  test("the org menu lists orgs by name, checks the current one, members land on Projects", () => {
    const model = nav(`/projects/${P3}`);
    assert.deepEqual(model.orgs, [
      { id: A, name: "Alpha Org", href: `/orgs/${A}`, current: false },
      {
        id: B,
        name: "Zeta Org",
        href: `/orgs/${B}?tab=projects`,
        current: true,
      },
    ]);
  });

  test("project-only member: the org name as plain text, no org page link, projects of that org", () => {
    const model = nav(`/projects/${P9}`);
    assert.deepEqual(model.org, {
      id: OTHER,
      name: "Partner Org",
      menu: false,
    });
    assert.equal(model.orgPage, null);
    assert.equal(model.createOrgs.length, 0);
    assert.deepEqual(
      model.projects.map((p) => p.name),
      ["shared"],
    );
  });

  test("an older API without org_name: project part only", () => {
    const model = nav(
      `/projects/${P9}`,
      ORGS,
      PROJECTS.map((p) => ({ ...p, org_name: null })),
    );
    assert.equal(model.org, null);
    assert.equal(model.projectLabel, "shared");
  });

  test("a page of no organization: all organizations, every project, and any org the person runs", () => {
    for (const path of ["/projects", "/requests", "/account/sign-in", "/whats-new"]) {
      const model = nav(path);
      assert.equal(model.org, null, path);
      assert.equal(model.allOrgs, true, path);
      assert.equal(model.orgs.some((o) => o.current), false, path);
      assert.equal(model.orgPage, null, path);
      // Each project says whose it is, since names repeat across organizations.
      assert.deepEqual(
        model.projects.map((p) => [p.name, p.orgName]),
        [["api", "Alpha Org"], ["docs", "Zeta Org"], ["shared", "Partner Org"], ["web", "Alpha Org"]],
        path,
      );
      assert.deepEqual(model.createOrgs, [{ id: A, name: "Alpha Org" }], path);
    }
    assert.equal(nav("/projects").projectLabel, "All projects");
    assert.equal(nav("/requests").projectLabel, "Select a project");
  });

  test("a page of no organization: the only org stands for all when every project is in it", () => {
    const only: NavOrg[] = [{ id: A, name: "Alpha Org", role: "owner" }];
    const own = nav("/projects", only, PROJECTS.filter((p) => p.org_id === A));
    assert.deepEqual(own.org, { id: A, name: "Alpha Org", menu: true });
    assert.equal(own.allOrgs, false);
    // A project shared from another organization is in the list, so the header can't name one.
    const shared = nav("/projects", only);
    assert.equal(shared.org, null);
    assert.equal(shared.allOrgs, true);
  });

  test("with an organization open, New project is for that one", () => {
    const orgs: NavOrg[] = [...ORGS, { id: OTHER, name: "Partner Org", role: "admin" }];
    assert.deepEqual(nav(`/orgs/${A}`, orgs).createOrgs, [{ id: A, name: "Alpha Org" }]);
    assert.deepEqual(nav(`/orgs/${B}`, orgs).createOrgs, []);
  });

  test('org page: that org and "Select a project"', () => {
    const model = nav(`/orgs/${B}`);
    assert.equal(model.org?.id, B);
    assert.equal(model.projectLabel, "Select a project");
  });

  test("host page: the org its data names", () => {
    const model = nav(`/hosts/${P1}`, ORGS, PROJECTS, B);
    assert.equal(model.org?.id, B);
    assert.equal(model.projectLabel, "Select a project");
  });

  test("org admin (not owner): settings link and New project", () => {
    const orgs: NavOrg[] = [{ id: A, name: "Alpha Org", role: "admin" }];
    const model = nav(`/projects/${P1}`, orgs);
    assert.deepEqual(model.org, { id: A, name: "Alpha Org", menu: true });
    assert.deepEqual(model.orgPage, {
      label: "Organization settings",
      href: `/orgs/${A}?tab=settings`,
    });
    assert.equal(model.createOrgs.length, 1);
    assert.equal(model.orgs[0].href, `/orgs/${A}`);
  });

  test('/projects/<unknown id>: no current project, no org named, "Select a project"', () => {
    const model = nav("/projects/00000000-0000-4000-8000-00000000dead");
    assert.equal(model.projectId, null);
    assert.equal(model.projectLabel, "Select a project");
    assert.equal(model.org, null);
    assert.equal(
      model.projects.some((p) => p.current),
      false,
    );
  });

  test("/orgs/<id> of an org the caller is not in: no org part, no org page, no New project", () => {
    const model = nav(`/orgs/${OTHER}`);
    assert.equal(model.org, null);
    assert.equal(model.orgPage, null);
    assert.equal(model.createOrgs.length, 0);
    assert.equal(
      model.orgs.some((o) => o.current),
      false,
    );
    assert.equal(model.projectLabel, "Select a project");
  });

  test("host page of an org the caller is not in: no org part", () => {
    const model = nav(`/hosts/${P1}`, ORGS, PROJECTS, null);
    assert.equal(model.org, null);
    assert.equal(model.allOrgs, false);
    assert.equal(model.projectLabel, "Select a project");
  });

  test("phone menu of a project-only member: no org items (so no All projects), the projects only", () => {
    const model = nav(`/projects/${P9}`, [], PROJECTS);
    assert.equal(mobileOrgItems(model), false);
    assert.equal(model.orgPage, null);
    assert.deepEqual(model.org, {
      id: OTHER,
      name: "Partner Org",
      menu: false,
    });
    assert.deepEqual(
      model.projects.map((p) => [p.name, p.current]),
      [["shared", true]],
    );
    // An org member gets the org items first.
    assert.equal(mobileOrgItems(nav(`/projects/${P1}`)), true);
  });

  test("no orgs at all: no org part, every project listed", () => {
    const model = nav("/projects", [], PROJECTS);
    assert.equal(model.org, null);
    assert.equal(model.projects.length, 4);
  });
});

describe("header render", () => {
  const children = createRawSnippet(() => ({ render: () => "<p>child</p>" }));
  const user = { id: USER.id, name: USER.name, email: USER.email, avatarUrl: null };
  const page = (path: string, route: string) => {
    setPageUrl(`http://console.example${path}`);
    setRouteId(route);
    return render(RootLayout, {
      props: {
        children,
        data: {
          user,
          orgs: ORGS,
          projects: PROJECTS.map((p) => ({ ...p, role: "viewer" as const, via: "member" as const, created_at: "2026-10-13T00:00:00Z" })),
          timeZone: "UTC",
          whatsNew: { version: "0.2.39" },
        },
      },
    }).body;
  };

  test('triggers carry "Organization: <name>" and "Project: <name>"; no Projects link or old switcher', () => {
    const html = page(`/projects/${P2}`, "/projects/[id]");
    assert.match(html, /aria-label="Organization: Alpha Org"/);
    assert.match(html, /aria-label="Project: web"/);
    assert.equal(html.includes("Switch organization"), false);
    assert.doesNotMatch(html, /aria-label="Primary"/);
  });

  test('/projects says "All organizations" and names no org the person did not pick', () => {
    const html = page("/projects", "/projects");
    assert.match(html, /aria-label="Organization: All organizations"/);
    assert.match(html, /aria-label="Project: All projects"/);
    assert.equal(html.includes("Organization: Alpha Org"), false);
  });

  test("a project-only member sees the org name as text, not a menu", () => {
    const html = page(`/projects/${P9}`, "/projects/[id]");
    assert.match(
      html,
      /data-org-text[^>]*>\s*<span class="sr-only">Organization:<\/span>\s*Partner Org/,
    );
    assert.equal(
      html.includes('aria-label="Organization: Partner Org"'),
      false,
    );
  });

  test("below sm only the project part shows (the org part and desktop project trigger are hidden)", () => {
    const source = readFileSync(
      new URL("../src/lib/components/HeaderNav.svelte", import.meta.url),
      "utf8",
    );
    assert.match(source, /aria-label=\{orgTriggerName\(orgLabel\)\}/);
    assert.match(
      source,
      /class=\{cn\(trigger, 'hidden sm:inline-flex'\)\} aria-label=\{orgTriggerName/,
    );
    assert.match(source, /triggerId=\{PROJECT_MOBILE_ID\}\s+triggerClass=\{mobileTrigger\}/);
    assert.match(
      source,
      /const mobileTrigger = cn\(trigger, '[^']*\bsm:hidden\b/,
    );
    // The phone trigger opens the "Switch project" sheet: projects first, then the organizations.
    const mobile = source.slice(source.indexOf("triggerId={PROJECT_MOBILE_ID}"));
    assert.match(source, /<PhoneSheet\s+bind:open=\{sheetOpen\}\s+title=\{t\('shell_switch_project'\)\}\s+triggerId=\{PROJECT_MOBILE_ID\}/);
    assert.ok(mobile.indexOf('data-sheet-group="projects"') > 0);
    assert.ok(
      mobile.indexOf('data-sheet-group="projects"') <
        mobile.indexOf('data-sheet-group="orgs"'),
    );
    assert.match(
      source,
      /<NewProject[\s\S]*action="\/projects\?\/create"[\s\S]*showTrigger=\{false\}/,
    );
    assert.match(source, /\{#if nav\.createOrgs\.length > 0\}[\s\S]*t\('shell_new_project'\)/);
  });

  test("the bell sits before the account menu; the theme switch is in the account menu", () => {
    const html = page("/projects", "/projects");
    const bell = html.indexOf('aria-label="Notifications"');
    assert.ok(bell > 0);
    assert.ok(bell < html.indexOf(`aria-label="Account: ${USER.name}"`));
    // The menu content mounts only when it opens, so the header shows no toggle group signed in.
    assert.equal(html.includes('data-slot="theme-switch"'), false);
  });

  test("the account menu gets the account's email as its second line (DD 7gl0)", () => {
    // The kit shows `detail` only once the menu or the phone's sheet opens, so the page's own call is checked.
    const source = readFileSync(new URL("../src/routes/+layout.svelte", import.meta.url), "utf8");
    assert.match(source, /<AccountMenu user=\{\{ \.\.\.data\.user, detail: data\.user\.email \}\}/);
  });

  test("below sm: logo, project trigger, bell and avatar share the kit's one sticky row; only the nav shrinks", () => {
    const html = page(`/projects/${P2}`, "/projects/[id]");
    const header =
      /<header class="([^"]*)" data-slot="app-shell-header"/.exec(html)?.[1] ?? "";
    for (const want of ["flex", "max-sm:sticky", "max-sm:top-0"])
      assert.ok(header.split(" ").includes(want), `${want} in ${header}`);
    assert.match(
      html,
      /<a class="shrink-0 [^"]*max-sm:size-11[^"]*" href="\/projects" aria-label="Deploybot">/,
    );
    assert.match(
      html,
      /<div class="flex min-w-0 items-center gap-x-1" data-slot="app-shell-context"><!--\[0--><nav class="flex min-w-0 [^"]*" aria-label="Organization and project">/,
    );
    // The phone project trigger: takes the room the mark, bell and avatar leave and truncates; 44 px tall.
    const mobile =
      /<button[^>]*id="header-project-mobile"[^>]*>/.exec(html)?.[0] ?? "";
    const cls = /class="([^"]*)"/.exec(mobile)?.[1] ?? "";
    for (const want of [
      "max-w-none",
      "shrink",
      "sm:hidden",
      "max-sm:h-11",
      "min-w-0",
    ])
      assert.ok(cls.split(" ").includes(want), `${want} in ${cls}`);
    assert.equal(cls.split(" ").includes("max-w-48"), false, cls);
    const desktop =
      /<button[^>]*id="header-project"[^>]*>/.exec(html)?.[0] ?? "";
    assert.match(desktop, /class="[^"]*\bmax-w-48\b[^"]*\bmax-sm:h-11\b/);
    assert.match(
      html,
      /<button[^>]*class="[^"]*max-sm:size-11[^"]*"[^>]*aria-label="Notifications"|<button[^>]*aria-label="Notifications"[^>]*class="[^"]*max-sm:size-11/,
    );
  });

  test("signed out the theme switch takes the bell's place; signed in there is none in the header", () => {
    setPageUrl("http://console.example/signin");
    setRouteId("/signin");
    const out = render(RootLayout, {
      props: {
        children,
        data: {
          user: null,
          orgs: [],
          projects: [],
          timeZone: "UTC",
          whatsNew: null,
        },
      },
    }).body;
    assert.match(
      out,
      /<div class="ml-auto flex shrink-0 items-center gap-x-1">(<!--[^>]*-->|\s)*<div data-slot="theme-switch"/,
    );
    assert.equal(
      out.includes("data-popover-trigger"),
      false,
      "no bell when signed out",
    );
    assert.equal(out.includes('aria-label="Account:'), false);
    const signedIn = page("/projects", "/projects");
    assert.equal(signedIn.includes('data-slot="theme-switch"'), false);
  });

  test('menu items: the current org and project carry sr-only "(current)", the check icon is hidden', () => {
    const source = readFileSync(
      new URL("../src/lib/components/HeaderNav.svelte", import.meta.url),
      "utf8",
    );
    assert.match(
      source,
      /<Check aria-hidden="true" class=\{cn\('size-4', org\.current/,
    );
    assert.match(
      source,
      /\{#if org\.current\}<span class="sr-only"> \{t\('shell_current'\)\}<\/span>\{\/if\}/,
    );
    assert.match(
      source,
      /<Check aria-hidden="true" class=\{cn\('size-4', project\.current/,
    );
    assert.match(
      source,
      /\{#if project\.current\}<span class="sr-only"> \{t\('shell_current'\)\}<\/span>\{\/if\}/,
    );
  });

  test("phone sheet: project and org rows are labelled groups, projects first", () => {
    const source = readFileSync(
      new URL("../src/lib/components/HeaderNav.svelte", import.meta.url),
      "utf8",
    );
    const mobile = source.slice(source.indexOf("triggerId={PROJECT_MOBILE_ID}"));
    assert.match(
      mobile,
      /<div role="group" aria-labelledby="switch-projects" data-sheet-group="projects"[^>]*>\s*<p id="switch-projects" class=\{SHEET_HEADING\}>[^<]*t\('shell_projects'\)[^<]*<\/p>/,
    );
    assert.match(
      mobile,
      /\{#if mobileOrgItems\(nav\)\}\s*<div class=\{SHEET_RULE\}><\/div>\s*<div role="group" aria-labelledby="switch-orgs" data-sheet-group="orgs"[^>]*>\s*<p id="switch-orgs" class=\{SHEET_HEADING\}>\{t\('shell_organizations'\)\}<\/p>/,
    );
    // A dialog opens only after the sheet has closed, so focus lands in the dialog and returns to the trigger.
    assert.match(mobile, /onclick=\{\(\) => fromSheet\(\(\) => newProject\(PROJECT_MOBILE_ID\)\)\}/);
    assert.match(mobile, /onclick=\{\(\) => fromSheet\(\(\) => newOrg\(PROJECT_MOBILE_ID\)\)\}/);
    assert.match(source, /onCloseComplete=\{sheetClosed\}/);
  });
});

describe("breadcrumbs move to the header", () => {
  test("the org and project pages have no PageHeader breadcrumbs", () => {
    for (const file of [
      "src/routes/orgs/[id]/+page.svelte",
      "src/routes/projects/[id]/+page.svelte",
    ]) {
      const source = readFileSync(
        new URL(`../${file}`, import.meta.url),
        "utf8",
      );
      assert.equal(source.includes("breadcrumbs="), false, file);
    }
    // The host page keeps its own.
    const host = readFileSync(
      new URL("../src/routes/hosts/[id]/+page.svelte", import.meta.url),
      "utf8",
    );
    assert.match(host, /<Breadcrumbs items=\{crumbs\} \/>/);
  });
});

describe("/v1/me org_name (api-v1 v1.37 item 4)", () => {
  const raw = {
    id: P9,
    name: "shared",
    slug: "shared",
    role: "viewer",
    created_at: "2026-11-19T00:00:00Z",
    org_id: OTHER,
    via: "member",
  };
  test("parsed when present; missing, empty or odd is null, and the project stays", () => {
    assert.equal(
      parseProject({ ...raw, org_name: "Partner Org" })?.org_name,
      "Partner Org",
    );
    assert.equal(parseProject(raw)?.org_name, null);
    assert.equal(parseProject({ ...raw, org_name: "" })?.org_name, null);
    assert.equal(parseProject({ ...raw, org_name: 42 })?.org_name, null);
    const me = parseMe({
      user: USER,
      projects: [{ ...raw, org_name: "Partner Org" }],
      orgs: [],
    });
    assert.equal(me?.projects[0].org_name, "Partner Org");
  });
});

const ITEMS: Notification[] = [
  {
    key: "release:0.2.40",
    kind: "release",
    title: "Deploybot v0.2.40 is out",
    detail: "A bell.",
    href: "/whats-new#v0.2.40",
    at: "2026-11-19T00:00:00Z",
    read: false,
    // What the parser makes of a release with no date_only (an API before v1.57).
    date_only: true,
  },
  {
    key: `host_update:${P1}:0.2.10`,
    kind: "host_update",
    title: "Update available on pi1",
    detail: "bot-agent 0.2.10 (this host: 0.2.9)",
    href: `/hosts/${P1}`,
    at: "2026-11-18T00:00:00Z",
    read: true,
  },
];

describe("bell", () => {
  test("accessible name from the unread count", () => {
    assert.equal(bellLabel(2), "Notifications, 2 unread");
    assert.equal(bellLabel(0), "Notifications");
    assert.equal(bellLabel(null), "Notifications");
  });

  test("the dot shows only while something is unread and the list loaded", () => {
    const html = (initial: {
      list: { items: Notification[]; unread: number } | null;
      failed: boolean;
    }) => render(NotificationsBell, { props: { initial } }).body;
    const unread = html({ list: { items: ITEMS, unread: 1 }, failed: false });
    assert.match(unread, /aria-label="Notifications, 1 unread"/);
    assert.equal(unread.includes("data-bell-dot"), true);
    const none = html({
      list: { items: ITEMS.map((i) => ({ ...i, read: true })), unread: 0 },
      failed: false,
    });
    assert.match(none, /aria-label="Notifications"/);
    assert.equal(none.includes("data-bell-dot"), false);
    const failed = html({ list: null, failed: true });
    assert.equal(failed.includes("data-bell-dot"), false);
    assert.match(failed, /aria-label="Notifications"/);
  });

  test("rows: newest first as sent, unread marked, icon by kind", () => {
    // The kit's NotificationsBell draws the rows, the empty, loading and error lines, the popover title and the
    // focus after Mark all read (product-kit web/notifications-bell tests); Deploybot builds the rows.
    const rows = bellRows(ITEMS, "UTC");
    assert.deepEqual(
      rows.map((r) => [r.key, r.title, r.unread, r.href]),
      ITEMS.map((i) => [i.key, i.title, !i.read, i.href]),
    );
    assert.equal(rows[1].detail, "bot-agent 0.2.10 (this host: 0.2.9)");
    assert.equal(rows[0].at, "2026-11-19T00:00:00Z");
    assert.deepEqual(ITEMS.map(bellIcon), [Sparkles, ServerCog]);
    assert.equal(bellRows([{ ...ITEMS[0], detail: "" }])[0].detail, undefined);
  });

  test("the bell passes its state to the kit view", () => {
    const source = readFileSync(
      new URL(
        "../src/lib/components/NotificationsBell.svelte",
        import.meta.url,
      ),
      "utf8",
    );
    assert.match(source, /<KitBell\s+\{rows\}\s+bind:open/);
    assert.match(source, /loadError=\{bell\.loadFailed \? t\('bell_load_failed'\) : undefined\}/);
    assert.match(source, /markError=\{bell\.markFailed \? t\('bell_mark_failed'\) : undefined\}/);
    assert.match(source, /marking=\{bell\.marking\}/);
    assert.match(source, /onmarkall=\{\(\) => controller\.markAll\(\)\}/);
    assert.match(source, /label=\{\(\) => bellLabel\(unread, needAction\)\}/);
    // A row click marks the row read, then goes (the kit closes the bell first); without onopen the kit would only follow the link.
    assert.match(source, /onopen=\{\(row\) => openRow\(row\.key\)\}/);
    assert.match(source, /function openRow\(key: string\): void \{[\s\S]*?controller\.openItem\(item,/);
    assert.match(source, /onOpenChange=\{\(next\) => void controller\.openChanged\(next\)\}/);
    assert.match(source, /\{#snippet icon\(row\)\}[\s\S]*?bellIcon\(item\)[\s\S]*?<Icon \/>/);
    assert.match(source, /href="\/whats-new"/);
    assert.doesNotMatch(source, /BOT_API_URL|\/v1\//);
  });
});

/** A stub fetch for the bell: each call is recorded and answered by `answer`. */
function bellHarness(
  answer: (call: {
    method: string;
    body: string | null;
  }) => Response | Promise<Response>,
) {
  const calls: { url: string; method: string; body: string | null }[] = [];
  const events: string[] = [];
  let state: BellState = initialBellState();
  const bell = createBell({
    fetch: async (input, init) => {
      const call = {
        url: input,
        method: init?.method ?? "GET",
        body: typeof init?.body === "string" ? init.body : null,
      };
      calls.push(call);
      events.push(`${call.method} ${call.body ?? ""}`.trim());
      return answer(call);
    },
    goto: async (href) => {
      events.push(`goto ${href}`);
    },
    update: (next) => {
      state = next;
    },
  });
  return { bell, calls, events, state: () => state };
}

// The API's envelope (api-v1 v1.37): the bell reads /v1 through $lib/api (spec-console-embedded §9 PR 6b).
const listResponse = (items: Notification[]) =>
  new Response(
    JSON.stringify({ code: "ok", msg: "", payload: { items, unread: items.filter((i) => !i.read).length } }),
    { status: 200 },
  );
const noContent = () =>
  new Response(JSON.stringify({ code: "ok", msg: "", payload: null }), { status: 200 });

describe("bell behaviour (stub fetch and goto)", () => {
  test("the list is fetched after mount (start) and again on open, never on close", async () => {
    const h = bellHarness(() => listResponse(ITEMS));
    assert.equal(h.calls.length, 0);
    await h.bell.start();
    assert.equal(h.calls.length, 1);
    assert.equal(h.calls[0].url, "/v1/me/notifications");
    assert.equal(h.state().list?.unread, 1);
    await h.bell.openChanged(true);
    assert.equal(h.calls.length, 2);
    await h.bell.openChanged(false);
    assert.equal(h.calls.length, 2);
    assert.equal(
      h.calls.every((c) => c.method === "GET"),
      true,
      "opening marks nothing",
    );
    const source = readFileSync(
      new URL(
        "../src/lib/components/NotificationsBell.svelte",
        import.meta.url,
      ),
      "utf8",
    );
    assert.match(source, /onMount\(\(\) => \{\s*void controller\.start\(\);/);
    assert.match(
      source,
      /onOpenChange=\{\(next\) => void controller\.openChanged\(next\)\}/,
    );
  });

  test("an initial failed fetch renders the error line and no dot", async () => {
    const h = bellHarness(() => new Response("{}", { status: 503 }));
    await h.bell.start();
    assert.deepEqual(h.state(), {
      list: null,
      loadFailed: true,
      marking: false,
      markFailed: false,
    });
    assert.equal(bellUnread(h.state()), null);
    const bellHtml = render(NotificationsBell, {
      props: { initial: { list: null, failed: true } },
    }).body;
    assert.equal(bellHtml.includes("data-bell-dot"), false);
  });

  test("a failed refresh keeps the last good list", async () => {
    let fail = false;
    const h = bellHarness(() =>
      fail ? Promise.reject(new Error("down")) : listResponse(ITEMS),
    );
    await h.bell.start();
    fail = true;
    await h.bell.refresh();
    assert.equal(h.state().loadFailed, true);
    assert.deepEqual(h.state().list?.items, ITEMS);
    assert.equal(bellUnread(h.state()), 1);
    fail = false;
    await h.bell.refresh();
    assert.equal(h.state().loadFailed, false);
  });

  test("a stale response is ignored", async () => {
    const resolvers: ((r: Response) => void)[] = [];
    const h = bellHarness(
      () => new Promise<Response>((resolve) => resolvers.push(resolve)),
    );
    const first = h.bell.refresh();
    const second = h.bell.refresh();
    resolvers[1](listResponse([ITEMS[1]]));
    await second;
    resolvers[0](listResponse(ITEMS));
    await first;
    assert.deepEqual(h.state().list?.items, [ITEMS[1]]);
  });

  test("a row click POSTs the read mark before goto, then refreshes", async () => {
    const h = bellHarness((call) =>
      call.method === "POST" ? noContent() : listResponse(ITEMS),
    );
    let closed = false;
    await h.bell.openItem(ITEMS[0], () => (closed = true));
    assert.equal(closed, true);
    assert.deepEqual(h.events.slice(0, 2), [
      'POST {"keys":["release:0.2.40"]}',
      "goto /whats-new#v0.2.40",
    ]);
    // A read row navigates without a POST.
    const read = bellHarness(() => listResponse(ITEMS));
    await read.bell.openItem(ITEMS[1], () => {});
    assert.equal(read.events[0], `goto /hosts/${P1}`);
  });

  test("a failed row mark still navigates and sets the inline error", async () => {
    const h = bellHarness((call) =>
      call.method === "POST"
        ? new Response(null, { status: 503 })
        : listResponse(ITEMS),
    );
    await h.bell.openItem(ITEMS[0], () => {});
    assert.equal(h.state().markFailed, true);
    assert.equal(h.events[1], "goto /whats-new#v0.2.40");
    // Opening again clears it.
    await h.bell.openChanged(true);
    assert.equal(h.state().markFailed, false);
  });

  test("Mark all read POSTs {all:true} and refreshes; it is off while running and when nothing is unread", async () => {
    let release: (() => void) | null = null;
    let allRead = false;
    const h = bellHarness((call) => {
      if (call.method === "POST") {
        return new Promise<Response>((resolve) => {
          release = () => {
            allRead = true;
            resolve(noContent());
          };
        });
      }
      return listResponse(
        allRead ? ITEMS.map((i) => ({ ...i, read: true })) : ITEMS,
      );
    });
    await h.bell.start();
    assert.equal(canMarkAll(h.state()), true);
    const running = h.bell.markAll();
    assert.equal(h.state().marking, true);
    assert.equal(canMarkAll(h.state()), false);
    await h.bell.markAll(); // ignored while running
    assert.equal(h.calls.filter((c) => c.method === "POST").length, 1);
    (release as unknown as () => void)();
    await running;
    assert.deepEqual(h.events.slice(1, 3), ['POST {"all":true}', "GET"]);
    assert.equal(h.state().list?.unread, 0);
    assert.equal(canMarkAll(h.state()), false);
    const before = h.calls.length;
    await h.bell.markAll();
    assert.equal(h.calls.length, before, "nothing unread: no POST");
    const source = readFileSync(
      new URL(
        "../src/lib/components/NotificationsBell.svelte",
        import.meta.url,
      ),
      "utf8",
    );
    assert.match(source, /marking=\{bell\.marking\}/);
    assert.match(source, /markError=\{bell\.markFailed \? t\('bell_mark_failed'\) : undefined\}/);
  });

  test("a failed Mark all read shows the inline error and does not refresh", async () => {
    const h = bellHarness((call) =>
      call.method === "POST"
        ? Promise.reject(new Error("down"))
        : listResponse(ITEMS),
    );
    await h.bell.start();
    await h.bell.markAll();
    assert.equal(h.state().markFailed, true);
    assert.equal(h.state().marking, false);
    assert.equal(h.calls.length, 2);
    assert.equal(readBody(["k"]), '{"keys":["k"]}');
  });
});

describe("notification parsing (api-v1 v1.37 item 1)", () => {
  test("a bad item is left out and unread is recounted", () => {
    const list = parseNotificationList({
      items: [
        ITEMS[0],
        { ...ITEMS[1], href: "https://evil.example/" },
        { ...ITEMS[1], href: "//evil" },
        { ...ITEMS[1], kind: "other" },
        ITEMS[1],
      ],
      unread: 99,
    });
    assert.deepEqual(list, { items: [ITEMS[0], ITEMS[1]], unread: 1 });
    assert.equal(parseNotification({ ...ITEMS[0], read: "no" }), null);
    assert.equal(parseNotificationList({}), null);
  });
});

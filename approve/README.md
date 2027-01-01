# The approval page

`https://approve.deploybot.dev`: where a person reads the terms of an SSH session, of a terminal that the person types in, of turning SSH access to a host on again, or of one command on the server that runs Deploybot itself, and approves it with a passkey that is used for nothing else. Why it is a site of its own: `docs/spec-ssh-relay.md`, "The approval page".

`site/` is the whole site: plain files with no build and no packages, so what is in this folder is what a browser runs. Its small look is its own for that reason; the colours and the "High" mark follow the console.

| File | What it does |
|---|---|
| `index.html`, `approve.js` | Shows the terms after the `#` of the link and signs exactly those |
| `passkey.html`, `passkey.js`, `make-passkey.js`, `passkey-data.js` | Makes a passkey, with the name the person types and the date, and shows its entry for the relay's file and its short fingerprint. The name goes only to the person's device. A passkey made earlier keeps its name; some password managers let the person change it |
| `relay-setup.html`, `relay-setup.js`, `setup-text.js` | The setup page (below): the passkey, the two commands and a host's block |
| `host-block.js` | `relay/scripts/host-setup.sh` as a file of the site. After a change to that script run `node approve/tests/make-host-block.mjs`; a test compares the two |
| `terms.js` | Reads the four kinds of terms as `relay/wire` does, tested with the same examples; a mix of them is refused |
| `second-look.js` | Names what in a command deserves a second look. It is a hint and stops nothing |
| `words.js` | The texts in English, Simplified and Traditional Chinese |
| `_headers` | The security headers, read by Cloudflare Pages |
| `404.html` | Without it Cloudflare Pages answers every path with the first page |

**In:** `/#<base64url of the terms>`, from the console. **Out:** `https://console.deploybot.dev/host-session/<session>#<base64url of {"terms","answer"}>`, the body of `POST /v1/host-sessions/{id}/approve`, also for a terminal (`docs/spec-ssh-terminal.md`); for turning a host on, `https://console.deploybot.dev/hosts/<host>?tab=ssh#…`, the body of `POST /v1/hosts/{id}/ssh-access/on` (`docs/spec-ssh-turn-on.md`); for a command, `https://console.deploybot.dev/host-command/<request>#…`, the body of `POST /v1/host-commands/{id}/approve` (`docs/spec-ssh-own-server.md`). The page shows the whole command with line numbers before its button. The terms decide which one it is and what the page shows. The approval page goes to no other address.

## The setup page

It belongs to the guide of `docs/spec-ssh-relay-setup.md`. Its commands run the script of the release that `RELEASE` in `setup-text.js` names; without one the page only says that it is not open yet.

`/relay-setup` is where a person takes every command for a relay of their own. It shows the commands that download the setup script of one release, check its SHA-256 and run it (`make`, `start`), and the block that lets the relay into a host. A link can name a part of the page (`#create`, `#start`) or a host's id (`#host=…`); a link with anything else is refused. The relay's address and key come only from the line `deploybot-relay:…` that `make` prints and the person pastes. That line and the passkey's entry stay in the browser's storage, so that a person can leave the page and come back; neither is secret. A line of another relay does not replace the kept one until the person presses **Use this relay**. **Go on in the console** opens `https://console.deploybot.dev/relay-setup#deploybot-relay:…`.

To move the page to another release, set `RELEASE` to its version and the SHA-256 of its `relay-setup.sh`, in a pull request of its own. It is needed only when the script or the relay's program changed. The pull request can go into that same release, because the script comes out equal each time it is built with the Go version in `go.mod`: build the relay's program as `scripts/release-bundle.sh` does, then `go run ./relay/scripts/setup vX.Y.Z <SHA-256 of the program> | sha256sum`. Either way, compare it with the release's page on GitHub before the site is published.

## Tests

`node --test approve/tests/site.test.mjs` (part of the `go` check).

## Publishing

It is a Cloudflare Pages project of its own on this repository: production branch `main`, no build command, output folder `approve/site`, automatic deployments off for production and for previews. The person creates the project, sets its address and publishes each change in Cloudflare, after reading what changed in `approve/site`. No session does.

Each script and style is asked for with `?v=` and a short name of them all, so a browser that kept files of an earlier publish never mixes them with the new ones. After a change to any of them, `RELEASE` included, run `node approve/tests/stamp.mjs`; a test compares.

The scripts are allowed by their full address in `_headers`, so at another address, such as the project's own at Cloudflare, the page only says where it works. A new script needs its line there.

The zone must add nothing to its pages: `no-transform` in `_headers` keeps Cloudflare from adding its analytics script. After publishing, look at the page's source in the browser: it holds only what `index.html` has.

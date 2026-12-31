# The approval page

`https://approve.deploybot.dev`: where a person reads the terms of an SSH session, of a terminal that the person types in, of turning SSH access to a host on again, or of one command on the server that runs Deploybot itself, and approves it with a passkey that is used for nothing else. Why it is a site of its own: `docs/spec-ssh-relay.md`, "The approval page".

`site/` is the whole site: plain files with no build and no packages, so what is in this folder is what a browser runs. Its small look is its own for that reason; the colours and the "High" mark follow the console.

| File | What it does |
|---|---|
| `index.html`, `approve.js` | Shows the terms after the `#` of the link and signs exactly those |
| `passkey.html`, `passkey.js`, `passkey-data.js` | Makes a passkey and shows its entry for the relay's file and its short fingerprint |
| `terms.js` | Reads the four kinds of terms as `relay/wire` does, tested with the same examples; a mix of them is refused |
| `second-look.js` | Names what in a command deserves a second look. It is a hint and stops nothing |
| `words.js` | The texts in English, Simplified and Traditional Chinese |
| `_headers` | The security headers, read by Cloudflare Pages |
| `404.html` | Without it Cloudflare Pages answers every path with the first page |

**In:** `/#<base64url of the terms>`, from the console. **Out:** `https://console.deploybot.dev/host-session/<session>#<base64url of {"terms","answer"}>`, the body of `POST /v1/host-sessions/{id}/approve`, also for a terminal (`docs/spec-ssh-terminal.md`); for turning a host on, `https://console.deploybot.dev/hosts/<host>?tab=ssh#…`, the body of `POST /v1/hosts/{id}/ssh-access/on` (`docs/spec-ssh-turn-on.md`); for a command, `https://console.deploybot.dev/host-command/<request>#…`, the body of `POST /v1/host-commands/{id}/approve` (`docs/spec-ssh-own-server.md`). The page shows the whole command with line numbers before its button. The terms decide which one it is and what the page shows. It goes to no other address.

Tests: `node --test approve/tests/site.test.mjs` (part of the `go` check).

## Publishing

It is a Cloudflare Pages project of its own on this repository: production branch `main`, no build command, output folder `approve/site`, automatic deployments off for production and for previews. The person creates the project, sets its address and publishes each change in Cloudflare, after reading what changed in `approve/site`. No session does.

The scripts are allowed by their full address in `_headers`, so at another address, such as the project's own at Cloudflare, the page only says where it works. A new script needs its line there.

The zone must add nothing to its pages: `no-transform` in `_headers` keeps Cloudflare from adding its analytics script. After publishing, look at the page's source in the browser: it holds only what `index.html` has.

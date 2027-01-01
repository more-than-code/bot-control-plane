# How SSH access is protected

> **Who can use it today.** SSH sessions are released, in their first version: only the owner of the hosted service at deploybot.dev can set up a relay, for hosts of their own organizations. A step-by-step guide for a relay of an organization's own is built ([spec-ssh-relay-setup.md](spec-ssh-relay-setup.md)), but it is not open to other accounts yet. A Deploybot server that you run yourself can't use them without a change to the code either, because the approval page sends its answer only to console.deploybot.dev. The design is [spec-ssh-relay.md](spec-ssh-relay.md); where the two differ, the spec is right.

Some work on a host needs a command line: a program installed by hand, a firewall rule, an agent that does not start. Deploybot lets an AI agent do that work in a short SSH session that a person approves. The agent never holds a key to the host.

## In short

- **Every session needs your yes**, given with your passkey, for one host, one reason and one length of time.
- **There is no SSH key to steal.** Each session gets a new key that exists only in memory, with a certificate that can start a login for about two minutes.
- **Two checks, in two places.** The relay asks "did the person allow this?" The host asks "is this certificate from the key I trust, for me, and still valid?" Both must pass before a command runs.
- **You can watch and stop it.** You see each command and its output as it runs, and **End now** ends the session.

## Who does what

| Part | What it does | What it cannot do alone |
|---|---|---|
| AI agent | Asks for a session, then sends commands | Approve a session, or log in to a host |
| Deploybot server | Passes messages, checks roles, keeps the log | Start a session: it can neither make your approval nor sign a certificate |
| Approval page (`approve.deploybot.dev`) | Shows the request and asks for your passkey. The Deploybot server does not serve it | Approve without you |
| Your device | Keeps the passkey and signs your yes | |
| Relay | Checks your yes, then connects to the host. Nothing can connect in to it | Take the signing key out of the key service, or log in to a host that was not set up for it |
| Key service, run by a cloud provider | Keeps the signing key and signs certificates | Hand the key out |
| Host | Checks the certificate, and stops everything at the end time | |

So someone who takes over the Deploybot server still cannot start a session without you. While a session is open, its commands go through that server, so approve only the time you need.

## The two key pairs

A key pair is two keys made together. What the private half signs, only its public half can confirm, and nobody can work out the private half from the public one.

| | Your passkey | The signing key |
|---|---|---|
| Private half | In your device or password manager | In the key service; it cannot be exported |
| Public half | In the relay's own file | On each host |
| Signs | Your yes to one session, or to turning a host on again | The short login certificate |
| Checked by | The relay | The host |

The passkey for SSH sessions is made on the approval page and used for nothing else. It is not the one you use in the console: a passkey belongs to one web address.

## One session, step by step

```mermaid
sequenceDiagram
  participant A as AI agent
  participant D as Deploybot server
  participant Y as You, on the approval page
  participant R as Relay
  participant K as Key service
  participant H as Host
  A->>D: asks for a session: host, reason, minutes
  D-->>A: link and code
  A-->>Y: sends you the link
  Y->>Y: read the request, use your passkey
  Y-->>R: your signed yes, passed on by Deploybot
  R->>R: checks it with your public key
  R->>H: is this the host I know?
  R->>K: sign a certificate for this host
  K-->>R: certificate, two minutes to log in
  R->>H: logs in once
  loop until the session ends
    A->>H: command, through Deploybot and the relay
    H-->>A: output, saved secrets masked
  end
```

1. **The agent asks.** It names the host, the reason and the length: 30 minutes by default, from 15 minutes to 2 hours. You get a link, and a code that must match the one in your chat.
2. **You approve.** The link leads to the approval page. It shows the host, its address, the length, the reason and who asks. Your device makes its signature over exactly that text. Your face or fingerprint never leaves the device.
3. **The relay checks.** It works out for itself what your passkey should have signed. If one letter of the request was changed, the check fails. Each approval contains a one-time number that the relay made less than 5 minutes ago, so an old approval cannot be used again.
4. **The host is checked.** The relay compares the host's own SSH key with the one it knows. If it differs, nothing is signed.
5. **The certificate is signed.** It is good for this host, from the relay's address, for the next two minutes. The relay logs in once and keeps that connection.
6. **The agent works.** It can run any command as root on that host. Each command appears on the session's page.
7. **The session ends** at its end time, when you or the agent ends it, or about half a minute after a connection is lost. The host itself stops the session's commands and everything they started, so this does not depend on the relay.

## What the host enforces itself

The setup is one block that you run on the host as root. From then on the host:

- trusts the signing key for one user, `deploybot-relay`, and for no other login;
- accepts only certificates made for this host, and only from the relay's address;
- gives that user no password, no forwarding and no other keys.

A second block takes all of it away again.

## A terminal you type in yourself

You can also open a terminal on a host from its page in the console and type in it. No agent asks for it, sees it or can end it.

- **The same yes.** The approval page shows the host and the length, and your passkey signs exactly that. The relay checks it, as for an agent's session.
- **One browser tab.** Only the tab in which you pressed **Open terminal** can use it. Any other tab, and any other owner or admin, can only see that it is open, and end it.
- **It ends** at its end time, with `exit`, with **End now**, when you sign out, and some minutes after the page is gone. The host stops what still runs.
- **Nothing you type or see is stored**, only that a terminal was open. It passes through Deploybot's server and the network service in front of it, so don't type passwords of other systems there.

## Deploybot's own server

> **Released, not in use yet:** it needs a setup of its own first ([relay.md](relay.md), "Deploybot's own server").

The server that runs Deploybot itself takes no session. An agent asks there for **one command at a time**, and the approval holds for that command only.

- **You approve the words that run.** The approval page shows the whole command, and your passkey signs exactly that text. The relay checks it, and then the server checks it again itself, with your public key in a file of its own.
- **The command has no internet**, unless the request says so and you see it on the approval page.
- **You read the output first.** The agent learns nothing until you send the result to it, with a passkey again, or delete it. An output that nobody decides on is deleted after a set time. Values that Deploybot has saved as secrets are masked, and characters you could not see are written out.
- **What protects the server is compared** before and after each command, and you see what is different.

The design is in [spec-ssh-own-server.md](spec-ssh-own-server.md).

## What leaves a trace

- **In Deploybot:** who asked, who approved, why, when, how it ended, and every command with its output; of a very long output, the start and the end. Commands and output are deleted after a set time (90 days unless the server's owner changes it). Values that Deploybot has saved as secrets are masked, as far as it can recognize them.
- **Outside Deploybot:** the key service records every signature, and an email to the owner follows, within the limits of the mail service. The record is the complete one. The relay writes the start and end of each session to a log of its own.

## What stays with you

- **Read the request before you approve.** Approve only when the code matches your chat and the reason makes sense. During the session the agent can run anything on that host, and what it changes stays afterwards.
- **Keep the device with your passkey locked.** The approval is only as safe as that device and the account that syncs the passkey.
- **Turn access off where you no longer need it.** Each host's page has a tab, SSH, with **Turn off**. It works at once in Deploybot and on the relay; run the removal block on the host as well if it no longer needs the relay, so that the host stops trusting the key. **Turn on again** on the same page takes your approval passkey, which the relay checks itself, so nobody turns a host on through Deploybot alone. Adding a host still takes a new file on the relay's server.
- **If you lose a device with that passkey,** Turn off alone is not enough. Switch the relay's server off, then put a file without that passkey on it.
- **Stop everything without Deploybot:** switch the relay's server off and disable the signing key in the key service.

## More

- The setup guide: [relay.md](relay.md).
- The full design, with every check and limit: [spec-ssh-relay.md](spec-ssh-relay.md).
- Passkeys on projects, and how to get back in: [spec-protected-projects.md](spec-protected-projects.md) and [deploybot.dev/docs/security](https://deploybot.dev/docs/security).

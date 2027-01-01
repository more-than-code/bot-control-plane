# The part of relay-setup.sh that reads and checks values. It runs nothing and
# talks to nobody: it works on the files in the folder of its first argument.
import base64, hashlib, ipaddress, json, os, pickle, re, secrets, select, sys, termios, uuid

API = "https://api.deploybot.dev"
APPROVE = "approve.deploybot.dev"  # the approval page's host
work, command, *args = sys.argv[1:]


def path(name):
    return os.path.join(work, name)


def read(name):
    with open(path(name + ".json")) as f:
        return json.load(f)


def write(name, value):
    with open(path(name + ".json"), "w") as f:
        json.dump(value, f)


def fail(text):
    print(text, file=sys.stderr)
    sys.exit(1)


def plain(text):
    """The text with everything outside plain ASCII spelled out."""
    return json.dumps(text)[1:-1]


def unbase64(text):
    if not re.fullmatch(r"[A-Za-z0-9_-]+", text):
        raise ValueError
    return base64.urlsafe_b64decode(text + "=" * (-len(text) % 4))


def fingerprint(data):
    return "SHA256:" + base64.b64encode(hashlib.sha256(data).digest()).decode().rstrip("=")


def ssh_key(text):
    """The bytes of an ssh-ed25519 public key without a comment, or None."""
    head = b"\0\0\0\x0bssh-ed25519\0\0\0\x20"
    kind, _, body = text.partition(" ")
    try:
        blob = base64.b64decode(body, validate=True)
    except ValueError:
        return None
    ok = kind == "ssh-ed25519" and len(blob) == 51 and blob.startswith(head) and base64.b64encode(blob).decode() == body
    return blob if ok else None


def exactly(value, fields):
    return isinstance(value, dict) and set(value) == set(fields) and all(isinstance(value[f], t) for f, t in fields.items())


def packed(text, prefix):
    """The value of a line such as deploybot-host:..., or None."""
    if not text.startswith(prefix):
        return None
    try:
        return json.loads(unbase64(text[len(prefix):]))
    except (ValueError, RecursionError):
        return None


def pack(prefix, value):
    return prefix + base64.urlsafe_b64encode(json.dumps(value, separators=(",", ":")).encode()).decode().rstrip("=")


# The terminal. A pasted text must stay an answer: nothing in it may stop this
# script, and nothing of it may be left for the shell that comes after it.
TERMINAL = os.isatty(0)
QUIET = 1.0 if TERMINAL else 0.1  # seconds without input after which a paste is over
JOINED = 0.1  # seconds in which the next line still belongs to the answer
LONGEST = 100_000  # characters of an answer; one argument of a program holds 128 KiB
ESCAPE = re.compile(rb"\x1b(?:\[[0-?]*[ -/]*[@-~]|O.|.)?", re.S)  # what the arrow keys send, for example


def arrived(wait=None):
    """What was typed or pasted: b"" when nothing came in time, None at the end."""
    if wait is not None and not select.select([0], [], [], wait)[0]:
        return b""
    try:
        return os.read(0, 65536) or None
    except OSError:
        return None


def until_quiet():
    while arrived(QUIET):
        pass


def take_terminal():
    """No signal characters, no lines of at most 4096 characters, no echo."""
    was = termios.tcgetattr(0)
    with open(path("terminal"), "wb") as f:
        pickle.dump(was, f)
    now = termios.tcgetattr(0)
    now[0] &= ~termios.IXON
    now[3] &= ~(termios.ISIG | termios.ICANON | termios.ECHO | termios.IEXTEN)
    now[6][termios.VMIN], now[6][termios.VTIME] = 1, 0
    termios.tcsetattr(0, termios.TCSADRAIN, now)


def give_terminal():
    until_quiet()
    with open(path("terminal"), "rb") as f:
        termios.tcsetattr(0, termios.TCSAFLUSH, pickle.load(f))


def show(text):
    print(text, end="", file=sys.stderr, flush=True)


def ask(question):
    """Prints one answer without its spaces and line breaks. A terminal may break
    a long line that is copied from it, so what follows a line at once belongs
    to the same answer. What was typed before the question is thrown away."""
    until_quiet()
    show(f"\n{question}\n> ")
    answer, ended = [], False
    while data := arrived(JOINED if ended else None):
        shown = ""
        for byte in ESCAPE.sub(b"", data):
            if byte in (3, 4):  # Ctrl-C, Ctrl-D
                fail("\nStopped: you pressed Ctrl-C. Nothing more was changed.")
            if byte in (10, 13):
                ended = True
            elif byte in (8, 127):
                if answer:
                    answer.pop()
                    shown += "\b \b"
            elif 32 <= byte < 127:
                answer.append(chr(byte))
                shown += chr(byte)
        if TERMINAL:
            show(shown)
    if data is None and not answer and not ended:
        fail("Stopped: no answer. Nothing more was changed.")
    if TERMINAL:
        show("\n")
    print("".join(answer).replace(" ", "")[:LONGEST])


# Passkeys: the two kinds that the approval page makes, ES256 and RS256.
COSE = re.compile(r"a5010203262001215820[0-9a-f]{64}225820[0-9a-f]{64}|a401030339010020590100[0-9a-f]{512}2143010001")


def passkeys():
    return read("passkeys") if os.path.exists(path("passkeys.json")) else []


def add_passkey(text):
    try:
        entry = json.loads(text)
        ok = exactly(entry, {"id": str, "key": str}) and 0 < len(unbase64(entry["id"])) < 1024 and COSE.fullmatch(unbase64(entry["key"]).hex())
    except (ValueError, RecursionError):
        ok = False
    if not ok:
        fail('That is not a passkey\'s entry. It looks like {"id":"...","key":"..."}. Copy it again.')
    have = passkeys()
    if any(p["id"] == entry["id"] for p in have):
        fail("This passkey is there already.")
    write("passkeys", have + [entry])
    print("Passkey", fingerprint(unbase64(entry["key"])))


def list_passkeys():
    for i, p in enumerate(passkeys(), 1):
        print(f"  {i}  {fingerprint(unbase64(p['key']))}")


# What the server holds now.
def metadata(server):
    return {i["key"]: i.get("value", "") for i in server.get("metadata", {}).get("items", [])}


FILE = re.compile(r"\nRELAY_FILE=\$\(cat <<'END_OF_FILE'\n(.*?)\nEND_OF_FILE\n\)\n", re.S)


def current():
    """The relay's file and its program's release, or None before the first start."""
    script = metadata(read("servers")[0]).get("startup-script")
    if not script:
        return None, None
    file, version = FILE.search(script), re.search(r"^VERSION='(v[0-9]+\.[0-9]+\.[0-9]+)'$", script, re.M)
    if not file or not version:
        fail("Stopped: the server has a start script that this one did not write.")
    return json.loads(file[1]), version[1]


def check(owner, number, account, address, name):
    wrong = []

    def want(ok, text):
        if not ok:
            wrong.append(text)

    def grants(policy):
        return {(b["role"], m) for b in policy.get("bindings", []) for m in b["members"]}

    def googles_own(role, member):
        if member == f"serviceAccount:{number}@cloudservices.gserviceaccount.com":
            return role == "roles/editor"
        # Google's agents live in projects of Google's own, whose names nobody else can take.
        agent = re.fullmatch(rf"serviceAccount:service-{number}@(compute-system|gcp-sa-[a-z0-9-]+)\.iam\.gserviceaccount\.com", member)
        return bool(agent and re.fullmatch(r"roles/[A-Za-z.]+[sS]erviceAgent", role))

    default = f"{number}-compute@developer.gserviceaccount.com"
    accounts = {a["email"]: a.get("disabled", False) for a in read("accounts")}
    want(accounts.get(default, True) is True, "Google's default account is not switched off")
    want(accounts.get(account) is False, "the relay's account is missing or switched off")
    others = sorted(set(accounts) - {default, account})
    want(not others, f"other service accounts: {others}")
    want(grants(read("account")) == set(), "somebody has a role on the relay's account")
    want(read("account-keys") == [], "somebody made a key for the relay's account")

    policy = read("policy")
    ours = {g for g in grants(policy) if not googles_own(*g)}
    expected = {("roles/owner", f"user:{owner}"), ("roles/logging.logWriter", f"serviceAccount:{account}")}
    want(ours == expected, f"roles on the project: {sorted(ours ^ expected)}")
    audit = {a["service"]: a["auditLogConfigs"] for a in policy.get("auditConfigs", [])}
    logged = audit.get("cloudkms.googleapis.com", [])
    want({c["logType"] for c in logged} == {"ADMIN_READ", "DATA_READ", "DATA_WRITE"}, "not every use of the key is logged")
    want(not any(c.get("exemptedMembers") for configs in audit.values() for c in configs), "somebody is left out of the log")

    want(grants(read("ring")) == set(), "somebody has a role on the key ring")
    expected = {(role, f"serviceAccount:{account}") for role in ("roles/cloudkms.signer", "roles/cloudkms.publicKeyViewer")}
    want(grants(read("key")) == expected, f"roles on the key: {sorted(grants(read('key')) ^ expected)}")
    versions = [(v["name"].rsplit("/", 1)[1], v["algorithm"], v["protectionLevel"], v["state"]) for v in read("versions")]
    want(versions == [("1", "EC_SIGN_ED25519", "SOFTWARE", "ENABLED")], f"the key's versions: {versions}")
    alerts = sorted(a["displayName"] for a in read("alerts") if a.get("enabled", True))
    want(alerts == [f"{name} access changed", f"{name} signed a login"], f"the emails that are on: {alerts}")

    want(read("rules") == [], "there is a firewall rule")
    logins = {"block-project-ssh-keys": "TRUE", "serial-port-enable": "FALSE"}
    project = {i["key"]: i.get("value", "") for i in read("project").get("commonInstanceMetadata", {}).get("items", [])}
    want(project == logins, f"the project's settings for servers: {sorted(project)}")
    servers = read("servers")
    want([s["name"] for s in servers] == [name], "not exactly one server")
    for s in servers:
        want([a["email"] for a in s.get("serviceAccounts", [])] == [account], "the server has another account")
        want([c.get("natIP") for n in s["networkInterfaces"] for c in n.get("accessConfigs", [])] == [address], "the server has another address")
        meta = metadata(s)
        want({k: meta.get(k) for k in logins} == logins and set(meta) - set(logins) - {"startup-script"} == {"deploybot-passkeys"}, "the server's settings differ")
    if wrong:
        fail("Stopped, do not go on with the setup:\n- " + "\n- ".join(map(plain, wrong)) + "\nA role or an account can take a few minutes to show. Run this again once; if it stops again, ask.")
    write("passkeys", json.loads(metadata(servers[0])["deploybot-passkeys"]))
    file, _ = current()
    if file and file["passkeys"] != passkeys():
        fail("Stopped: the passkeys in the start script are not the ones that were saved.")
    print("All as it should be.")


def ca_key():
    with open(path("ca.pem")) as f:
        der = base64.b64decode("".join(l for l in f.read().splitlines() if not l.startswith("-----")))
    if der[:12] != bytes.fromhex("302a300506032b6570032100") or len(der) != 44:  # an Ed25519 public key (RFC 8410)
        fail("Stopped: the key is not an Ed25519 key.")
    return b"\0\0\0\x0bssh-ed25519\0\0\0\x20" + der[12:]


def server_address(text):
    if "%" in text:  # Python takes any characters after it for an interface's name
        return False
    ip, _, port = text.rpartition(":")
    try:
        ip = ipaddress.ip_address(ip[1:-1] if ip.startswith("[") else ip)
    except ValueError:
        return False
    return text == (f"[{ip}]" if ip.version == 6 else str(ip)) + f":{port}" and re.fullmatch(r"[1-9][0-9]{0,4}", port) and int(port) < 65536


# Characters nobody can see, which the relay's program refuses in a name.
HIDDEN = re.compile("[\u034f\u115f\u1160\u17b4\u17b5\u180b-\u180f\u3164\ufe00-\ufe0f\uffa0\U000e0000-\U000e0fff]")


def setup_text(text):
    value = packed(text, "deploybot-setup:")
    if value is None:
        fail("That is not the whole text. It starts with deploybot-setup: and stands on the guide's page in Deploybot. Copy it again.")
    hosts = value.get("hosts") if exactly(value, {"relay_id": str, "hosts": list}) else None
    if not hosts or not all(exactly(h, {"id": str, "name": str, "address": str, "host_key": str}) for h in hosts):
        fail("The text holds something that does not belong there, so it is not used. It may name the relay's id and its hosts, nothing else.")
    for text in [value["relay_id"]] + [h["id"] for h in hosts]:
        if not re.fullmatch(r"[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}", text) or not uuid.UUID(text).int:
            fail("An id in the text is not one.")
    for h in hosts:
        if not 0 < len(h["name"]) <= 100 or not h["name"].isprintable() or HIDDEN.search(h["name"]):
            fail(f"The name of the host {h['id']} has characters that can't be shown.")
        if not server_address(h["address"]):
            fail(f"The address of {plain(h['name'])} is not one.")
        if not ssh_key(h["host_key"]):
            fail(f"The key of {plain(h['name'])} is not an ssh-ed25519 key.")
    if len({h["id"] for h in hosts}) != len(hosts):
        fail("A host is in the text twice.")
    write("new", value)
    file, _ = current()
    old = {h["id"]: h for h in file["hosts"]} if file else {}
    with open(path("unproven.txt"), "w") as f:
        for h in hosts:
            was = old.get(h["id"])
            if not was or (was["address"], was["host_key"]) != (h["address"], h["host_key"]):
                print(h["id"], plain(h["name"]), sep="\t", file=f)


def host_line(host_id, text):
    host = next(h for h in read("new")["hosts"] if h["id"] == host_id)
    name = plain(host["name"])
    line = packed(text, "deploybot-host:")
    if not exactly(line, {"id": str, "key": str, "ca": str}):
        fail(f"That is not the line. It starts with deploybot-host: and is the last one that the setup block printed on {name}.")
    if line["id"] != host_id:
        fail(f"This line comes from another host, not from {name}.")
    if line["key"] != host["host_key"]:
        fail(f"Deploybot has another key for {name} than the host itself. Paste the host's line in Deploybot again, save, and start from there.")
    if line["ca"] != fingerprint(ca_key()):
        fail(f"{name} trusts another relay's key, not this one. Take the setup block for {name} from https://{APPROVE}/relay-setup and run it on the host again.")
    print(f"{name} trusts this relay's key.  ok")
    print(f"{name}'s own key is the same.  ok")


def changes(version):
    file, had = current()
    # passkeys alone changes nothing but the passkeys.
    if not os.path.exists(path("new.json")):
        write("new", {"relay_id": file["relay_id"], "hosts": file["hosts"]})
    new = read("new")
    old = {h["id"]: h for h in file["hosts"]} if file else {}
    lines = []
    for h in new["hosts"]:
        was = old.pop(h["id"], None)
        if not was:
            lines.append(f"+ {plain(h['name'])}  {plain(h['address'])}")
        elif was != h:
            lines.append(f"~ {plain(was['name'])}  {plain(was['address'])}  is now  {plain(h['name'])}  {plain(h['address'])}" + ("" if was["host_key"] == h["host_key"] else ", with a new key"))
    lines += [f"- {plain(h['name'])}  {plain(h['address'])}" for h in old.values()]
    before = {p["id"]: p for p in file["passkeys"]} if file else {}
    now = {p["id"]: p for p in passkeys()}
    lines += [f"+ passkey {fingerprint(unbase64(now[i]['key']))}" for i in now if i not in before]
    lines += [f"- passkey {fingerprint(unbase64(before[i]['key']))}" for i in before if i not in now]
    if file and file["relay_id"] != new["relay_id"]:
        lines.append(f"~ the relay's id in Deploybot: {new['relay_id']}")
    if had != version:
        lines.append(f"~ the relay's program: {version}" + (f", was {had}" if had else ""))
    print("\nWhat changes:")
    print("\n".join("  " + line for line in lines) or "  Nothing. The relay is started again.")


def build(address, key):
    new = read("new")
    file = {
        "api": API,
        "relay_id": new["relay_id"],
        "rp_id": APPROVE,
        "origin": f"https://{APPROVE}",
        "passkeys": passkeys(),
        "ca_key": key,
        "address": address,
        "hosts": [{k: h[k] for k in ("id", "name", "address", "host_key")} for h in new["hosts"]],
    }
    text = json.dumps(file, indent=2)
    with open(path("server-start.sh")) as f:
        script = f.read().replace("@RELAY_FILE@", text)
    with open(path("start.sh"), "w") as f:
        f.write(script)
    with open(path("relay.json"), "w") as f:
        f.write(text + "\n")


def check_put():
    meta = metadata(read("server"))
    with open(path("start.sh")) as f:
        if meta.get("startup-script", "").rstrip("\n") != f.read().rstrip("\n"):
            fail("Stopped: Google holds another start script.")
    if json.loads(meta.get("deploybot-passkeys", "null")) != passkeys():
        fail("Stopped: Google holds other passkeys.")
    print("It is this one.")


def number(version):
    return [int(n) for n in version[1:].split(".")]


# Roles above the project that give nobody a way to the key or the server.
HARMLESS = re.compile(r"roles/(browser|viewer|resourcemanager\.projectCreator|billing\.(creator|user|admin)|[A-Za-z.]*[vV]iewer)")


def above(where):
    try:
        policy = read("above")
    except ValueError:
        print(f"- {plain(where)}: this account may not see who has rights there. Others may have them.")
        return
    found = sorted({(m, b["role"]) for b in policy.get("bindings", []) for m in b["members"] if not HARMLESS.fullmatch(b["role"])})
    print(f"- {plain(where)}, these have rights that may reach the relay:" if found else f"- {plain(where)}: nobody else has a role there now that reaches the relay.")
    for member, role in found:
        print(f"    {plain(member)}  {plain(role)}")


def policy(default):
    value = read("policy")
    for binding in value["bindings"]:
        binding["members"] = [m for m in binding["members"] if m != f"serviceAccount:{default}"]
    value["bindings"] = [b for b in value["bindings"] if b["members"]]
    audit = [a for a in value.get("auditConfigs", []) if a["service"] != "cloudkms.googleapis.com"]
    audit.append({"service": "cloudkms.googleapis.com", "auditLogConfigs": [{"logType": t} for t in ("ADMIN_READ", "DATA_READ", "DATA_WRITE")]})
    value["auditConfigs"] = audit
    if not any(b["role"] == "roles/owner" for b in value["bindings"]):
        fail("Stopped: the project has no owner.")
    write("policy", value)


def alert(name, line, text, channel):
    print(json.dumps({
        "displayName": name,
        "documentation": {"mimeType": "text/markdown", "content": text},
        "combiner": "OR",
        "conditions": [{"displayName": name, "conditionMatchedLog": {"filter": line}}],
        "alertStrategy": {"notificationRateLimit": {"period": "300s"}, "autoClose": "1800s"},
        "notificationChannels": [channel],
    }))


def relay_line(project, account, address, key):
    print(pack("deploybot-relay:", {
        "google_project": project,
        "server_id": str(read("servers")[0]["id"]),
        "service_account": account,
        "key_version": key,
        "ca_key": "ssh-ed25519 " + base64.b64encode(ca_key()).decode(),
        "address": address,
    }))


def change_passkeys(text):
    have = passkeys()
    if not re.fullmatch(r"[0-9]{1,3}", text):
        add_passkey(text)
    elif not 1 <= int(text) <= len(have):
        fail("There is no passkey with that number.")
    elif len(have) == 1:
        fail("This is the only one. Add another first.")
    else:
        del have[int(text) - 1]
        write("passkeys", have)


def choose(letters, count):
    print("".join(secrets.choice(letters) for _ in range(count)))


def file_print():
    with open(path("relay.json"), "rb") as f:
        print(fingerprint(f.read()))


def older(version):
    had = current()[1]
    sys.exit(0 if had and number(version) < number(had) else 1)


{
    "take-terminal": take_terminal,
    "give-terminal": give_terminal,
    "ask": ask,
    "code": lambda: choose("ABCDEFGHJKLMNPQRSTUVWXYZ23456789", 4),
    "letters": lambda: choose("abcdefghijklmnopqrstuvwxyz", 8),
    "have-passkey": lambda: passkeys() or fail("At least one passkey is needed."),
    "has-file": lambda: sys.exit(0 if current()[0] else 1),
    "add-passkey": add_passkey,
    "list-passkeys": list_passkeys,
    "change-passkeys": change_passkeys,
    "policy": policy,
    "alert": alert,
    "above": above,
    "check": check,
    "relay-line": relay_line,
    "setup-text": setup_text,
    "host-line": host_line,
    "changes": changes,
    "older": older,
    "build": build,
    "check-put": check_put,
    "file-print": file_print,
}[command](*args)

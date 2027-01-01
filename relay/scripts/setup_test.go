package scripts

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"

	"github.com/more-than-code/bot-control-plane/relay"
)

// These tests run relay-setup.sh against testdata/gcloud, a stand-in for
// Google Cloud, and answer its questions as a person would.

const programSum = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

type cloud struct {
	t      *testing.T
	dir    string
	script string
	stopAt string
}

func newCloud(t *testing.T, with map[string]any) *cloud {
	t.Helper()
	c := &cloud{t: t, dir: t.TempDir()}
	c.release("v0.2.80")
	state := map[string]any{"account": "sam@example.com", "projects": map[string]any{}, "billing": [][]string{{"0X0X0X-000001", "Sam's card"}}, "changes": 0, "log": []string{}}
	for k, v := range with {
		state[k] = v
	}
	c.save(state)
	gcloud, err := filepath.Abs("testdata/gcloud")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(c.dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(gcloud, filepath.Join(bin, "gcloud")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "sleep"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return c
}

func (c *cloud) release(version string) {
	c.t.Helper()
	text, err := Setup(version, programSum)
	if err != nil {
		c.t.Fatal(err)
	}
	c.script = filepath.Join(c.dir, "relay-setup.sh")
	if err := os.WriteFile(c.script, []byte(text), 0o644); err != nil {
		c.t.Fatal(err)
	}
}

func (c *cloud) save(state map[string]any) {
	data, _ := json.Marshal(state)
	if err := os.WriteFile(filepath.Join(c.dir, "state.json"), data, 0o644); err != nil {
		c.t.Fatal(err)
	}
}

func (c *cloud) state() map[string]any {
	data, err := os.ReadFile(filepath.Join(c.dir, "state.json"))
	if err != nil {
		c.t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		c.t.Fatal(err)
	}
	return out
}

// project is the only project's name and what it holds.
func (c *cloud) project() (string, map[string]any) {
	c.t.Helper()
	all := c.state()["projects"].(map[string]any)
	if len(all) != 1 {
		c.t.Fatalf("%d projects", len(all))
	}
	for name, p := range all {
		return name, p.(map[string]any)
	}
	return "", nil
}

// change edits the only project behind the script's back.
func (c *cloud) change(edit func(project map[string]any)) {
	c.t.Helper()
	state := c.state()
	for _, p := range state["projects"].(map[string]any) {
		edit(p.(map[string]any))
	}
	c.save(state)
}

func (c *cloud) startScript() string {
	_, p := c.project()
	meta := p["servers"].(map[string]any)["deploybot-relay"].(map[string]any)["meta"].(map[string]any)
	text, _ := meta["startup-script"].(string)
	return text
}

func (c *cloud) file() *relay.File {
	c.t.Helper()
	text := c.startScript()
	_, text, _ = strings.Cut(text, "<<'END_OF_FILE'\n")
	text, _, _ = strings.Cut(text, "\nEND_OF_FILE\n")
	f, err := relay.ParseFile([]byte(text + "\n"))
	if err != nil {
		c.t.Fatalf("the relay refuses its file: %v\n%s", err, text)
	}
	return f
}

func (c *cloud) env() []string {
	return []string{"PATH=" + filepath.Join(c.dir, "bin") + ":" + os.Getenv("PATH"), "HOME=" + c.dir, "FAKE=" + c.dir, "FAKE_STOP_AT=" + c.stopAt, "TMPDIR=" + c.dir}
}

var codePattern = regexp.MustCompile(`Type  ([A-Z0-9]{4})  to`)

const yes = "\x00the code"

// run answers each question, in order; yes types the code that was shown.
// More questions than answers ends the input.
func (c *cloud) run(command string, answers ...string) (string, error) {
	c.t.Helper()
	cmd := exec.Command("bash", c.script, command)
	cmd.Env = c.env()
	in, err := cmd.StdinPipe()
	if err != nil {
		c.t.Fatal(err)
	}
	read, write := io.Pipe()
	cmd.Stdout, cmd.Stderr = write, write
	if err := cmd.Start(); err != nil {
		c.t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() { err := cmd.Wait(); write.Close(); result <- err }()

	var out bytes.Buffer
	seen, next := 0, 0
	buf := make([]byte, 64<<10)
	for {
		n, err := read.Read(buf)
		out.Write(buf[:n])
		for {
			at := question.FindStringIndex(out.String()[seen:])
			if at == nil {
				break
			}
			asked := out.String()[seen+at[0] : seen+at[1]]
			seen += at[1]
			if next == len(answers) {
				in.Close()
				continue
			}
			answer := answers[next]
			if answer == yes {
				code := codePattern.FindStringSubmatch(asked)
				if code == nil {
					c.t.Errorf("answer %d is for a code, asked was %q", next, asked)
					in.Close()
					continue
				}
				answer = code[1]
			}
			next++
			_, _ = io.WriteString(in, answer+"\n")
		}
		if err != nil {
			break
		}
	}
	err = <-result
	if err == nil && next != len(answers) {
		c.t.Errorf("only %d of %d answers were asked for:\n%s", next, len(answers), out.String())
	}
	return out.String(), err
}

// The last line of each question the script asks.
var question = regexp.MustCompile(`(?m)^(?:Paste .*|Type  \S+  to .*|  \d+  (?:Make another one|Other card.*))\n> `)

func (c *cloud) must(command string, answers ...string) string {
	c.t.Helper()
	out, err := c.run(command, answers...)
	if err != nil {
		c.t.Fatalf("%s: %v\n%s", command, err, out)
	}
	return out
}

// refused runs a command that must stop with this text and change nothing.
func (c *cloud) refused(want, command string, answers ...string) string {
	c.t.Helper()
	before := c.state()["changes"]
	out, err := c.run(command, answers...)
	if err == nil || !strings.Contains(out, want) {
		c.t.Fatalf("want %q, got %v:\n%s", want, err, out)
	}
	if after := c.state()["changes"]; after != before {
		c.t.Fatalf("something was changed: %v, then %v\n%s", before, after, out)
	}
	return out
}

func b64(v any) string {
	data, ok := v.([]byte)
	if !ok {
		data, _ = json.Marshal(v)
	}
	return base64.RawURLEncoding.EncodeToString(data)
}

// passkey is an entry as the approval page makes it, with a real curve point.
func passkey(id string) string {
	x := "6b17d1f2e12c4247f8bce6e563a440f277037d812deb33a0f4a13945d898c296"
	y := "4fe342e2fe1a7f9b8ee7eb4a7c0f9e162bce33576b315ececbb6406837bf51f5"
	key, _ := hex.DecodeString("a5010203262001215820" + x + "225820" + y)
	return fmt.Sprintf(`{"id":%q,"key":%q}`, b64([]byte(id)), b64(key))
}

type host struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Address string `json:"address"`
	HostKey string `json:"host_key"`
}

func newHost(name, address string) host {
	public, _, _ := ed25519.GenerateKey(nil)
	key, _ := ssh.NewPublicKey(public)
	return host{uuid.NewString(), name, address, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))}
}

const relayID = "cd4e24fe-cae5-4e58-be66-fb5039327058"

func setupText(hosts ...host) string {
	return "deploybot-setup:" + b64(map[string]any{"relay_id": relayID, "hosts": hosts})
}

// ca is the key that the stand-in gives a project.
func ca(project string) ssh.PublicKey {
	key, _ := ssh.NewPublicKey(ed25519.PublicKey(bytes.Repeat([]byte{byte(crc32.ChecksumIEEE([]byte(project)))}, 32)))
	return key
}

func hostLine(h host, trusts ssh.PublicKey) string {
	return "deploybot-host:" + b64(map[string]string{"id": h.ID, "key": h.HostKey, "ca": ssh.FingerprintSHA256(trusts)})
}

func made(t *testing.T) (*cloud, string) {
	t.Helper()
	c := newCloud(t, nil)
	c.must("make", passkey("one"), "")
	project, _ := c.project()
	return c, project
}

func TestSetupMake(t *testing.T) {
	t.Parallel()
	c := newCloud(t, nil)
	out := c.must("make", "not a passkey", passkey("one"), passkey("one"), passkey("two"), "")
	if !strings.Contains(out, "not a passkey's entry") || !strings.Contains(out, "there already") {
		t.Error(out)
	}
	project, p := c.project()
	lines := strings.Split(strings.TrimSpace(out), "\n")
	packed, ok := strings.CutPrefix(lines[len(lines)-1], "deploybot-relay:")
	data, err := base64.RawURLEncoding.DecodeString(packed)
	if !ok || err != nil {
		t.Fatal(out)
	}
	var got map[string]string
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"google_project": project, "server_id": "4711", "service_account": "deploybot-relay@" + project + ".iam.gserviceaccount.com",
		"key_version": "projects/" + project + "/locations/us-west1/keyRings/deploybot-relay/cryptoKeys/relay-ca/cryptoKeyVersions/1",
		"ca_key":      strings.TrimSpace(string(ssh.MarshalAuthorizedKey(ca(project)))), "address": "203.0.113.50",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
	if p["billing"] != "0X0X0X-000001" || !strings.HasPrefix(project, "deploybot-relay-") || c.startScript() != "" {
		t.Error(p)
	}
	// Again: the same project, and nothing made twice.
	again := c.must("make", "1")
	if !strings.HasSuffix(strings.TrimSpace(again), lines[len(lines)-1]) {
		t.Error(again)
	}
	// Another one, for another organization: the first is not touched.
	c.must("make", "2", passkey("one"), "")
	all := c.state()["projects"].(map[string]any)
	if len(all) != 2 {
		t.Fatalf("%d projects", len(all))
	}
	if before, _ := json.Marshal(p); true {
		after, _ := json.Marshal(all[project])
		if string(before) != string(after) {
			t.Errorf("the first project changed:\n%s\n%s", before, after)
		}
	}
}

// TestSetupMakeStopped stops make before each of its changes and runs it again.
func TestSetupMakeStopped(t *testing.T) {
	t.Parallel()
	whole, _ := made(t)
	_, want := whole.project()
	steps := int(whole.state()["changes"].(float64))
	if steps < 20 {
		t.Fatalf("only %d changes", steps)
	}
	for at := 1; at <= steps; at++ {
		t.Run(fmt.Sprint(at), func(t *testing.T) {
			t.Parallel()
			c := newCloud(t, nil)
			c.stopAt = fmt.Sprint(at)
			if out, err := c.run("make", passkey("one"), ""); err == nil {
				t.Fatal("it did not stop:", out)
			}
			c.stopAt = ""
			var answers []string
			projects := c.state()["projects"].(map[string]any)
			if len(projects) > 0 {
				answers = append(answers, "1")
			}
			hasServer := false
			for _, p := range projects {
				hasServer = len(p.(map[string]any)["servers"].(map[string]any)) > 0
			}
			if !hasServer {
				answers = append(answers, passkey("one"), "")
			}
			c.must("make", answers...)
			_, got := c.project()
			for _, kind := range []string{"rules", "metadata", "billing", "channel", "rings"} {
				if fmt.Sprint(got[kind]) != fmt.Sprint(want[kind]) {
					t.Errorf("%s: %v, want %v", kind, got[kind], want[kind])
				}
			}
			for _, kind := range []string{"accounts", "alerts", "servers", "keys", "addresses"} {
				if count(got[kind]) != count(want[kind]) {
					t.Errorf("%s: %v, want %v", kind, got[kind], want[kind])
				}
			}
		})
	}
}

func count(v any) int {
	switch v := v.(type) {
	case []any:
		return len(v)
	case map[string]any:
		return len(v)
	}
	return -1
}

func TestSetupBilling(t *testing.T) {
	t.Parallel()
	newCloud(t, map[string]any{"billing": [][]string{}}).refused("https://console.cloud.google.com/billing/create", "make")
	c := newCloud(t, map[string]any{"billing": [][]string{{"A-1", "Card"}, {"B-2", "Other card"}}})
	c.must("make", "3", "2", passkey("one"), "")
	if _, p := c.project(); p["billing"] != "B-2" {
		t.Error(p["billing"])
	}
}

func TestSetupCompany(t *testing.T) {
	t.Parallel()
	policy := map[string]any{"bindings": []any{
		map[string]any{"role": "roles/resourcemanager.organizationAdmin", "members": []string{"user:boss@example.com"}},
		map[string]any{"role": "roles/resourcemanager.projectCreator", "members": []string{"domain:example.com"}},
		map[string]any{"role": "organizations/9/roles/special", "members": []string{"group:ops@example.com"}},
	}}
	for name, tc := range map[string]struct {
		policy any
		want   []string
	}{
		"readable":     {policy, []string{"boss@example.com", "ops@example.com"}},
		"not readable": {nil, []string{"may not see who has rights there"}},
	} {
		c := newCloud(t, map[string]any{"org": "9", "org_policy": tc.policy})
		out, err := c.run("make", passkey("one"), "", "yes")
		if err == nil || !strings.Contains(out, "belongs to a company") || strings.Contains(out, "domain:example.com") {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
		for _, want := range tc.want {
			if !strings.Contains(out, want) {
				t.Errorf("%s: %q is missing in\n%s", name, want, out)
			}
		}
		if _, p := c.project(); p["billing"] != "" || p["services"] != false {
			t.Errorf("%s: it went on: %v", name, p)
		}
		c.must("make", "1", passkey("one"), "", yes)
	}
	// Some companies' projects have no network at first.
	c := newCloud(t, map[string]any{"org": "9", "no_network": true})
	c.must("make", passkey("one"), "", yes)
}

func TestSetupStart(t *testing.T) {
	t.Parallel()
	c, project := made(t)
	key := ca(project)
	web, db := newHost("web-1", "198.51.100.7:22"), newHost("数据库", "[2001:db8::7]:2222")

	out := c.must("start", setupText(web), hostLine(web, key), yes)
	if !strings.Contains(out, "+ web-1  198.51.100.7:22") {
		t.Error(out)
	}
	f := c.file()
	if f.API != "https://api.deploybot.dev" || f.Origin != "https://approve.deploybot.dev" || f.RelayID.String() != relayID || len(f.Passkeys) != 1 || len(f.Hosts) != 1 || f.Address != "203.0.113.50" {
		t.Errorf("%+v", f)
	}
	script := c.startScript()
	if !strings.Contains(script, "VERSION='v0.2.80'") || !strings.Contains(script, "SHA256='"+programSum+"'") {
		t.Error(script)
	}
	file := strings.SplitN(strings.SplitN(script, "<<'END_OF_FILE'\n", 2)[1], "\nEND_OF_FILE\n", 2)[0]
	if want := strings.TrimSuffix(strings.NewReplacer("@VERSION@", "v0.2.80", "@SHA256@", programSum, "@RELAY_FILE@", file).Replace(ServerStart), "\n"); strings.TrimSuffix(script, "\n") != want {
		t.Error("the start script differs from server-start.sh")
	}

	// A second host: only its line is asked for, and names stay plain on the screen.
	out = c.must("start", setupText(web, db), hostLine(db, key), yes)
	if strings.Contains(out, "数") || !strings.Contains(out, `+ \u6570\u636e\u5e93`) || strings.Contains(out, "web-1") {
		t.Error(out)
	}
	if f := c.file(); len(f.Hosts) != 2 || f.Hosts[1].Name != "数据库" {
		t.Errorf("%+v", f)
	}
	// A new address or key asks again; the host that leaves is named.
	web.Address = "198.51.100.8:22"
	out = c.must("start", setupText(web), hostLine(web, key), yes)
	if !strings.Contains(out, "~ web-1  198.51.100.7:22  is now  web-1  198.51.100.8:22") || !strings.Contains(out, `- \u6570`) {
		t.Error(out)
	}
	if out = c.must("start", setupText(web), yes); !strings.Contains(out, "Nothing. The relay is started again.") {
		t.Error(out)
	}

	// Older and newer programs.
	c.release("v0.2.9")
	c.refused("that was something else", "start", setupText(web), "no")
	c.must("start", setupText(web), yes, yes)
	c.release("v0.3.0")
	if out = c.must("start", setupText(web), yes); !strings.Contains(out, "v0.3.0, was v0.2.9") {
		t.Error(out)
	}

	// The relay does not take the file.
	state := c.state()
	state["silent"] = true
	c.save(state)
	if out, err := c.run("start", setupText(web), yes); err == nil || !strings.Contains(out, "did not say that it took the file") {
		t.Error(out)
	}
}

func TestSetupStartRefuses(t *testing.T) {
	t.Parallel()
	c, project := made(t)
	key := ca(project)
	web, other := newHost("web-1", "198.51.100.7:22"), newHost("other", "198.51.100.9:22")
	with := func(edit func(m map[string]any)) string {
		m := map[string]any{"relay_id": relayID, "hosts": []any{map[string]any{"id": web.ID, "name": web.Name, "address": web.Address, "host_key": web.HostKey}}}
		edit(m)
		return "deploybot-setup:" + b64(m)
	}
	field := func(name string, value any) string {
		return with(func(m map[string]any) { m["hosts"].([]any)[0].(map[string]any)[name] = value })
	}
	top := func(name string, value any) string { return with(func(m map[string]any) { m[name] = value }) }
	for name, tc := range map[string]struct{ text, want string }{
		"empty":             {"", "not the whole text"},
		"cut":               {setupText(web)[:80], "not the whole text"},
		"unknown field":     {top("note", "x"), "does not belong there"},
		"passkeys":          {top("passkeys", []any{}), "does not belong there"},
		"api":               {top("api", "https://api.example.com"), "does not belong there"},
		"origin":            {top("origin", "https://approve.example.com"), "does not belong there"},
		"rp_id":             {top("rp_id", "example.com"), "does not belong there"},
		"release":           {top("version", "v0.1.0"), "does not belong there"},
		"no hosts":          {top("hosts", []any{}), "does not belong there"},
		"host field":        {field("only", "command"), "does not belong there"},
		"number for a name": {field("name", 7), "does not belong there"},
		"control character": {field("name", "web\x1b[2J"), "can't be shown"},
		"hidden character":  {field("name", "web\u200b"), "can't be shown"},
		"line break":        {field("name", "a\nEND_OF_FILE"), "can't be shown"},
		"id":                {field("id", "../../x"), "is not one"},
		"address":           {field("address", "example.com:22"), "is not one"},
		"zone":              {field("address", "[fe80::1%x\n+ evil]:22"), "is not one"},
		"other digits":      {field("address", "198.51.100.7:٢٢"), "is not one"},
		"port":              {field("address", "198.51.100.7:0"), "is not one"},
		"key":               {field("host_key", "ssh-rsa AAAA"), "not an ssh-ed25519 key"},
		"key with options":  {field("host_key", web.HostKey+" x"), "not an ssh-ed25519 key"},
		"twice":             {setupText(web, web), "twice"},
	} {
		t.Run(name, func(t *testing.T) { c.t = t; c.refused(tc.want, "start", tc.text) })
	}
	c.t = t
	text := setupText(web)
	stranger := newHost("x", "")
	changed := web
	changed.HostKey = stranger.HostKey
	evil, _ := ssh.ParsePublicKey(func() []byte { k, _, _, _, _ := ssh.ParseAuthorizedKey([]byte(stranger.HostKey)); return k.Marshal() }())
	for want, line := range map[string]string{
		"That is not the line":               "deploybot-host:abc",
		"comes from another host":            hostLine(other, key),
		"another key for web-1 than the hos": hostLine(changed, key),
		"trusts another relay's key":         hostLine(web, evil),
	} {
		c.refused(want, "start", text, line)
	}
	// The last question takes nothing but the characters it shows.
	for _, answer := range []string{"yes", "", "y"} {
		c.refused("that was something else", "start", text, hostLine(web, key), answer)
	}
	// Text pasted ahead, more lines at once, answers nothing after it.
	c.refused("not the whole text", "start", text+"\n"+hostLine(web, key)+"\nyes")
	// A line that a terminal broke is still one.
	c.must("passkeys", passkey("two")[:50]+"\n"+passkey("two")[50:], yes)
	if c.startScript() != "" {
		t.Error("there is a start script")
	}
}

// TestSetupReadBack: nothing goes on in a project that holds something else.
func TestSetupReadBack(t *testing.T) {
	t.Parallel()
	c, project := made(t)
	good := c.state()
	member := func(role, who string) map[string]any { return map[string]any{"role": role, "members": []any{who}} }
	add := func(m map[string]any, b map[string]any) {
		list, _ := m["bindings"].([]any)
		m["bindings"] = append(list, b)
	}
	server := func(p map[string]any) map[string]any {
		return p["servers"].(map[string]any)["deploybot-relay"].(map[string]any)
	}
	meta := func(p map[string]any) map[string]any { return server(p)["meta"].(map[string]any) }
	for want, edit := range map[string]func(p map[string]any){
		"roles on the project": func(p map[string]any) {
			add(p["policy"].(map[string]any), member("roles/editor", "user:x@example.com"))
		},
		"roles/compute.serviceAgent": func(p map[string]any) {
			add(p["policy"].(map[string]any), member("roles/compute.serviceAgent", "serviceAccount:service-7000@somebody.iam.gserviceaccount.com"))
		},
		"gcp-sa-cloudkms": func(p map[string]any) {
			add(p["policy"].(map[string]any), member("roles/cloudkms.admin", "serviceAccount:service-7000@gcp-sa-cloudkms.iam.gserviceaccount.com"))
		},
		"7000@cloudservices": func(p map[string]any) {
			add(p["policy"].(map[string]any), member("roles/owner", "serviceAccount:7000@cloudservices.gserviceaccount.com"))
		},
		"role on the relay's account": func(p map[string]any) {
			p["account_policy"] = map[string]any{"bindings": []any{member("roles/iam.serviceAccountUser", "user:x@example.com")}}
		},
		"not every use of the key": func(p map[string]any) { p["policy"].(map[string]any)["auditConfigs"] = []any{} },
		"role on the key ring": func(p map[string]any) {
			p["ring_policy"] = map[string]any{"bindings": []any{member("roles/cloudkms.signer", "user:x@example.com")}}
		},
		"roles on the key:": func(p map[string]any) {
			add(p["key_policy"].(map[string]any), member("roles/cloudkms.signer", "user:x@example.com"))
		},
		"the key's versions":       func(p map[string]any) { p["key_state"] = "DISABLED" },
		"a key for the relay's":    func(p map[string]any) { p["account_keys"] = []any{"k"} },
		"other service accounts":   func(p map[string]any) { p["accounts"].(map[string]any)["x"] = map[string]any{"email": "x@example.com"} },
		"the emails that are on":   func(p map[string]any) { p["alerts"].([]any)[0].(map[string]any)["enabled"] = false },
		"there is a firewall rule": func(p map[string]any) { p["rules"] = []any{"mine"} },
		"settings for servers":     func(p map[string]any) { p["metadata"].(map[string]any)["ssh-keys"] = "x" },
		"not exactly one server": func(p map[string]any) {
			p["servers"].(map[string]any)["other"] = server(p)
			s := map[string]any{}
			for k, v := range server(p) {
				s[k] = v
			}
			s["name"] = "other"
			p["servers"].(map[string]any)["other"] = s
		},
		"the server's settings":        func(p map[string]any) { meta(p)["shutdown-script"] = "x" },
		"the server has another acc":   func(p map[string]any) { server(p)["account"] = "x@example.com" },
		"did not write":                func(p map[string]any) { meta(p)["startup-script"] = "echo" },
		"make has not finished in the": func(p map[string]any) { p["addresses"] = map[string]any{} },
	} {
		c.save(good)
		c.change(edit)
		c.refused(want, "start")
	}
	c.save(good)
	// Google's own agents are no strangers.
	c.change(func(p map[string]any) {
		add(p["policy"].(map[string]any), member("roles/compute.serviceAgent", "serviceAccount:service-7000@compute-system.iam.gserviceaccount.com"))
		add(p["policy"].(map[string]any), member("roles/monitoring.notificationServiceAgent", "serviceAccount:service-7000@gcp-sa-monitoring-notification.iam.gserviceaccount.com"))
	})
	c.refused("not the whole text", "start", "x")
	c.save(good)

	// Not a project of make: the script does not see it.
	state := c.state()
	all := state["projects"].(map[string]any)
	all["my-website"] = all[project]
	delete(all, project)
	c.save(state)
	c.refused("there is no relay in this Google account", "start")
	c.refused("there is no relay in this Google account", "passkeys")
}

func TestSetupPasskeys(t *testing.T) {
	t.Parallel()
	c, project := made(t)
	c.refused("only one", "passkeys", "1")
	c.refused("no passkey with that number", "passkeys", "2")
	c.refused("that was something else", "passkeys", passkey("two"), "yes")
	c.must("passkeys", passkey("two"), yes)
	web := newHost("web-1", "198.51.100.7:22")
	c.must("start", setupText(web), hostLine(web, ca(project)), yes)
	if f := c.file(); len(f.Passkeys) != 2 {
		t.Fatalf("%+v", f)
	}
	out := c.must("passkeys", "1", yes)
	f := c.file()
	if len(f.Passkeys) != 1 || f.Passkeys[0].ID != b64([]byte("two")) || len(f.Hosts) != 1 || !strings.Contains(out, "- passkey SHA256:") {
		t.Fatalf("%+v\n%s", f, out)
	}
	// start keeps them.
	c.must("start", setupText(web), yes)
	if f := c.file(); len(f.Passkeys) != 1 {
		t.Fatalf("%+v", f)
	}
	c.change(func(p map[string]any) {
		p["servers"].(map[string]any)["deploybot-relay"].(map[string]any)["meta"].(map[string]any)["deploybot-passkeys"] = "[" + passkey("evil") + "]"
	})
	c.refused("not the ones that were saved", "start")
}

// TestSetupPaste: whatever a pasted text holds, nothing of it reaches the
// shell that the script was started from.
func TestSetupPaste(t *testing.T) {
	t.Parallel()
	whole, _ := made(t)
	state := whole.state()
	long := strings.Repeat("\n", 6000)
	run := "\ntouch ran\n"
	for name, tc := range map[string]struct {
		command string
		pieces  []string
	}{
		"nothing special":  {"start", []string{"x" + run}},
		"ctrl-c":           {"start", []string{"\x03" + run}},
		"ctrl-c, long":     {"start", []string{"\x03" + long + run}},
		"ctrl-c, pause":    {"start", []string{"\x03" + long, run, run}},
		"ctrl-z":           {"start", []string{"\x1a" + long + run}},
		"ctrl-z, pause":    {"start", []string{"\x1a" + long, run}},
		"ctrl-backslash":   {"start", []string{"\x1c" + long + run}},
		"ctrl-d":           {"start", []string{"\x04\x04" + long, run}},
		"an answer first":  {"start", []string{"x\n", "\x03" + long + run}},
		"escaped":          {"start", []string{"\x16\x03\x1b[201~\x1b\x03" + long + run}},
		"the script's end": {"passkeys", []string{"9\n" + long + run}},
		"after its end":    {"passkeys", []string{"9\n", run, run}},
		"very long":        {"start", []string{strings.Repeat("y", 50_000), strings.Repeat("y", 50_000), strings.Repeat("y", 50_000) + run}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := newCloud(t, state)
			args := []string{"testdata/paste.py", c.dir, c.script, tc.command}
			for _, piece := range tc.pieces {
				args = append(args, hex.EncodeToString([]byte(piece)))
			}
			cmd := exec.Command("python3", args...)
			cmd.Env = c.env()
			out, err := cmd.CombinedOutput()
			if err != nil || !strings.HasSuffix(string(out), "safe 1\n") {
				t.Fatalf("%v\n%s", err, out)
			}
			if after := c.state()["changes"]; after != state["changes"] {
				t.Errorf("something was changed: %v, then %v", state["changes"], after)
			}
		})
	}
}

// TestSetupHalf: a script that was cut anywhere does nothing.
func TestSetupHalf(t *testing.T) {
	t.Parallel()
	c := newCloud(t, nil)
	whole, err := os.ReadFile(c.script)
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []int{1, 2, 3, 5, 8, 13, 21, 34, 55, 89} {
		if err := os.WriteFile(c.script, whole[:len(whole)*at/90], 0o644); err != nil {
			t.Fatal(err)
		}
		_, _ = c.run("make")
	}
	if err := os.WriteFile(c.script, whole[:len(whole)-len("main \"$@\"\n")], 0o644); err != nil {
		t.Fatal(err)
	}
	c.must("make")
	if n := c.state()["changes"]; n != 0.0 {
		t.Errorf("%v changes", n)
	}
}

func TestSetupOfARelease(t *testing.T) {
	t.Parallel()
	for _, bad := range [][2]string{{"0.2.80", programSum}, {"v0.2", programSum}, {"v0.2.80", "aa"}, {"v0.2.80'", programSum}} {
		if _, err := Setup(bad[0], bad[1]); err == nil {
			t.Error("accepted", bad)
		}
	}
	text, _ := Setup("v0.2.80", programSum)
	if left := regexp.MustCompile(`@[A-Z_0-9]+@`).FindAllString(text, -1); fmt.Sprint(left) != "[@RELAY_FILE@ @RELAY_FILE@]" {
		t.Error(left)
	}
	// The release's page gets each file by name.
	workflow, err := os.ReadFile("../../.github/workflows/release.yml")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"deploybot-relay-linux-amd64", "relay-setup.sh"} {
		if !regexp.MustCompile(`(?s)assets=\([^)]*dist/` + regexp.QuoteMeta(file) + `\s`).Match(workflow) {
			t.Errorf("release.yml does not publish %s", file)
		}
	}
	// The file in the repository itself is no release.
	c := newCloud(t, nil)
	if err := os.WriteFile(c.script, []byte(relaySetup), 0o644); err != nil {
		t.Fatal(err)
	}
	c.refused("not the script of a release", "make")
}

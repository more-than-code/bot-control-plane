package demo

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/more-than-code/product-kit/server/clientip"
	"github.com/more-than-code/product-kit/server/usage/price"
)

const (
	defaultListen = "127.0.0.1:8092"
	defaultModel  = "claude-haiku-5-5"
	// defaultChatDay is DEMO_CHAT_DAY_USD when it is not set.
	defaultChatDay = "5"
	// The limits on visits when their settings are not set.
	defaultVisitsDay  = 10
	defaultVisitsHour = 90
	defaultJoinsHour  = 20
	// maxVisits is the largest limit on visits a setting takes, so that a slip
	// of the pen is an error.
	maxVisits = 100_000
	// imageRepo is the only repository a seat ever runs. It is fixed here so
	// that a setting can choose a version of our image and never another image.
	imageRepo = "ghcr.io/more-than-code/deploybot-demo-app"
)

// version is one of the demo app's three published versions.
type version string

const (
	v1     version = "v1"
	v2     version = "v2"
	broken version = "broken"
)

type config struct {
	Listen string
	// PublicOrigin is the demo page's own origin, such as https://demo.example.com.
	PublicOrigin string
	// SeatDomain is the parent of the seats' addresses: seat 7 is s07.<SeatDomain>.
	SeatDomain string
	// APIOrigin serves the OAuth routes; MCPResource is the MCP server's /mcp URL.
	APIOrigin   string
	MCPResource string
	HostID      string
	// Digests are the three pinned images, by version.
	Digests       map[version]string
	TokenFile     string
	TurnstileSite string
	turnstileKey  string
	Proxies       []netip.Prefix
	Open          bool
	// VisitsDay is the visits an address may start in a day, VisitsHour the
	// visits all addresses may start in an hour, and JoinsHour how often an
	// address may join the line in an hour.
	VisitsDay, VisitsHour, JoinsHour int
	// chatKey is the chat's own Claude API key. Without it there is no chat.
	chatKey   string
	ChatModel string
	// ChatDay is what both chats together may cost in a UTC day, in micro-USD.
	ChatDay int64
	// keepKey lets this server hand ended chats to the API, and do nothing
	// else there. Without it no chat is kept.
	keepKey string
	// AskOff closes the chat of the page /ask alone.
	AskOff bool
	// Console shows visitors their own project in the real console, view only.
	Console bool
}

// image is the full reference of a version, always by digest.
func (c config) image(v version) string { return imageRepo + "@" + c.Digests[v] }

// versionOf names the version a digest is, or "" for any other digest.
func (c config) versionOf(digest string) version {
	for v, d := range c.Digests {
		if d == digest {
			return v
		}
	}
	return ""
}

var (
	digestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	uuidPattern   = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	domainPattern = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
)

// configFrom reads the settings and names every one that is missing or wrong.
// An error never holds a value.
func configFrom(getenv func(string) string) (config, error) {
	var bad []error
	get := func(name string) string { return strings.TrimSpace(getenv(name)) }
	match := func(name string, p *regexp.Regexp) string {
		v := get(name)
		if !p.MatchString(v) {
			bad = append(bad, fmt.Errorf("%s is missing or not valid", name))
		}
		return v
	}
	origin := func(name string) string {
		v, err := parseOrigin(get(name))
		if err != nil {
			bad = append(bad, fmt.Errorf("%s %w", name, err))
		}
		return v
	}
	some := func(name string) string {
		v := get(name)
		if v == "" {
			bad = append(bad, fmt.Errorf("%s is not set", name))
		}
		return v
	}
	limit := func(name string, unset int) int {
		v := get(name)
		if v == "" {
			return unset
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxVisits {
			bad = append(bad, fmt.Errorf("%s must be a whole number from 1 to %d", name, maxVisits))
		}
		return n
	}
	cfg := config{
		Listen:       get("DEMO_LISTEN"),
		PublicOrigin: origin("DEMO_PUBLIC_ORIGIN"),
		SeatDomain:   match("DEMO_SEAT_DOMAIN", domainPattern),
		APIOrigin:    origin("DEMO_API_ORIGIN"),
		MCPResource:  origin("DEMO_MCP_ORIGIN") + "/mcp",
		HostID:       match("DEMO_HOST_ID", uuidPattern),
		Digests: map[version]string{
			v1:     match("DEMO_IMAGE_V1", digestPattern),
			v2:     match("DEMO_IMAGE_V2", digestPattern),
			broken: match("DEMO_IMAGE_BROKEN", digestPattern),
		},
		TokenFile:     some("DEMO_TOKEN_FILE"),
		TurnstileSite: some("DEMO_TURNSTILE_SITE_KEY"),
		turnstileKey:  some("DEMO_TURNSTILE_SECRET"),
		// Only the exact word opens the demo, so a typo keeps it closed; the
		// same goes for the console.
		Open:      get("DEMO_OPEN") == "true",
		Console:   get("DEMO_CONSOLE") == "true",
		chatKey:   get("DEMO_CHAT_API_KEY"),
		ChatModel: get("DEMO_CHAT_MODEL"),
		keepKey:   get("DEMO_KEEP_CHATS_KEY"),

		VisitsDay:  limit("DEMO_VISITS_DAY", defaultVisitsDay),
		VisitsHour: limit("DEMO_VISITS_HOUR", defaultVisitsHour),
		JoinsHour:  limit("DEMO_JOINS_HOUR", defaultJoinsHour),
	}
	switch get("DEMO_ASK") {
	case "", "on":
	case "off":
		cfg.AskOff = true
	default:
		bad = append(bad, errors.New("DEMO_ASK must be on or off"))
	}
	if cfg.ChatModel == "" {
		cfg.ChatModel = defaultModel
	}
	if cfg.Listen == "" {
		cfg.Listen = defaultListen
	}
	if d := cfg.Digests; d[v1] == d[v2] || d[v1] == d[broken] || d[v2] == d[broken] {
		bad = append(bad, errors.New("DEMO_IMAGE_V1, DEMO_IMAGE_V2 and DEMO_IMAGE_BROKEN must differ"))
	}
	// Behind a proxy that is not listed every visitor would share one address,
	// and with it one seat, so the setting is required.
	proxies, err := clientip.ParsePrefixes(get("DEMO_TRUSTED_PROXIES"))
	if err != nil || len(proxies) == 0 {
		bad = append(bad, errors.New("DEMO_TRUSTED_PROXIES is missing or not valid"))
	}
	cfg.Proxies = proxies
	day := get("DEMO_CHAT_DAY_USD")
	if day == "" {
		day = defaultChatDay
	}
	if cfg.ChatDay, err = price.ParseUSD(day); err != nil {
		bad = append(bad, errors.New("DEMO_CHAT_DAY_USD must be an amount in US dollars, such as 5 or 2.50"))
	}
	return cfg, errors.Join(bad...)
}

// parseOrigin accepts https://host[:port], and http only on loopback for
// local development.
func parseOrigin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if raw == "" || err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("must be an origin such as https://app.example.com")
	}
	if u.Scheme != "https" && (u.Scheme != "http" || !loopback(u.Hostname())) {
		return "", errors.New("must start with https://")
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	a, err := netip.ParseAddr(host)
	return err == nil && a.IsLoopback()
}

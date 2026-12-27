// Package brandmail puts every email Deploybot sends in Product Kit's mail
// layout, with Deploybot's logo and colours (docs/spec-branded-emails.md). The
// words stay with the code that sends the mail.
package brandmail

import (
	"strings"

	"github.com/more-than-code/product-kit/server/mail"
)

// The colours of the approved design. They follow the console's tokens
// (console/src/app.css), as the #rrggbb values mail apps need.
var (
	light = mail.Colors{
		Page: "#eef1f6", Card: "#ffffff", Quiet: "#f4f6fa", Text: "#181d26", Muted: "#475060", Border: "#d3d9e3",
		Primary: "#2f509c", OnPrimary: "#ffffff", Bad: "#a3231f", Warning: "#7d5200",
	}
	dark = mail.Colors{
		Page: "#0f141a", Card: "#1c2534", Quiet: "#243044", Text: "#e8ecf4", Muted: "#a3adbd", Border: "#344055",
		Primary: "#83a8fa", OnPrimary: "#0f141a", Bad: "#ff8f8a", Warning: "#e0b06a",
	}
)

// Message writes one email of the server whose console is at origin. The logo
// comes from that console; without https, which the layout asks for, the
// email shows the name alone.
func Message(origin string, c mail.Content) (mail.Message, error) {
	b := mail.Brand{
		Name: "Deploybot", SiteURL: "https://deploybot.dev", Support: "support@deploybot.dev",
		Light: light, Dark: dark,
	}
	if strings.HasPrefix(origin, "https://") {
		b.LogoURL = strings.TrimRight(origin, "/") + "/brand/icon-192.png"
	}
	l, err := mail.NewLayout(b)
	if err != nil {
		return mail.Message{}, err
	}
	return l.Message(c)
}

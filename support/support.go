// Package support is what the assistant's chats share: the console's (api)
// and the public demo's (demo). Each brings its own rules, tools, prompt and key.
package support

import (
	"context"
	_ "embed"
	"errors"
	"regexp"
	"strings"

	sdk "github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/more-than-code/product-kit/server/llm/anthropic"
	"github.com/more-than-code/product-kit/server/privatetext"
)

//go:embed llms.txt
var facts string

// Facts is what Deploybot tells AI agents about itself, all that the assistants
// know of the product. A change that people notice updates llms.txt in the same
// pull request, so that a release's assistants know it (AGENTS.md); after the
// release, deploybot-site copies the file to static/llms.txt.
func Facts() string { return strings.TrimSpace(facts) }

// FeatureTopic is a topic of every assistant: the names under "Features" in the
// facts. The check before each answer knows the topics and not the facts, so it
// refused a question about a new feature, such as "how to set up a relay" (DD
// g2mp). Taken from the facts, the topic cannot fall behind them.
func FeatureTopic() string { return featureTopic(Facts()) }

func featureTopic(facts string) string {
	_, list, _ := strings.Cut(facts, "\n## Features\n")
	list, _, _ = strings.Cut(list, "\n## ")
	var names []string
	for line := range strings.Lines(list) {
		if line, ok := strings.CutPrefix(strings.TrimSpace(line), "- "); ok {
			line = strings.TrimRight(explained.ReplaceAllString(line, ""), ".")
			names = append(names, strings.ReplaceAll(line, ";", ","))
		}
	}
	return "Deploybot's features: what one is, how it works, how to set it up, turn it on or use it, and who can, asked most often without the name Deploybot, such as \"how to set up a relay\". They are: " + strings.Join(names, " | ")
}

// explained is what stands in brackets behind a feature's name.
var explained = regexp.MustCompile(` \([^()]*\)`)

// BasicsTopic is a topic of every assistant: the technical words that our pages
// use and the server basics around Deploybot. The check refused "what is SELinux"
// on the page that names it (DD ao0y). It describes the kind of question, and its
// words are only examples, so a new word on a page needs no change here.
const BasicsTopic = "what a technical word, tool or system means that Deploybot's pages use or that belongs to running apps on servers, asked most often as just \"what is ...\", \"how does ... work\" or \"what is the difference between ...\", without the name Deploybot and in any language or spelling: Linux and its distributions, the kernel, systemd, SELinux, Docker, containers, images, registries, volumes, processors such as ARM64, ports, networks, firewalls, SSH, DNS, domains, HTTPS and certificates, proxies, databases, backups, logs, environment variables, Git, CI, APIs, MCP, passkeys and AI agents are examples, and every other word of this kind counts too"

// BasicsAnswer is the line of each prompt on such a question. Without it the
// model has only the facts, which explain Deploybot and not Linux.
const BasicsAnswer = `- The facts do not explain general technical words, such as SELinux, systemd, DNS or a reverse proxy. When asked what one means, explain it from your own knowledge in one or two plain sentences, even when the question does not name Deploybot. Then say in one sentence what it has to do with running services with Deploybot, and there use only the facts; when they say nothing about it, leave that sentence out. Do not go on to a long guide, to homework or to code that has nothing to do with Deploybot.`

// PriceFact is what our AI chats say about the price (Joe, 2026-12-29), a line of
// each prompt.
const PriceFact = `- Price: Deploybot is free to use. You bring your own server. In Simplified Chinese: Deploybot 可以免费使用，服务器由你自己准备。In Traditional Chinese: Deploybot 可以免費使用，伺服器由你自備。Only when asked whether it stays free, or about paid plans or later prices, say that you don't know about future plans; never bring them up yourself.`

// VisitorChatsDayUSD is what the visitors' chats may cost in a day, in US dollars,
// when neither the page Server settings nor the demo server's own setting names an amount.
const VisitorChatsDayUSD = "5"

// AssistantName is the line of each prompt that fixes the one name of all our AI
// chats (console/docs/i18n-terms.md, "One name for the assistant").
const AssistantName = `Your name is Assistant, in Chinese 助手 (Simplified) or 助理 (Traditional). When you write about yourself or this chat, also in a report, say "the assistant", even when the person uses another name, such as support chat, support agent or deploy agent.`

// Client calls Anthropic's own address with this key, whatever the environment
// says.
func Client(key string) sdk.Client {
	return sdk.NewClient(option.WithoutEnvironmentDefaults(), option.WithAPIKey(key))
}

// ErrorKind is what may be logged of a failed model call: the provider's
// status, never its message, which can hold what the person wrote.
func ErrorKind(err error) any {
	if status := anthropic.ErrorStatus(err); status != 0 {
		return status
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "deadline"
	}
	return "other"
}

// PrivateText takes private details out of the visitors' chats that are kept
// (docs/spec-visitor-questions.md D6). The demo server and the API each run it.
// Deploybot's own pages stay, a visitor's address in the demo does not: a name
// here is exactly that name.
func PrivateText() (*privatetext.Cleaner, error) {
	return privatetext.New(privatetext.Options{
		Sites: []string{"deploybot.dev", "demo.deploybot.dev", "console.deploybot.dev", "mcp.deploybot.dev"},
		Hosts: []string{"github.com", "ghcr.io", "docker.com", "hub.docker.com", "docker.io", "claude.ai", "chatgpt.com", "gemini.google.com"},
	})
}

// AnswerLanguage is how each chat's prompt says which language to answer in.
// The space keeps a word that follows an address directly, as in Chinese, out of
// the link; the page leaves out punctuation itself (Product Kit, DD ejbn).
const AnswerLanguage = `- Answer in the language of the latest message, also when the earlier messages, a tool's result or your facts are in another one. Write all of a Chinese answer in the script of that message, Simplified or Traditional.
- Put a space between an address and a word after it, also in Chinese.`

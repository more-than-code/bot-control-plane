package tools

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/more-than-code/product-kit/server/feedback"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
)

// send_report (api-v1 v1.115, spec docs/spec-support-agent.md): a report about
// Deploybot itself. The name, the arguments and their limits are Product
// Kit's. The API redacts the text, limits the reports and sends them on.
func registerSendReport(server *mcp.Server, api *apiclient.Client) {
	addTool(server, &mcp.Tool{
		Name:  feedback.ToolSend,
		Title: "Report a problem or idea",
		Description: "Send a report about Deploybot itself to the people who make it: a problem (kind defect) or an idea (kind requirement). " +
			"Use it only when the person asks to report or suggest something, never on your own and never for a problem in their own app. " +
			"Show them the title and the details first, and send after they agree: it goes out at once. " +
			"Leave out passwords, keys, secret values, host names and addresses. " +
			"The report carries their role, such as project member, not their name or email; whoever runs this Deploybot can see who sent it, to answer them. " +
			"Returns id and the kind, title and details as they were sent, with anything that looked like a secret replaced: show these to the person. " +
			"The same text again on the same day is the same report. The server limits how many one person may send a day. " +
			"In the console, under Help and feedback (console_url), the person sees their reports, adds to them and deletes them. Does not contact any host.",
		Annotations: mutatingAnnotations(true),
		InputSchema: feedback.DraftSchema(),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		var in struct {
			Kind    string `json:"kind"`
			Title   string `json:"title"`
			Details string `json:"details"`
		}
		if err := decodeArgs(raw, &in); err != nil {
			return badRequest(err)
		}
		_, payload, fail, apiErr := callStatusErr(ctx, api, http.MethodPost, "/v1/reports", nil, in)
		if fail != nil {
			if apiErr != nil && apiErr.Code == feedback.CodeRateLimited {
				return toolError(apiErr.Code, "no more reports today: the server's limit for one day is reached. Send it tomorrow, or give the person support@deploybot.dev to write to")
			}
			return fail
		}
		var sent struct {
			ID        string `json:"id"`
			Kind      string `json:"kind"`
			Title     string `json:"title"`
			Details   string `json:"details"`
			CreatedAt string `json:"created_at"`
			Link      string `json:"console_url,omitempty"`
		}
		if json.Unmarshal(payload, &sent) != nil || !uuidPattern.MatchString(sent.ID) || sent.Title == "" {
			return toolError("error", "the report was sent, but the answer was not usable")
		}
		sent.Link = helpURL(api)
		out, err := json.Marshal(sent)
		if err != nil {
			return toolError("error", "the report was sent, but the answer was not usable")
		}
		return present(out, withLink("Sent: "+summaryField(sent.Title)+". Show the person the title and details as they were sent.", sent.Link))
	})
}

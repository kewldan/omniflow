package httpapi

import (
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/omniflow/omniflow/internal/panelpg"
	"github.com/omniflow/omniflow/internal/rbac"
)

// mountMarketing registers campaigns, segments, templates, suppressions, and
// the referral programme.
//
// Reading is behind marketing.read and every write behind marketing.write, with
// one exception: the referral programme is money. Changing what an invite pays
// is a commercial decision with a bill attached, so it sits behind
// settings.write alongside the other things that cost the installation money.
func (handlers *AdminHandlers) mountMarketing(secure chi.Router) {
	if handlers.operations == nil {
		return
	}

	secure.With(handlers.requirePermission(rbac.PermissionMarketingRead)).Group(func(read chi.Router) {
		read.Get("/marketing/segments", handlers.audienceSegments)
		read.Get("/marketing/templates", handlers.messageTemplates)
		read.Post("/marketing/audience/preview", handlers.previewAudience)
		read.Get("/marketing/campaigns", handlers.campaigns)
		read.Get("/marketing/campaigns/{campaignID}/tests", handlers.campaignTests)
		read.Get("/marketing/campaigns/{campaignID}/outcomes", handlers.campaignOutcomes)
		read.Get("/marketing/suppressions", handlers.suppressions)
		read.Get("/marketing/referrals", handlers.referralProgram)
		read.Get("/marketing/ad-campaigns", handlers.adCampaigns)
		read.Get("/marketing/ad-campaigns/{campaignID}/stats", handlers.adCampaignStats)
	})

	secure.With(handlers.requirePermission(rbac.PermissionMarketingWrite)).Group(func(write chi.Router) {
		write.Put("/marketing/segments", handlers.saveSegment)
		write.Put("/marketing/templates", handlers.saveTemplate)
		write.Post("/marketing/campaigns", handlers.createCampaign)
		write.Post("/marketing/campaigns/{campaignID}/state", handlers.setCampaignState)
		// Sending a test is a write even though it changes no campaign state:
		// it puts the campaign's copy into the operator group, and reading a
		// campaign should not be able to put anything anywhere.
		write.Post("/marketing/campaigns/{campaignID}/test", handlers.sendCampaignTest)
		write.Put("/marketing/suppressions", handlers.suppress)
		write.Delete("/marketing/suppressions/{customerID}", handlers.unsuppress)
		write.Put("/marketing/ad-campaigns", handlers.saveAdCampaign)
	})

	secure.With(handlers.requirePermission(rbac.PermissionSettingsWrite)).Group(func(write chi.Router) {
		write.Put("/marketing/referrals", handlers.saveReferralProgram)
	})
}

func (handlers *AdminHandlers) audienceSegments(writer http.ResponseWriter, request *http.Request) {
	segments, err := handlers.operations.Segments(request.Context())
	handlers.respond(writer, request, map[string]any{"items": segments}, err)
}

func (handlers *AdminHandlers) saveSegment(writer http.ResponseWriter, request *http.Request) {
	var body panelpg.AudienceSegment
	if !decodeJSON(writer, request, &body) {
		return
	}
	segment, err := handlers.operations.SaveSegment(request.Context(), body, actorFrom(request))
	handlers.respond(writer, request, segment, err)
}

func (handlers *AdminHandlers) messageTemplates(writer http.ResponseWriter, request *http.Request) {
	templates, err := handlers.operations.Templates(request.Context())
	handlers.respond(writer, request, map[string]any{"items": templates}, err)
}

func (handlers *AdminHandlers) saveTemplate(writer http.ResponseWriter, request *http.Request) {
	var body panelpg.MessageTemplate
	if !decodeJSON(writer, request, &body) {
		return
	}
	template, err := handlers.operations.SaveTemplate(request.Context(), body, actorFrom(request))
	handlers.respond(writer, request, template, err)
}

func (handlers *AdminHandlers) campaigns(writer http.ResponseWriter, request *http.Request) {
	list, err := handlers.operations.Campaigns(request.Context(), queryInt(request, "limit"))
	handlers.respond(writer, request, map[string]any{"items": list}, err)
}

func (handlers *AdminHandlers) createCampaign(writer http.ResponseWriter, request *http.Request) {
	var body struct {
		Name       string `json:"name"`
		TemplateID string `json:"templateId"`
		SegmentID  string `json:"segmentId"`
		Channel    string `json:"channel"`
	}
	if !decodeJSON(writer, request, &body) {
		return
	}
	// A campaign is created in draft. Scheduling it is a second, separate call,
	// so the estimated audience is something an operator sees before they commit
	// rather than after.
	campaign, err := handlers.operations.CreateCampaignOn(
		request.Context(), body.Channel, body.Name, body.TemplateID, body.SegmentID, actorFrom(request))
	handlers.respond(writer, request, campaign, err)
}

// campaignTests lists the test sends a campaign has already had.
//
// The screen needs them because a test is asynchronous: the panel queues it and
// the bot delivers it, so without the record the button would look as though it
// had done nothing until a message appeared in another application.
func (handlers *AdminHandlers) campaignTests(writer http.ResponseWriter, request *http.Request) {
	tests, err := handlers.operations.CampaignTests(
		request.Context(), chi.URLParam(request, "campaignID"), queryInt(request, "limit"))
	handlers.respond(writer, request, map[string]any{"items": tests}, err)
}

// campaignOutcomes is the campaign's results broken down by reason: why each
// recipient was skipped or failed. Counts only, so marketing.read suffices.
func (handlers *AdminHandlers) campaignOutcomes(writer http.ResponseWriter, request *http.Request) {
	outcomes, err := handlers.operations.CampaignOutcomes(request.Context(), chi.URLParam(request, "campaignID"))
	handlers.respond(writer, request, map[string]any{"items": outcomes}, err)
}

// sendCampaignTest queues one copy of the campaign's message for the operators.
//
// It is refused for a campaign that has completed or been cancelled. A test
// exists to be read while the decision to send is still open, and rendering the
// copy into the operator group for a campaign that will never run again would
// read as though it might.
func (handlers *AdminHandlers) sendCampaignTest(writer http.ResponseWriter, request *http.Request) {
	var body struct {
		// Locale picks which of the template's two languages to render. There is
		// no default: an operator reviewing Russian copy should not have to
		// discover that the test showed them the English.
		Locale string `json:"locale"`
	}
	if !decodeJSON(writer, request, &body) {
		return
	}
	test, err := handlers.operations.SendCampaignTest(
		request.Context(), chi.URLParam(request, "campaignID"), body.Locale, actorFrom(request))
	handlers.respond(writer, request, test, err)
}

func (handlers *AdminHandlers) setCampaignState(writer http.ResponseWriter, request *http.Request) {
	var body struct {
		State string `json:"state"`
		// ScheduledFor is required to schedule and ignored otherwise. The
		// service refuses a schedule without one rather than defaulting to now,
		// because "send immediately" and "somebody forgot the date" must not be
		// the same request.
		ScheduledFor *time.Time `json:"scheduledFor"`
	}
	if !decodeJSON(writer, request, &body) {
		return
	}
	// Drafting and sending are separate decisions: starting or scheduling a
	// broadcast needs marketing.send on top of the route's marketing.write.
	if (body.State == "running" || body.State == "scheduled") &&
		!handlers.allowed(writer, request, rbac.PermissionMarketingSend) {
		return
	}
	campaign, err := handlers.operations.SetCampaignState(
		request.Context(), chi.URLParam(request, "campaignID"),
		body.State, body.ScheduledFor, actorFrom(request))
	handlers.respond(writer, request, campaign, err)
}

func (handlers *AdminHandlers) suppressions(writer http.ResponseWriter, request *http.Request) {
	list, err := handlers.operations.Suppressions(request.Context(), queryInt(request, "limit"))
	handlers.respond(writer, request, map[string]any{"items": list}, err)
}

func (handlers *AdminHandlers) suppress(writer http.ResponseWriter, request *http.Request) {
	var body struct {
		CustomerID string `json:"customerId"`
		Reason     string `json:"reason"`
		Note       string `json:"note"`
	}
	if !decodeJSON(writer, request, &body) {
		return
	}
	err := handlers.operations.Suppress(
		request.Context(), body.CustomerID, body.Reason, body.Note, actorFrom(request))
	handlers.respond(writer, request, map[string]any{"suppressed": true}, err)
}

func (handlers *AdminHandlers) unsuppress(writer http.ResponseWriter, request *http.Request) {
	err := handlers.operations.Unsuppress(
		request.Context(), chi.URLParam(request, "customerID"), actorFrom(request))
	handlers.respond(writer, request, map[string]any{"removed": true}, err)
}

func (handlers *AdminHandlers) referralProgram(writer http.ResponseWriter, request *http.Request) {
	program, err := handlers.operations.ReferralProgram(request.Context())
	handlers.respond(writer, request, program, err)
}

func (handlers *AdminHandlers) saveReferralProgram(
	writer http.ResponseWriter, request *http.Request,
) {
	var body panelpg.ReferralProgram
	if !decodeJSON(writer, request, &body) {
		return
	}
	program, err := handlers.operations.SaveReferralProgram(
		request.Context(), body, actorFrom(request))
	handlers.respond(writer, request, program, err)
}

func (handlers *AdminHandlers) adCampaigns(writer http.ResponseWriter, request *http.Request) {
	items, err := handlers.operations.AdCampaigns(request.Context())
	payload := map[string]any{"items": items}
	// A campaign link can open the Mini App directly once the bot has one.
	if handlers.customerAuth != nil {
		if link := handlers.customerAuth.MiniAppLink(request.Context()); link != "" {
			payload["appLink"] = link
		}
	}
	handlers.respond(writer, request, payload, err)
}

// adCampaignStats is one campaign's report: totals, conversions, and a series
// of the last ?days= days (default 30, at most 365) for the chart.
func (handlers *AdminHandlers) adCampaignStats(writer http.ResponseWriter, request *http.Request) {
	days, _ := strconv.Atoi(request.URL.Query().Get("days"))
	stats, err := handlers.operations.AdCampaignStats(request.Context(), chi.URLParam(request, "campaignID"), days)
	handlers.respond(writer, request, stats, err)
}

func (handlers *AdminHandlers) saveAdCampaign(writer http.ResponseWriter, request *http.Request) {
	var body panelpg.AdCampaign
	if !decodeJSON(writer, request, &body) {
		return
	}
	campaign, err := handlers.operations.SaveAdCampaign(request.Context(), body, actorFrom(request))
	handlers.respond(writer, request, campaign, err)
}

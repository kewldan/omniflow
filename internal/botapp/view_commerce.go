package botapp

import (
	"fmt"
	"html"
	"strings"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/omniflow/omniflow/internal/commerce"
)

// plansView lists the catalog with the comparison facts a customer needs before
// opening a plan: period, traffic, devices, and price in one line each.
//
// `forNew` marks the catalogue opened from "Add a subscription"; each plan
// button then carries the flag so the intent survives to the checkout.
func plansView(locale Locale, plans []Plan, currency string, forNew bool) View {
	if len(plans) == 0 {
		return View{Text: text(locale, "plans.empty", currency), Keyboard: keyboard(row(callbackButton(text(locale, "action.back"), routeHome))), RetryRoute: routePlans}
	}
	lines := make([]string, 0, len(plans)+1)
	title := text(locale, "plans.title")
	for _, plan := range plans {
		if len(plan.Periods) > 0 {
			title += " " + text(locale, "plans.pickPeriod")
			break
		}
	}
	lines = append(lines, title)
	rows := make([][]models.InlineKeyboardButton, 0, len(plans)+1)
	for _, plan := range plans {
		badge := ""
		// A trial named just "Free trial" would otherwise say it twice.
		if trial := text(locale, "plans.trialBadge"); plan.Kind == "trial" {
			badge = " " + trial
			if mark, name, found := strings.Cut(trial, " "); found && strings.EqualFold(name, strings.TrimSpace(plan.Name)) {
				badge = " " + mark
			}
		}
		if plan.Highlighted {
			badge += " " + text(locale, "plans.highlightBadge")
		}
		lines = append(lines, fmt.Sprintf("\n<b>%s</b>%s\n%s", html.EscapeString(plan.Name), badge, planFacts(locale, plan)))
		label := text(locale, "plans.row", truncateRunes(plan.Name, 24), formatMoney(plan.AmountMinor, plan.Currency))
		if choices := planPeriodChoices(plan, plan.Periods); len(choices) > 1 {
			lowest := choices[0].amountMinor
			for _, choice := range choices {
				lowest = min(lowest, choice.amountMinor)
			}
			label = text(locale, "plans.rowFrom", truncateRunes(plan.Name, 24), formatMoney(lowest, plan.Currency))
		}
		if plan.Highlighted {
			label = "🔥 " + label
		}
		rows = append(rows, row(actionButton(label, withNewSubscriptionFlag("plan:"+plan.PlanVersionID, forNew))))
	}
	rows = append(rows, row(callbackButton(text(locale, "action.refresh"), routePlans), callbackButton(text(locale, "action.back"), routeHome)))
	return View{Text: strings.Join(lines, "\n"), Keyboard: keyboard(rows...), RetryRoute: routePlans}
}

// planFacts is what a plan gives and costs. A plan sold for several periods
// lists every one with its price: naming only its own period made the longer
// ones, and an offer on them, look as if they did not exist.
func planFacts(locale Locale, plan Plan) string {
	traffic := text(locale, "plans.traffic", trafficAllowance(locale, plan.TrafficAllowanceBytes))
	devices := text(locale, "plans.devices", deviceAllowance(locale, plan.DeviceLimit))
	choices := planPeriodChoices(plan, plan.Periods)
	if len(choices) == 1 {
		return strings.Join([]string{
			text(locale, "plans.duration", formatDuration(locale, plan.Duration)),
			traffic, devices,
			text(locale, "plans.price", formatMoney(plan.AmountMinor, plan.Currency)),
		}, "\n")
	}
	lines := []string{traffic, devices, text(locale, "plans.periods")}
	for _, choice := range choices {
		lines = append(lines, "• "+periodPriceLabel(locale, choice, plan.Currency))
	}
	return strings.Join(lines, "\n")
}

// planView shows one plan with its eligibility, policies, and the actions the
// configured policy actually permits.
func planView(locale Locale, plan Plan, entitlement Entitlement, termsURL string, trialReason string, forNew bool) View {
	sections := []string{
		text(locale, "plan.title", html.EscapeString(plan.Name)),
	}
	if description := strings.TrimSpace(plan.Description); description != "" {
		sections = append(sections, html.EscapeString(description))
	}
	sections = append(sections, planFacts(locale, plan))
	policies := []string{
		text(locale, "plan.policyUpgrade", policyLabel(locale, plan.UpgradePolicy)),
		text(locale, "plan.policyDowngrade", policyLabel(locale, plan.DowngradePolicy)),
		text(locale, "plan.policyCancellation", policyLabel(locale, plan.CancellationPolicy)),
	}
	if plan.GracePeriod > 0 {
		policies = append(policies, text(locale, "plan.grace", formatDuration(locale, plan.GracePeriod)))
	}
	sections = append(sections, strings.Join(policies, "\n"))
	if trialReason != "" {
		sections = append(sections, text(locale, "trial.rejected", text(locale, "trial."+trialReason)))
	}
	sections = append(sections, text(locale, "plan.terms"))

	rows := make([][]models.InlineKeyboardButton, 0, 5)
	for _, choice := range planActions(locale, plan, entitlement, trialReason, forNew) {
		rows = append(rows, row(actionButton(choice.label, withNewSubscriptionFlag("buy:"+plan.PlanVersionID+":"+choice.operation, forNew))))
	}
	if safeURL(termsURL) {
		rows = append(rows, row(models.InlineKeyboardButton{Text: text(locale, "action.terms"), URL: termsURL}))
	}
	back := callbackButton(text(locale, "action.back"), routePlans)
	if forNew {
		back = actionButton(text(locale, "action.back"), "sub-new")
	}
	rows = append(rows, row(back))
	return View{Text: strings.Join(sections, "\n\n"), Keyboard: keyboard(rows...), RetryRoute: routePlans}
}

// withNewSubscriptionFlag appends the new-subscription marker to a callback
// when the flow was opened from "Add a subscription".
func withNewSubscriptionFlag(action string, forNew bool) string {
	if !forNew {
		return action
	}
	return action + ":" + newSubscriptionFlag
}

type planAction struct{ label, operation string }

// planActions decides which purchase paths a plan offers. The rule lives in
// planOperations; this only attaches the labels and handles the trial, whose
// availability is a rule of its own evaluated before the page is rendered.
func planActions(locale Locale, plan Plan, entitlement Entitlement, trialReason string, forNew bool) []planAction {
	if plan.Kind == "trial" {
		if trialReason != "" {
			return nil
		}
		return []planAction{{text(locale, "plan.trial"), "purchase"}}
	}
	labels := map[string]string{
		"purchase": "plan.buy", "extension": "plan.renew",
		"upgrade": "plan.upgrade", "downgrade": "plan.downgrade",
	}
	operations := planOperations(plan, holdingFrom(entitlement, time.Now()), forNew)
	actions := make([]planAction, 0, len(operations))
	for _, operation := range operations {
		actions = append(actions, planAction{text(locale, labels[operation]), operation})
	}
	return actions
}

// paymentMethodView offers only the adapters that are enabled and can settle a
// currency the plan is priced in. `back` is the action the Back button leads
// to; empty means the plan page.
func paymentMethodView(locale Locale, plan Plan, choices []PaymentChoice, back string) View {
	if back == "" {
		back = "plan:" + plan.PlanVersionID
	}
	if len(choices) == 0 {
		return View{Text: text(locale, "pay.none"), Keyboard: keyboard(row(callbackButton(text(locale, "action.back"), routePlans)))}
	}
	rows := make([][]models.InlineKeyboardButton, 0, len(choices)+1)
	for _, choice := range choices {
		label := text(locale, "pay.option", choiceLabel(locale, choice), formatMoney(choice.AmountMinor, choice.Currency))
		rows = append(rows, row(actionButton(label, "pm:"+choiceKey(choice)+":"+choice.Currency)))
	}
	rows = append(rows, row(actionButton(text(locale, "action.back"), back)))
	return View{Text: text(locale, "pay.choose"), Keyboard: keyboard(rows...)}
}

// choiceKey is a choice's button identity, provider[.method].
func choiceKey(choice PaymentChoice) string {
	if choice.Key != "" {
		return choice.Key
	}
	return choice.Provider
}

// choiceLabel is what a payment button says: the operator's name for it when
// they wrote one, else the provider's name with the method beside it.
func choiceLabel(locale Locale, choice PaymentChoice) string {
	if name := choice.Presentation.Name(string(locale)); name != "" {
		return name
	}
	label := providerLabel(locale, choice.Provider)
	if choice.Method == "" {
		return label
	}
	method := text(locale, "pay.method."+choice.Method)
	if method == "pay.method."+choice.Method {
		method = strings.ToUpper(choice.Method)
	}
	return label + " · " + method
}

// topUpChoices keeps the buttons whose operator-set bounds accept an amount.
func topUpChoices(choices []PaymentChoice, amountMinor int64) []PaymentChoice {
	kept := make([]PaymentChoice, 0, len(choices))
	for _, choice := range choices {
		if choice.Presentation.Accepts(amountMinor) {
			kept = append(kept, choice)
		}
	}
	return kept
}

func providerLabel(locale Locale, provider string) string {
	label := text(locale, "pay."+provider)
	if label == "pay."+provider {
		return provider
	}
	return label
}

// checkoutView is the confirmation screen: the exact breakdown the customer is
// agreeing to, plus the promo and wallet controls that change it.
func checkoutView(locale Locale, plan Plan, session CheckoutSession, quote commerce.CheckoutQuote, addonsAvailable bool) View {
	lines := []string{
		text(locale, "checkout.title"),
		"",
		text(locale, "checkout.plan", html.EscapeString(plan.Name)),
		text(locale, "checkout.period", formatDuration(locale, checkoutDuration(plan, session))),
		text(locale, "checkout.method", providerLabel(locale, session.Provider)),
		"",
		text(locale, "checkout.subtotal", formatMoney(quote.Subtotal.Amount, quote.Subtotal.Currency)),
	}
	if quote.DiscountMinor > 0 {
		lines = append(lines, text(locale, "checkout.discount", formatMoney(quote.DiscountMinor, quote.Subtotal.Currency)))
		if quote.LoyaltyDiscountMinor > 0 {
			lines = append(lines, text(locale, "checkout.loyaltyDiscount", formatMoney(quote.LoyaltyDiscountMinor, quote.Subtotal.Currency)))
		}
	}
	if quote.AddonMinor > 0 {
		lines = append(lines, text(locale, "checkout.addons", formatMoney(quote.AddonMinor, quote.Subtotal.Currency)))
	}
	if quote.CreditMinor > 0 {
		// A prorated plan change hands back what is left of the current
		// period; the line says how much time that was.
		lines = append(lines, text(locale, "checkout.credit", formatDuration(locale, time.Duration(quote.CreditRemainingSeconds)*time.Second), formatMoney(quote.CreditAppliedMinor, quote.Subtotal.Currency)))
		if quote.CreditToWalletMinor > 0 {
			lines = append(lines, text(locale, "checkout.creditToWallet", formatMoney(quote.CreditToWalletMinor, quote.Subtotal.Currency)))
		}
	}
	if quote.WalletAppliedMinor > 0 || quote.WalletBalanceMinor > 0 {
		lines = append(lines, text(locale, "checkout.wallet", formatMoney(quote.WalletAppliedMinor, quote.Subtotal.Currency), formatMoney(quote.WalletBalanceMinor, quote.Subtotal.Currency)))
	}
	if quote.ExternalMinor == 0 {
		lines = append(lines, text(locale, "checkout.free"))
	} else {
		lines = append(lines, text(locale, "checkout.total", formatMoney(quote.ExternalMinor, quote.Subtotal.Currency)))
	}
	if quote.PromoRejection != "" {
		lines = append(lines, "", text(locale, "promo.rejected", text(locale, "promo."+quote.PromoRejection)))
	}
	lines = append(lines, text(locale, "plan.terms"))

	promoRow := row(actionButton(text(locale, "checkout.promoAdd"), "promo"))
	if quote.PromoCode != "" {
		promoRow = row(actionButton(text(locale, "checkout.promoOn", quote.PromoCode), "promo"), actionButton(text(locale, "checkout.promoOff"), "promo-clear"))
	}
	walletLabel := text(locale, "checkout.walletOff")
	if session.ApplyWallet {
		walletLabel = text(locale, "checkout.walletOn")
	}
	rows := [][]models.InlineKeyboardButton{
		row(actionButton(text(locale, "checkout.pay"), "confirm")),
		promoRow,
	}
	if quote.WalletBalanceMinor > 0 {
		rows = append(rows, row(actionButton(walletLabel, "wallet-toggle")))
	}
	if addonsAvailable {
		rows = append(rows, row(actionButton(text(locale, "addon.title.short"), "checkout-addons")))
	}
	// An order the wallet cannot cover can be saved instead of abandoned: the
	// customer tops up and it is bought automatically once the balance is there.
	if quote.ExternalMinor > 0 {
		rows = append(rows, row(actionButton(text(locale, "cart.save"), "cart-save")))
	}
	rows = append(rows,
		// Changing the method keeps the checkout: reopening it through the plan
		// page would lose the promo code, add-ons, wallet toggle, squads, and the
		// subscription being renewed.
		row(actionButton(text(locale, "checkout.changeMethod"), "pm-change")),
		row(callbackButton(text(locale, "action.cancel"), routePlans)),
	)
	return View{Text: strings.Join(lines, "\n"), Keyboard: keyboard(rows...)}
}

// promoPromptView asks for a promo code and always offers a way out.
func promoPromptView(locale Locale) View {
	return View{Text: text(locale, "promo.prompt"), Keyboard: keyboard(row(actionButton(text(locale, "action.cancel"), "checkout")))}
}

// orderNeedsPaymentStart reports whether a pending order screen would otherwise
// have nothing to pay with: no hosted page to open, no Stars invoice to send,
// and no manual payment an operator is waiting to confirm.
func orderNeedsPaymentStart(order OrderSummary) bool {
	if !orderAwaitsPayment(order) {
		return false
	}
	if safeURL(order.CheckoutURL) || order.Provider == "telegram_stars" {
		return false
	}
	if order.Provider == "manual" && order.PaymentIntentID != "" && !paymentIntentDead(order.PaymentStatus) {
		return false
	}
	return true
}

// orderPaymentMethodView asks which method should settle an existing order.
// It is the checkout's method screen for an order that already exists, which
// is why the price beside each method is what the order still owes rather
// than a plan's list price.
//
// The callback carries the order and the method but not the currency: the
// order's currency is fixed, and Telegram caps callback data at 64 bytes, which
// `order-pm`, a UUID, and the longest provider name exactly fill.
func orderPaymentMethodView(locale Locale, order OrderSummary, choices []PaymentChoice) View {
	if len(choices) == 0 {
		return View{Text: text(locale, "pay.none"), Keyboard: keyboard(row(actionButton(text(locale, "action.back"), "order:"+order.ID)))}
	}
	rows := make([][]models.InlineKeyboardButton, 0, len(choices)+1)
	for _, choice := range choices {
		label := text(locale, "pay.option", choiceLabel(locale, choice), formatMoney(choice.AmountMinor, choice.Currency))
		if choice.Method == "" {
			rows = append(rows, row(actionButton(label, "order-pm:"+order.ID+":"+choice.Provider)))
		} else {
			rows = append(rows, row(actionButton(label, "opm:"+compactID(order.ID)+":"+choiceKey(choice))))
		}
		if choice.CanSaveMethod {
			saveLabel := text(locale, "pay.optionSave", choiceLabel(locale, choice))
			rows = append(rows, row(actionButton(saveLabel, "opms:"+compactID(order.ID)+":"+choiceKey(choice))))
		}
	}
	rows = append(rows, row(actionButton(text(locale, "action.back"), "order:"+order.ID)))
	return View{Text: text(locale, "pay.choose"), Keyboard: keyboard(rows...)}
}

// paymentStartFailedView is shown when the provider refused to open a payment.
// The order exists, so "try again" starts the payment again rather than
// reopening a screen with nothing to pay with.
func paymentStartFailedView(locale Locale, orderID string) View {
	return View{
		Text: text(locale, "error.payment"),
		Keyboard: keyboard(
			row(actionButton(text(locale, "action.retry"), "pay:"+orderID)),
			row(actionButton(text(locale, "payment.otherMethod"), "pay:"+orderID+":pick")),
			row(callbackButton(text(locale, "menu.orders"), routeOrders)),
		),
	}
}

// ordersView lists order history with the payment and refund state of each.
func ordersView(locale Locale, zone *time.Location, orders []OrderSummary) View {
	if len(orders) == 0 {
		return View{Text: text(locale, "orders.empty"), Keyboard: keyboard(row(callbackButton(text(locale, "menu.plans"), routePlans)), row(callbackButton(text(locale, "action.back"), routeHome))), RetryRoute: routeOrders}
	}
	lines := []string{text(locale, "orders.title"), ""}
	rows := make([][]models.InlineKeyboardButton, 0, len(orders)+1)
	for _, order := range orders {
		state := text(locale, "state."+string(order.State))
		lines = append(lines, fmt.Sprintf("• %s · <b>%s</b> · %s · %s",
			formatDate(locale, zone, order.CreatedAt), html.EscapeString(order.PlanName),
			formatMoney(order.SubtotalMinor-order.DiscountMinor, order.Currency), state))
		label := text(locale, "orders.row", shortID(order.ID), truncateRunes(order.PlanName, 16), state)
		rows = append(rows, row(actionButton(label, "order:"+order.ID)))
	}
	rows = append(rows, row(callbackButton(text(locale, "action.refresh"), routeOrders), callbackButton(text(locale, "action.back"), routeHome)))
	return View{Text: strings.Join(lines, "\n"), Keyboard: keyboard(rows...), RetryRoute: routeOrders}
}

// orderDetailView shows one order with its receipt and refund state.
func orderDetailView(locale Locale, zone *time.Location, order OrderSummary, refunds []RefundStatus) View {
	body := text(locale, "orders.detail", shortID(order.ID), html.EscapeString(order.PlanName),
		formatDate(locale, zone, order.CreatedAt), text(locale, "state."+string(order.State)),
		formatMoney(order.SubtotalMinor-order.DiscountMinor, order.Currency),
		formatMoney(order.PaidMinor, order.Currency))
	for _, refund := range refunds {
		body += text(locale, "orders.refund", formatMoney(refund.AmountMinor, refund.Currency), refund.Status)
	}
	rows := make([][]models.InlineKeyboardButton, 0, 4)
	if safeURL(order.ReceiptURL) {
		rows = append(rows, row(models.InlineKeyboardButton{Text: text(locale, "orders.receipt"), URL: order.ReceiptURL}))
	}
	if order.State == commerce.OrderPending || order.State == commerce.OrderDraft {
		rows = append(rows, row(actionButton(text(locale, "checkout.pay"), "order:"+order.ID)))
		rows = append(rows, row(actionButton(text(locale, "orders.cancel"), "order-cancel:"+order.ID)))
	}
	rows = append(rows, row(callbackButton(text(locale, "action.back"), routeOrders), callbackButton(text(locale, "action.menu"), routeHome)))
	return View{Text: body, Keyboard: keyboard(rows...)}
}

// walletView shows the balance and the customer's own ledger history.
func walletView(locale Locale, zone *time.Location, balanceMinor, reservedMinor int64, currency string, entries []WalletEntry, topUpEnabled bool) View {
	body := text(locale, "wallet.title", formatMoney(balanceMinor, currency))
	if reservedMinor > 0 {
		// Money an unpaid order holds is not gone, and the customer can get it
		// back by cancelling that order — which is why the line says so.
		body += text(locale, "wallet.reserved", formatMoney(reservedMinor, currency))
	}
	if len(entries) == 0 {
		body += text(locale, "wallet.empty")
	} else {
		lines := make([]string, 0, len(entries)+1)
		lines = append(lines, "")
		for _, entry := range entries {
			amount := formatMoney(entry.AmountMinor, entry.Currency)
			if entry.AmountMinor > 0 {
				amount = "+" + amount
			}
			lines = append(lines, "• "+text(locale, "wallet.entry", formatDate(locale, zone, entry.OccurredAt), text(locale, "wallet."+entry.Type), amount))
		}
		body += "\n" + strings.Join(lines, "\n")
	}
	rows := make([][]models.InlineKeyboardButton, 0, 3)
	if topUpEnabled {
		rows = append(rows, row(callbackButton(text(locale, "menu.topup"), routeTopUp)))
	}
	rows = append(rows, row(callbackButton(text(locale, "action.refresh"), routeWallet), callbackButton(text(locale, "action.back"), routeHome)))
	return View{Text: body, Keyboard: keyboard(rows...), RetryRoute: routeWallet}
}

// lifecycleNotice explains the current subscription phase in plain language.
func lifecycleNotice(locale Locale, zone *time.Location, phase commerce.SubscriptionPhase, entitlement Entitlement) string {
	switch phase {
	case commerce.PhaseProvisioning:
		return text(locale, "life.provisioning")
	case commerce.PhaseGrace:
		return text(locale, "life.grace", formatDate(locale, zone, entitlement.EndsAt), formatDate(locale, zone, entitlement.EndsAt.Add(entitlement.GracePeriod)))
	case commerce.PhaseLimited:
		return text(locale, "life.limited")
	case commerce.PhaseExpired:
		return text(locale, "life.expired")
	case commerce.PhaseDisabled:
		return text(locale, "life.disabled")
	case commerce.PhasePaused:
		return text(locale, "life.paused")
	case commerce.PhaseFailed:
		return text(locale, "life.failed")
	case commerce.PhaseNone:
		return text(locale, "life.none")
	default:
		return ""
	}
}

func trafficAllowance(locale Locale, bytes *int64) string {
	if bytes == nil || *bytes <= 0 {
		return text(locale, "plans.unlimited")
	}
	return formatBytes(*bytes)
}

func deviceAllowance(locale Locale, limit *int32) string {
	if limit == nil || *limit <= 0 {
		return text(locale, "plans.unlimited")
	}
	return fmt.Sprintf("%d", *limit)
}

// shortID renders an identifier compactly without making it ambiguous: the
// first block of a UUID is enough for a customer to quote to support.
func shortID(id string) string {
	if index := strings.Index(id, "-"); index > 0 {
		return id[:index]
	}
	return truncateRunes(id, 8)
}

// channelGateView asks a customer to join the channels a purchase requires.
//
// It names each channel and links to it. "Requirements not met" is accurate and
// useless: a customer who cannot see what to do simply leaves, and the
// installation loses the sale it was trying to condition.
//
// The retry button returns to the purchase that was interrupted rather than
// starting over, because it is still there — nothing was cancelled, and
// re-entering a plan, a promo code, and a payment method to satisfy a
// subscription requirement is how a requirement becomes an abandonment.
// `retry` names that action; empty means the checkout summary.
func channelGateView(locale Locale, gate PurchaseGate, retry string) View {
	if retry == "" {
		retry = "checkout"
	}
	lines := []string{text(locale, "channels.required")}
	rows := make([][]models.InlineKeyboardButton, 0, len(gate.Missing)+1)
	for _, requirement := range gate.Missing {
		lines = append(lines, "• "+html.EscapeString(requirement.Title))
		if safeURL(requirement.InviteURL) {
			rows = append(rows, row(models.InlineKeyboardButton{
				Text: text(locale, "channels.open", requirement.Title),
				URL:  requirement.InviteURL,
			}))
		}
	}
	rows = append(rows, row(actionButton(text(locale, "channels.retry"), retry)))
	return View{Text: strings.Join(lines, "\n"), Keyboard: keyboard(rows...)}
}

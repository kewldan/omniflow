package botapp

import (
	"fmt"
	"html"
	"math"
	"net/url"
	"strings"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/omniflow/omniflow/internal/devicenames"
	"github.com/omniflow/omniflow/internal/remnawave"
)

type Locale string

const (
	LocaleEnglish Locale = "en"
	LocaleRussian Locale = "ru"
	// The three languages added for Bedolaga parity. Their catalogues are
	// partial and machine-translated (see messages_extra.go); a key with no
	// translation falls back to English.
	LocaleUkrainian Locale = "uk"
	LocaleChinese   Locale = "zh"
	LocalePersian   Locale = "fa"
)

type View struct {
	Text       string
	Keyboard   *models.InlineKeyboardMarkup
	RetryRoute string
	// Photo is an https picture sent with the message: as its caption when
	// the text fits Telegram's caption limit, above it otherwise.
	Photo string
	// Preview is an https picture shown as the message's large link preview
	// above the text. Unlike Photo it survives editing a screen in place,
	// which is how a news post's cover is shown.
	Preview string
}

func localeFrom(code string) Locale {
	policy := activeLanguages()
	if policy.only != "" {
		return policy.only
	}
	detected := Locale("")
	switch lower := strings.ToLower(code); {
	case strings.HasPrefix(lower, "ru"):
		detected = LocaleRussian
	case strings.HasPrefix(lower, "en"):
		detected = LocaleEnglish
	case strings.HasPrefix(lower, "uk"), strings.HasPrefix(lower, "ua"):
		detected = LocaleUkrainian
	case strings.HasPrefix(lower, "zh"):
		detected = LocaleChinese
	case strings.HasPrefix(lower, "fa"):
		detected = LocalePersian
	}
	if detected != "" && languageOffered(detected) {
		return detected
	}
	return policy.fallback
}

func loadingView(locale Locale) View {
	if locale == LocaleRussian {
		return View{Text: "⏳ <b>Обновляем данные…</b>"}
	}
	return View{Text: "⏳ <b>Refreshing your data…</b>"}
}

func homeView(locale Locale, zone *time.Location, user remnawave.User) View {
	return homeMenuView(locale, zone, user, MenuState{}, "")
}

// homeMenuView renders the account overview. The menu adapts to whether the
// commerce surface is enabled, and notice carries any lifecycle explanation the
// customer needs to read before choosing an action.
func homeMenuView(locale Locale, zone *time.Location, user remnawave.User, menu MenuState, notice string) View {
	status := statusLabel(locale, user.Status)
	traffic := trafficLine(locale, user.Traffic.UsedBytes, user.TrafficLimitBytes)
	expires := formatDate(locale, zone, user.ExpireAt)
	until := fmt.Sprintf("📅 Until: <b>%s</b>", expires)
	if locale == LocaleRussian {
		until = fmt.Sprintf("📅 До: <b>%s</b>", expires)
	}
	left := time.Until(user.ExpireAt)
	if strings.EqualFold(user.Status, "ACTIVE") && left > 0 {
		status, until = activeSubscriptionLines(locale, left, expires)
	}
	body := fmt.Sprintf("🌊 <b>Omniflow</b>\n\n%s\n%s\n\n%s", status, until, traffic)
	if notice != "" {
		body += "\n\n" + notice
	}
	return View{Text: body, Keyboard: commerceMainKeyboard(locale, menu), RetryRoute: routeHome}
}

// remainingBarSpan is how much time a full remaining-time bar stands for. The
// bar stays full until the last month and then runs out with it, so it says how
// soon to renew whatever period was bought.
const remainingBarSpan = 30 * 24 * time.Hour

// endlessAfter is how far away an end date has to be to mean "never": Remnawave
// has no empty date, so access without an end is given one decades ahead.
const endlessAfter = 10 * 365 * 24 * time.Hour

// activeSubscriptionLines are the status and the time left of a working
// subscription. Less than a day is written in hours, and a subscription without
// an end has nothing to count down.
func activeSubscriptionLines(locale Locale, left time.Duration, expires string) (string, string) {
	if left > endlessAfter {
		if locale == LocaleRussian {
			return "🟢 <b>Подписка активна</b>", "Бессрочно"
		}
		return "🟢 <b>Subscription active</b>", "No end date"
	}
	remaining := formatRemaining(locale, left)
	if locale == LocaleRussian {
		return "🟢 <b>Подписка активна</b>", fmt.Sprintf("%s\nЕщё %s, до <b>%s</b>", progressBar(left, remainingBarSpan), remaining, expires)
	}
	return "🟢 <b>Subscription active</b>", fmt.Sprintf("%s\n%s left, until <b>%s</b>", progressBar(left, remainingBarSpan), remaining, expires)
}

// formatRemaining counts whole days, unlike formatDuration, which names a plan
// period and turns thirty days into a month.
func formatRemaining(locale Locale, left time.Duration) string {
	if days := int(left / (24 * time.Hour)); days >= 1 {
		return plural(locale, days, phrase{ru: "%d день", en: "%d day"}, phrase{ru: "%d дня", en: "%d days"}, phrase{ru: "%d дней", en: "%d days"})
	}
	return plural(locale, max(int(left.Hours()), 1), phrase{ru: "%d час", en: "%d hour"}, phrase{ru: "%d часа", en: "%d hours"}, phrase{ru: "%d часов", en: "%d hours"})
}

func subscriptionView(locale Locale, zone *time.Location, subscription remnawave.Subscription) View {
	user := subscription.User
	status := statusLabel(locale, user.Status)
	var text string
	if locale == LocaleRussian {
		text = fmt.Sprintf("📊 <b>Моя подписка</b>\n\n%s\n⏳ Осталось: <b>%d дн.</b>\n📅 До: <b>%s</b>\n📡 Использовано: <b>%s / %s</b>\n\nНажмите кнопку ниже, чтобы открыть или скопировать подписку.", status, user.DaysLeft, formatDate(locale, zone, user.ExpiresAt), html.EscapeString(user.TrafficUsed), html.EscapeString(user.TrafficLimit))
	} else {
		text = fmt.Sprintf("📊 <b>My subscription</b>\n\n%s\n⏳ Remaining: <b>%d days</b>\n📅 Until: <b>%s</b>\n📡 Used: <b>%s / %s</b>\n\nUse a button below to open or copy your subscription.", status, user.DaysLeft, formatDate(locale, zone, user.ExpiresAt), html.EscapeString(user.TrafficUsed), html.EscapeString(user.TrafficLimit))
	}
	return View{
		Text:       text,
		Keyboard:   subscriptionKeyboard(locale, subscription.SubscriptionURL, false, true),
		RetryRoute: routeSubscription,
	}
}

func connectView(locale Locale, subscription remnawave.Subscription) View {
	var text string
	if locale == LocaleRussian {
		text = "🚀 <b>Подключение за минуту</b>\n\n1. Нажмите <b>Открыть подписку</b>.\n2. Выберите установленное VPN-приложение.\n3. Подтвердите добавление профиля.\n\nЕсли приложение не открылось, скопируйте ссылку и импортируйте её вручную. Никому не пересылайте ссылку подписки."
	} else {
		text = "🚀 <b>Connect in one minute</b>\n\n1. Tap <b>Open subscription</b>.\n2. Choose your installed VPN app.\n3. Confirm the profile import.\n\nIf no app opens, copy the link and import it manually. Never share your subscription link."
	}
	return View{
		Text:       text,
		Keyboard:   subscriptionKeyboard(locale, subscription.SubscriptionURL, true, false),
		RetryRoute: routeConnect,
	}
}

func devicesView(locale Locale, zone *time.Location, devices remnawave.Devices, limit *int) View {
	// Remnawave spells an unlimited device count as zero.
	limitText := "∞"
	if limit != nil && *limit > 0 {
		limitText = fmt.Sprintf("%d", *limit)
	}
	lines := make([]string, 0, 5)
	for index, device := range devices.Devices {
		if index == 5 {
			break
		}
		name := deviceName(device)
		if name == "" {
			if locale == LocaleRussian {
				name = "Неизвестное устройство"
			} else {
				name = "Unknown device"
			}
		}
		lines = append(lines, fmt.Sprintf("• %s · %s", html.EscapeString(name), formatDate(locale, zone, device.UpdatedAt)))
	}
	if len(lines) == 0 {
		if locale == LocaleRussian {
			lines = append(lines, "Пока нет подключённых устройств.")
		} else {
			lines = append(lines, "No connected devices yet.")
		}
	}
	var text string
	if locale == LocaleRussian {
		text = fmt.Sprintf("📱 <b>Устройства</b>\n\nИспользуется: <b>%d / %s</b>\n\n%s\n\nДля безопасности бот не показывает HWID и IP-адреса.", devices.Total, limitText, strings.Join(lines, "\n"))
	} else {
		text = fmt.Sprintf("📱 <b>Devices</b>\n\nIn use: <b>%d / %s</b>\n\n%s\n\nFor your privacy, the bot never displays HWIDs or IP addresses.", devices.Total, limitText, strings.Join(lines, "\n"))
	}
	return View{Text: text, Keyboard: devicesKeyboard(locale, devices), RetryRoute: routeDevices}
}

func notLinkedView(locale Locale, supportURL string) View {
	var text string
	if locale == LocaleRussian {
		text = "👋 <b>Добро пожаловать в Omniflow</b>\n\nВаш Telegram пока не связан с подпиской. Обратитесь в поддержку — сотрудник безопасно привяжет аккаунт."
	} else {
		text = "👋 <b>Welcome to Omniflow</b>\n\nYour Telegram account is not linked to a subscription yet. Contact support and an operator will link it securely."
	}
	return View{Text: text, Keyboard: supportKeyboard(locale, supportURL)}
}

func supportView(locale Locale, supportURL string) View {
	if locale == LocaleRussian {
		return View{
			Text:     "💬 <b>Поддержка</b>\n\nОпишите вопрос одним сообщением и приложите скриншот, если он поможет. Никогда не отправляйте токены, пароли или ссылку подписки.",
			Keyboard: supportKeyboard(locale, supportURL),
		}
	}
	return View{
		Text:     "💬 <b>Support</b>\n\nDescribe the issue in one message and attach a screenshot if useful. Never send tokens, passwords, or your subscription link.",
		Keyboard: supportKeyboard(locale, supportURL),
	}
}

func supportComposeView(locale Locale) View {
	if locale == LocaleRussian {
		return View{Text: "✍️ <b>Новое обращение</b>\n\nОтправьте вопрос одним текстовым сообщением. Мы сохраним его в панели оператора.\n\nДля отмены: /cancel", Keyboard: keyboard(row(callbackButton("Отмена", routeSupport)))}
	}
	return View{Text: "✍️ <b>New support request</b>\n\nSend your question as one text message. It will be saved for an operator.\n\nTo cancel: /cancel", Keyboard: keyboard(row(callbackButton("Cancel", routeSupport)))}
}

func supportSubmittedView(locale Locale) View {
	if locale == LocaleRussian {
		return View{Text: "✅ <b>Обращение отправлено</b>\n\nПоддержка увидит сообщение в панели оператора.", Keyboard: keyboard(row(callbackButton("‹ В меню", routeHome)))}
	}
	return View{Text: "✅ <b>Request sent</b>\n\nSupport can now see your message in the operator panel.", Keyboard: keyboard(row(callbackButton("‹ Menu", routeHome)))}
}

func supportSubmitErrorView(locale Locale) View {
	if locale == LocaleRussian {
		return View{Text: "⚠️ Сообщение должно содержать от 1 до 4000 символов. Попробуйте ещё раз или используйте /cancel."}
	}
	return View{Text: "⚠️ Your message must contain 1 to 4000 characters. Try again or use /cancel."}
}

func settingsView(locale Locale, preferences Preferences) View {
	expiry, traffic := toggleLabel(preferences.ExpiryNotifications), toggleLabel(preferences.TrafficNotifications)
	if locale == LocaleRussian {
		return View{Text: "⚙️ <b>Настройки</b>\n\nЯзык интерфейса и важные уведомления можно изменить в любой момент.", Keyboard: keyboard(
			row(actionButton(languageMark(preferences.Locale, "auto")+" Авто", "lang:auto"), actionButton(languageMark(preferences.Locale, "ru")+" RU", "lang:ru"), actionButton(languageMark(preferences.Locale, "en")+" EN", "lang:en")),
			row(actionButton(expiry+" Срок подписки", "notify:expiry")),
			row(actionButton(traffic+" Лимит трафика", "notify:traffic")),
			row(callbackButton("‹ Назад", routeHome)),
		)}
	}
	return View{Text: "⚙️ <b>Settings</b>\n\nChange your interface language and important notifications at any time.", Keyboard: keyboard(
		row(actionButton(languageMark(preferences.Locale, "auto")+" Auto", "lang:auto"), actionButton(languageMark(preferences.Locale, "ru")+" RU", "lang:ru"), actionButton(languageMark(preferences.Locale, "en")+" EN", "lang:en")),
		row(actionButton(expiry+" Subscription expiry", "notify:expiry")),
		row(actionButton(traffic+" Traffic limit", "notify:traffic")),
		row(callbackButton("‹ Back", routeHome)),
	)}
}

// referralView is the invitation screen where the bot has no commerce data to
// draw on: the code and how many came by it.
func referralView(locale Locale, username, code string, count int64) View {
	var text string
	if locale == LocaleRussian {
		text = fmt.Sprintf("🎁 <b>Пригласить друга</b>\n\nВаш код: <code>%s</code>\nПриглашено: <b>%d</b>\n\nНаграды определяет администратор сервиса.", html.EscapeString(code), count)
	} else {
		text = fmt.Sprintf("🎁 <b>Invite a friend</b>\n\nYour code: <code>%s</code>\nInvited: <b>%d</b>\n\nRewards are configured by the service administrator.", html.EscapeString(code), count)
	}
	return View{Text: text, Keyboard: referralKeyboard(locale, username, code, "")}
}

// referralSummaryView is the invitation screen: the code, what inviting gives
// each side, and what it has earned so far.
//
// The screen used to give the code and a count and say that rewards were up to
// the administrator, which left out the one thing that makes somebody share a
// link. The reward and the earnings are worded in the unit the programme pays
// in — a programme that pays in subscription days has no money to report.
func referralSummaryView(locale Locale, username string, summary ReferralSummary) View {
	message := text(locale, "referral.title", html.EscapeString(summary.Code))
	inviter := rewardText(locale, summary.InviterRewardMinor, summary.InviterRewardDays, summary.Currency)
	invitee := rewardText(locale, summary.InviteeRewardMinor, summary.InviteeRewardDays, summary.Currency)
	if summary.Enabled && (inviter != "" || invitee != "") {
		message += text(locale, "referral.rewards", orDash(inviter), orDash(invitee))
	}
	message += text(locale, "referral.progress", summary.Invited, summary.Qualified, earnedText(locale, summary))
	if summary.Enabled && summary.RemainingSlots != nil {
		message += text(locale, "referral.remaining", *summary.RemainingSlots)
	}
	if !summary.Enabled {
		message += text(locale, "referral.disabled")
	}
	return View{Text: message, Keyboard: referralKeyboard(locale, username, summary.Code, summary.TermsURL)}
}

// rewardText words one side's reward; a day reward replaces the money one, as
// the reward worker applies it. Empty when the side is promised nothing.
func rewardText(locale Locale, minor int64, days int, currency string) string {
	switch {
	case days > 0:
		return dayCount(locale, days)
	case minor > 0:
		return formatMoney(minor, currency)
	default:
		return ""
	}
}

// earnedText is what the invitations have earned: money, days, or both where
// the customer was paid in both; a zero in the unit the programme pays in.
func earnedText(locale Locale, summary ReferralSummary) string {
	parts := make([]string, 0, 2)
	if summary.RewardedMinor > 0 {
		parts = append(parts, formatMoney(summary.RewardedMinor, summary.Currency))
	}
	if summary.RewardedDays > 0 {
		parts = append(parts, dayCount(locale, int(summary.RewardedDays)))
	}
	if len(parts) > 0 {
		return strings.Join(parts, " + ")
	}
	if summary.InviterRewardDays > 0 {
		return dayCount(locale, 0)
	}
	return formatMoney(0, summary.Currency)
}

func orDash(value string) string {
	if value == "" {
		return "—"
	}
	return value
}

// referralKeyboard is the invitation screen's controls: share, copy, the QR
// code, the programme's terms when the operator published them, and back.
func referralKeyboard(locale Locale, username, code, termsURL string) *models.InlineKeyboardMarkup {
	link := referralURL(username, code)
	rows := make([][]models.InlineKeyboardButton, 0, 5)
	if safeURL(link) {
		shareText := "Share invite"
		if locale == LocaleRussian {
			shareText = "Поделиться"
		}
		share := "https://t.me/share/url?url=" + url.QueryEscape(link)
		rows = append(rows, row(models.InlineKeyboardButton{Text: "📨 " + shareText, URL: share}))
		rows = append(rows, row(models.InlineKeyboardButton{Text: "📋 " + code, CopyText: &models.CopyTextButton{Text: link}}))
		qrText := "QR code"
		if locale == LocaleRussian {
			qrText = "QR-код"
		}
		rows = append(rows, row(actionButton("📷 "+qrText, "ref-qr")))
	}
	if safeURL(termsURL) {
		rows = append(rows, row(models.InlineKeyboardButton{Text: text(locale, "referral.terms"), URL: termsURL}))
	}
	back := "‹ Back"
	if locale == LocaleRussian {
		back = "‹ Назад"
	}
	rows = append(rows, row(callbackButton(back, routeHome)))
	return keyboard(rows...)
}

func deviceDeleteConfirmView(locale Locale, index int, all bool) View {
	action := fmt.Sprintf("device-delete:%d", index)
	if all {
		action = "devices-delete"
	}
	cancel := "Cancel"
	if locale == LocaleRussian {
		cancel = "Отмена"
	}
	return deviceConfirmView(locale, all, action, callbackButton(cancel, routeDevices))
}

// deviceConfirmView asks before removing one device or all of them. The
// confirming action and the way back are the caller's.
func deviceConfirmView(locale Locale, all bool, action string, cancel models.InlineKeyboardButton) View {
	if locale == LocaleRussian {
		text := "Удалить это устройство? Для повторного подключения потребуется новая регистрация."
		if all {
			text = "Удалить все устройства? Все клиенты потребуется подключить заново."
		}
		return View{Text: "⚠️ <b>Подтвердите действие</b>\n\n" + text, Keyboard: keyboard(row(actionButton("Удалить", action), cancel))}
	}
	text := "Remove this device? It will need to register again before reconnecting."
	if all {
		text = "Remove every device? All clients will need to connect again."
	}
	return View{Text: "⚠️ <b>Confirm action</b>\n\n" + text, Keyboard: keyboard(row(actionButton("Remove", action), cancel))}
}

// subscriptionDevicesView is one subscription's device screen. Every button
// names the subscription, so removing a device acts on that subscription's VPN
// user — the legacy screen's buttons resolved the customer's first one, and a
// customer with two subscriptions removed devices from the wrong one.
func subscriptionDevicesView(locale Locale, zone *time.Location, subscriptionID string, devices remnawave.Devices, limit *int) View {
	view := devicesView(locale, zone, devices, limit)
	rows := make([][]models.InlineKeyboardButton, 0, len(devices.Devices)+2)
	for index, device := range listedDevices(devices) {
		rows = append(rows, row(actionButton(deviceButtonLabel(index, device),
			fmt.Sprintf("sub-dev-ask:%s:%d", subscriptionID, index))))
	}
	if devices.Total > 1 {
		rows = append(rows, row(actionButton(removeAllLabel(locale), "sub-devs-ask:"+subscriptionID)))
	}
	rows = append(rows, row(actionButton("🔄", "sub-devices:"+subscriptionID),
		actionButton(text(locale, "action.back"), "sub:"+subscriptionID)))
	view.Keyboard = keyboard(rows...)
	view.RetryRoute = routeSubscriptions
	return view
}

// subscriptionDeviceConfirmView asks before removing one subscription's device,
// or all of them.
func subscriptionDeviceConfirmView(locale Locale, subscriptionID string, index int, all bool) View {
	action := fmt.Sprintf("sub-dev-del:%s:%d", subscriptionID, index)
	if all {
		action = "sub-devs-del:" + subscriptionID
	}
	return deviceConfirmView(locale, all, action, actionButton(text(locale, "action.cancel"), "sub-devices:"+subscriptionID))
}

func revokeConfirmView(locale Locale) View {
	if locale == LocaleRussian {
		return View{Text: "🔐 <b>Обновить секретную ссылку?</b>\n\nТекущая ссылка сразу перестанет работать. Подписку потребуется заново добавить на устройства.", Keyboard: keyboard(row(actionButton("Обновить ссылку", "revoke")), row(callbackButton("Отмена", routeSubscription)))}
	}
	return View{Text: "🔐 <b>Rotate the private link?</b>\n\nThe current link will stop working immediately. You will need to re-add the subscription on your devices.", Keyboard: keyboard(row(actionButton("Rotate link", "revoke")), row(callbackButton("Cancel", routeSubscription)))}
}

func actionErrorView(locale Locale) View {
	if locale == LocaleRussian {
		return View{Text: "⚠️ <b>Действие не выполнено</b>\n\nДанные могли измениться. Обновите экран и попробуйте ещё раз.", Keyboard: keyboard(row(callbackButton("В меню", routeHome)))}
	}
	return View{Text: "⚠️ <b>Action was not completed</b>\n\nThe data may have changed. Refresh and try again.", Keyboard: keyboard(row(callbackButton("Menu", routeHome)))}
}

func errorView(locale Locale, route string) View {
	if locale == LocaleRussian {
		return View{Text: "⚠️ <b>Не удалось загрузить данные</b>\n\nПроверьте соединение чуть позже или повторите запрос.", Keyboard: retryKeyboard(locale, route)}
	}
	return View{Text: "⚠️ <b>Could not load your data</b>\n\nPlease try again in a moment.", Keyboard: retryKeyboard(locale, route)}
}

func mainKeyboard(locale Locale) *models.InlineKeyboardMarkup {
	if locale == LocaleRussian {
		return keyboard(
			row(callbackButton("📊 Подписка", routeSubscription), callbackButton("🚀 Подключиться", routeConnect)),
			row(callbackButton("📱 Устройства", routeDevices), callbackButton("💬 Поддержка", routeSupport)),
			row(callbackButton("🎁 Пригласить", routeReferral), callbackButton("⚙️ Настройки", routeSettings)),
			row(callbackButton("🔄 Обновить", routeHome)),
		)
	}
	return keyboard(
		row(callbackButton("📊 Subscription", routeSubscription), callbackButton("🚀 Connect", routeConnect)),
		row(callbackButton("📱 Devices", routeDevices), callbackButton("💬 Support", routeSupport)),
		row(callbackButton("🎁 Invite", routeReferral), callbackButton("⚙️ Settings", routeSettings)),
		row(callbackButton("🔄 Refresh", routeHome)),
	)
}

func subscriptionKeyboard(locale Locale, subscriptionURL string, connect, allowRotate bool) *models.InlineKeyboardMarkup {
	open, copy, back := "🔗 Open subscription", "📋 Copy link", "‹ Back"
	if locale == LocaleRussian {
		open, copy, back = "🔗 Открыть подписку", "📋 Скопировать ссылку", "‹ Назад"
	}
	rows := make([][]models.InlineKeyboardButton, 0, 3)
	if safeURL(subscriptionURL) {
		rows = append(rows, row(models.InlineKeyboardButton{Text: open, URL: subscriptionURL}))
		rows = append(rows, row(models.InlineKeyboardButton{Text: copy, CopyText: &models.CopyTextButton{Text: subscriptionURL}}))
	}
	if allowRotate {
		label := "🔐 Rotate private link"
		if locale == LocaleRussian {
			label = "🔐 Обновить секретную ссылку"
		}
		rows = append(rows, row(actionButton(label, "revoke-confirm")))
	}
	refreshRoute := routeSubscription
	if connect {
		refreshRoute = routeConnect
	}
	rows = append(rows, row(callbackButton("🔄", refreshRoute), callbackButton(back, routeHome)))
	return keyboard(rows...)
}

func devicesKeyboard(locale Locale, devices remnawave.Devices) *models.InlineKeyboardMarkup {
	rows := make([][]models.InlineKeyboardButton, 0, len(devices.Devices)+2)
	for index, device := range listedDevices(devices) {
		rows = append(rows, row(actionButton(deviceButtonLabel(index, device), fmt.Sprintf("device-confirm:%d", index))))
	}
	if devices.Total > 1 {
		rows = append(rows, row(actionButton(removeAllLabel(locale), "devices-confirm")))
	}
	rows = append(rows, row(callbackButton("🔄", routeDevices), callbackButton(text(locale, "action.back"), routeHome)))
	return keyboard(rows...)
}

// listedDevices is the part of a device list a screen shows and addresses by
// position.
func listedDevices(devices remnawave.Devices) []remnawave.Device {
	if len(devices.Devices) > 5 {
		return devices.Devices[:5]
	}
	return devices.Devices
}

// deviceName is what a device is called in a list: the retail name behind the
// model code its client reported when that is known ("Galaxy S25 Ultra" for
// "SM-S938B"), the report itself otherwise, the platform when there is none.
func deviceName(device remnawave.Device) string {
	if device.DeviceModel != nil {
		if name := devicenames.Name(*device.DeviceModel); name != "" {
			return name
		}
	}
	return firstNonEmpty(device.DeviceModel, device.Platform)
}

func deviceButtonLabel(index int, device remnawave.Device) string {
	name := deviceName(device)
	if name == "" {
		name = fmt.Sprintf("Device %d", index+1)
	}
	return "🗑 " + truncateRunes(name, 30)
}

func removeAllLabel(locale Locale) string {
	if locale == LocaleRussian {
		return "⚠️ Удалить все устройства"
	}
	return "⚠️ Remove all devices"
}

func backRefreshKeyboard(locale Locale, route string) *models.InlineKeyboardMarkup {
	back := "‹ Back"
	if locale == LocaleRussian {
		back = "‹ Назад"
	}
	return keyboard(row(callbackButton("🔄", route), callbackButton(back, routeHome)))
}

func supportKeyboard(locale Locale, supportURL string) *models.InlineKeyboardMarkup {
	contact, back := "💬 Contact support", "‹ Back"
	if locale == LocaleRussian {
		contact, back = "💬 Написать в поддержку", "‹ Назад"
	}
	buttons := make([][]models.InlineKeyboardButton, 0, 2)
	newRequest := "✍️ New request"
	if locale == LocaleRussian {
		newRequest = "✍️ Новое обращение"
	}
	buttons = append(buttons, row(actionButton(newRequest, "support")))
	if safeURL(supportURL) {
		buttons = append(buttons, row(models.InlineKeyboardButton{Text: contact, URL: supportURL}))
	}
	buttons = append(buttons, row(callbackButton(back, routeHome)))
	return keyboard(buttons...)
}

func retryKeyboard(locale Locale, route string) *models.InlineKeyboardMarkup {
	retry, back := "Try again", "‹ Back"
	if locale == LocaleRussian {
		retry, back = "Повторить", "‹ Назад"
	}
	return keyboard(row(callbackButton("🔄 "+retry, route)), row(callbackButton(back, routeHome)))
}

func statusLabel(locale Locale, status string) string {
	labels := map[string][2]string{
		"ACTIVE":   {"🟢 <b>Active</b>", "🟢 <b>Активна</b>"},
		"DISABLED": {"⚪️ <b>Disabled</b>", "⚪️ <b>Отключена</b>"},
		"LIMITED":  {"🟠 <b>Limited</b>", "🟠 <b>Ограничена</b>"},
		"EXPIRED":  {"🔴 <b>Expired</b>", "🔴 <b>Истекла</b>"},
	}
	label, found := labels[strings.ToUpper(status)]
	if !found {
		label = [2]string{"⚪️ <b>Unknown</b>", "⚪️ <b>Неизвестно</b>"}
	}
	if locale == LocaleRussian {
		return label[1]
	}
	return label[0]
}

func trafficLine(locale Locale, used, limit int64) string {
	if limit <= 0 {
		if locale == LocaleRussian {
			return fmt.Sprintf("📡 Трафик: <b>%s · безлимит</b>", formatBytes(used))
		}
		return fmt.Sprintf("📡 Traffic: <b>%s · unlimited</b>", formatBytes(used))
	}
	ratio := math.Min(1, math.Max(0, float64(used)/float64(limit)))
	filled := int(math.Round(ratio * 10))
	bar := strings.Repeat(string(barFilled), filled) + strings.Repeat(string(barEmpty), barCells-filled)
	return fmt.Sprintf("📡 <b>%s</b>\n%s %d%%", formatBytes(used)+" / "+formatBytes(limit), bar, int(math.Round(ratio*100)))
}

func formatBytes(value int64) string {
	const unit = 1024
	if value < unit {
		return fmt.Sprintf("%d B", value)
	}
	divisor, exponent := int64(unit), 0
	for quotient := value / unit; quotient >= unit && exponent < 4; quotient /= unit {
		divisor *= unit
		exponent++
	}
	return fmt.Sprintf("%.1f %ciB", float64(value)/float64(divisor), "KMGTPE"[exponent])
}

// monthsGenitive are the month names a date is written with in each language
// other than English and Chinese: "3 июля", not "03 Jul". Go's time package
// knows only English names.
var monthsGenitive = map[Locale][12]string{
	LocaleRussian: {"января", "февраля", "марта", "апреля", "мая", "июня",
		"июля", "августа", "сентября", "октября", "ноября", "декабря"},
	LocaleUkrainian: {"січня", "лютого", "березня", "квітня", "травня", "червня",
		"липня", "серпня", "вересня", "жовтня", "листопада", "грудня"},
	LocalePersian: {"ژانویه", "فوریه", "مارس", "آوریل", "مه", "ژوئن",
		"ژوئیه", "اوت", "سپتامبر", "اکتبر", "نوامبر", "دسامبر"},
}

// formatDate writes a moment in the customer's zone and language. A nil zone
// is UTC.
func formatDate(locale Locale, zone *time.Location, value time.Time) string {
	if value.IsZero() {
		return "—"
	}
	if zone == nil {
		zone = time.UTC
	}
	value = value.In(zone)
	clock := value.Format("15:04") + " " + zoneAbbreviation(locale, value)
	if names, ok := monthsGenitive[locale]; ok {
		separator := ", "
		if locale == LocalePersian {
			separator = "، "
		}
		return fmt.Sprintf("%d %s %d%s%s", value.Day(), names[value.Month()-1], value.Year(), separator, clock)
	}
	if locale == LocaleChinese {
		return fmt.Sprintf("%d年%d月%d日 %s", value.Year(), int(value.Month()), value.Day(), clock)
	}
	return value.Format("02 Jan 2006") + ", " + clock
}

// zoneAbbreviation names the zone a moment is written in: "UTC", "МСК" for
// Moscow time in Russian and Ukrainian, the tz database's letters where it has
// them, and "UTC+05" where it has only an offset.
func zoneAbbreviation(locale Locale, value time.Time) string {
	name, _ := value.Zone()
	switch {
	case name == "MSK" && (locale == LocaleRussian || locale == LocaleUkrainian):
		return "МСК"
	case strings.HasPrefix(name, "+") || strings.HasPrefix(name, "-"):
		return "UTC" + name
	}
	return name
}

func firstNonEmpty(values ...*string) string {
	for _, value := range values {
		if value != nil && strings.TrimSpace(*value) != "" {
			return strings.TrimSpace(*value)
		}
	}
	return ""
}

func safeURL(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && parsed.Host != "" && (parsed.Scheme == "https" || parsed.Scheme == "http")
}

func keyboard(rows ...[]models.InlineKeyboardButton) *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func row(buttons ...models.InlineKeyboardButton) []models.InlineKeyboardButton {
	return buttons
}

func callbackButton(text, route string) models.InlineKeyboardButton {
	return models.InlineKeyboardButton{Text: text, CallbackData: callbackPrefix + route}
}

func actionButton(text, action string) models.InlineKeyboardButton {
	return models.InlineKeyboardButton{Text: text, CallbackData: actionPrefix + action}
}

func toggleLabel(enabled bool) string {
	if enabled {
		return "✅"
	}
	return "☑️"
}

func languageMark(selected, value string) string {
	if selected == value {
		return "●"
	}
	return "○"
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit-1]) + "…"
}

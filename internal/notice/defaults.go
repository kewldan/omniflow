package notice

// The shipped wording, and the variables each notice carries.
//
// This is the authoritative copy. The bot renders from here rather than from
// its own catalogue, so an operator reading "what am I replacing" in the panel
// is reading the same string the customer would have received.
//
// The subscription line is deliberately not a variable. It is prepended by the
// bot when a customer holds more than one subscription and omitted when they
// hold one, which is a decision about context rather than about wording — and
// exposing it would let an override write "Subscription: " around a value that
// is usually empty.

var definitions = []Definition{
	{
		Code: CodeExpiry,
		Variables: []Variable{
			{Name: "days", Purpose: "Whole days until the subscription expires", Sample: "3"},
			{Name: "when", Purpose: "When it expires, in words: today, tomorrow, in 3 days", Sample: "tomorrow"},
		},
		Default: map[string]string{
			"en": "⏳ <b>Your subscription ends {when}</b>\n\n" +
				"Renew it so your VPN keeps working.",
			"ru": "⏳ <b>Подписка закончится {when}</b>\n\n" +
				"Продлите её, чтобы VPN не отключился.",
		},
	},
	{
		Code: CodeTraffic,
		Variables: []Variable{
			{Name: "percent", Purpose: "Percentage of the traffic allowance used", Sample: "85"},
		},
		Default: map[string]string{
			"en": "📡 <b>{percent}% of your traffic is used</b>\n\n" +
				"Once it runs out, your connection is limited.",
			"ru": "📡 <b>Израсходовано {percent}% трафика</b>\n\n" +
				"Когда он закончится, подключение ограничат.",
		},
	},
	{
		// The allowance is gone, so the warning above no longer describes
		// anything: the limit is in force, not coming.
		Code: CodeTrafficExhausted,
		Default: map[string]string{
			"en": "📡 <b>Your traffic has run out</b>\n\n" +
				"Your connection is limited. Change your plan to lift the limit.",
			"ru": "📡 <b>Трафик закончился</b>\n\n" +
				"Подключение ограничено. Смените тариф, чтобы снять ограничение.",
		},
	},
	{
		Code: CodeRenewal,
		Variables: []Variable{
			{Name: "plan", Purpose: "The plan the subscription is on", Sample: "Pro"},
			{Name: "days", Purpose: "Whole days remaining", Sample: "5"},
			{Name: "when", Purpose: "When it ends, in words: today, tomorrow, in 3 days", Sample: "tomorrow"},
			{Name: "until", Purpose: "The date access currently runs to", Sample: "12 Sep 2026"},
		},
		Default: map[string]string{
			"en": "⏳ <b>Your subscription ends {when}</b>\n\n" +
				"{plan} runs until {until}. Renew so your VPN keeps working.",
			"ru": "⏳ <b>Подписка закончится {when}</b>\n\n" +
				"Тариф «{plan}» действует до {until}. Продлите, чтобы VPN не отключился.",
		},
	},
	{
		Code: CodeGrace,
		Variables: []Variable{
			{Name: "until", Purpose: "The date the subscription expired", Sample: "12 Sep 2026"},
			{Name: "graceUntil", Purpose: "The date the grace period ends", Sample: "15 Sep 2026"},
		},
		Default: map[string]string{
			"en": "🟠 <b>Your subscription has ended</b>\n\nYour VPN keeps working until " +
				"<b>{graceUntil}</b>. Renew now so you are not left without it.",
			"ru": "🟠 <b>Подписка закончилась</b>\n\nVPN ещё работает до <b>{graceUntil}</b>. " +
				"Продлите сейчас, чтобы не остаться без подключения.",
		},
	},
	{
		// Recovery carries no plan name. The shipped wording says the plan and
		// settings are kept without naming them, which is true of an expired
		// subscription whose plan version may since have been superseded —
		// naming a version the customer can no longer buy would be a promise the
		// recovery button cannot honour.
		Code: CodeRecovery,
		Default: map[string]string{
			"en": "🔴 <b>Your VPN is off</b>\n\nYour subscription has ended. Renew it and " +
				"access comes back right away, with your settings kept.",
			"ru": "🔴 <b>VPN отключён</b>\n\nПодписка закончилась. Продлите — доступ " +
				"вернётся сразу, настройки сохранены.",
		},
	},
	{
		Code: CodeFulfillmentSucceeded,
		Variables: []Variable{
			{Name: "until", Purpose: "The date the subscription runs to", Sample: "12 Sep 2026"},
		},
		Default: map[string]string{
			"en": "✅ <b>Subscription active until {until}</b>\n\nYou can connect now.",
			"ru": "✅ <b>Подписка активна до {until}</b>\n\nМожно подключаться.",
		},
	},
	{
		Code: CodeFulfillmentFailed,
		Default: map[string]string{
			"en": "⚠️ <b>Activation is delayed</b>\n\nYour payment is safe and activation " +
				"retries automatically. If access does not appear within an hour, contact support.",
			"ru": "⚠️ <b>Активация задерживается</b>\n\nОплата сохранена, мы повторяем " +
				"активацию автоматически. Если доступ не появится в течение часа — " +
				"напишите в поддержку.",
		},
	},
	{
		// The two dunning notices differ because what the customer has to do
		// differs: the first resolves itself if the card starts working, the
		// second is the end of automatic renewal. An operator rewording them
		// should keep that distinction, which is why they are two entries rather
		// than one with a variable.
		Code: CodeDunningRetry,
		Default: map[string]string{
			"en": "💳 <b>The payment did not go through</b>\n\nWe will try again " +
				"ourselves, and your VPN keeps working meanwhile.",
			"ru": "💳 <b>Оплата не прошла</b>\n\nМы попробуем ещё раз сами, а VPN " +
				"пока работает.",
		},
	},
	{
		Code: CodeDunningAbandoned,
		Default: map[string]string{
			"en": "💳 <b>Automatic renewal has stopped</b>\n\nWe could not take the " +
				"payment. Renew by hand so your VPN keeps working.",
			"ru": "💳 <b>Автопродление остановлено</b>\n\nСписать оплату не удалось. " +
				"Продлите вручную, чтобы VPN не отключился.",
		},
	},
	{
		// The maintenance notices go to every customer when maintenance is
		// entered or left, if the maintenance settings ask for it. {notice}
		// is the customer notice set on the switch, and {until} the expected
		// return, or "soon" when none was given.
		Code: CodeMaintenanceStarted,
		Variables: []Variable{
			{Name: "notice", Purpose: "The customer notice set when maintenance was switched on", Sample: "We are upgrading the servers."},
			{Name: "until", Purpose: "When the service is expected back, or \"soon\"", Sample: "12 Sep 2026, 18:00 UTC"},
		},
		Default: map[string]string{
			"en": "🛠 <b>Maintenance</b>\n\n{notice}\n\nPurchases and subscription changes are " +
				"paused for now; nothing you have paid for is lost. Expected back: {until}.",
			"ru": "🛠 <b>Технические работы</b>\n\n{notice}\n\nПокупки и изменения подписки " +
				"временно приостановлены; оплаченное не пропадёт. Ожидаемое завершение: {until}.",
		},
	},
	{
		Code: CodeMaintenanceEnded,
		Default: map[string]string{
			"en": "✅ <b>Maintenance is over</b>\n\nEverything works again. Thank you for waiting.",
			"ru": "✅ <b>Технические работы завершены</b>\n\nВсё снова работает. Спасибо за терпение.",
		},
	},
}

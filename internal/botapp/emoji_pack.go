package botapp

import (
	"bytes"
	"encoding/json"
	"html"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"path"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// EmojiPack dresses outgoing messages in the operator's own custom emoji. The
// bot's texts keep ordinary emoji; the pack says which custom emoji stands in
// for each, so an installation without one sends exactly what is written.
//
// It is the `emojiPack` object of the bot settings section. Telegram accepts
// custom emoji only from a bot whose owner has Telegram Premium or which bought
// an additional username on Fragment.
type EmojiPack struct {
	// Text maps an ordinary emoji to the custom emoji shown inside a message.
	Text map[string]string `json:"text"`
	// Buttons maps an ordinary emoji that opens a button label to the custom
	// emoji shown before that label instead.
	Buttons map[string]string `json:"buttons"`
	// Headings replace how a message begins, which is how a heading becomes a
	// picture cut into emoji.
	Headings []EmojiHeading `json:"headings"`
	// Bar draws the remaining-time bar as one continuous strip.
	Bar EmojiBar `json:"bar"`
}

// EmojiHeading swaps the exact beginning of a message for a strip of custom
// emoji followed by Rest.
type EmojiHeading struct {
	Prefix string `json:"prefix"`
	// Emoji is the ordinary emoji each piece falls back to, in a system
	// notification for instance.
	Emoji string   `json:"emoji"`
	IDs   []string `json:"ids"`
	Rest  string   `json:"rest"`
}

// EmojiBar holds the pieces of the bar: its left end, middle, and right end,
// each filled, at the tip of the fill, or empty.
type EmojiBar struct {
	LeftOn    string `json:"leftOn"`
	LeftTip   string `json:"leftTip"`
	LeftOff   string `json:"leftOff"`
	MiddleOn  string `json:"middleOn"`
	MiddleTip string `json:"middleTip"`
	MiddleOff string `json:"middleOff"`
	RightOn   string `json:"rightOn"`
	RightOff  string `json:"rightOff"`
}

func (bar EmojiBar) complete() bool {
	for _, id := range []string{bar.LeftOn, bar.LeftTip, bar.LeftOff, bar.MiddleOn, bar.MiddleTip, bar.MiddleOff, bar.RightOn, bar.RightOff} {
		if !validEmojiID(id) {
			return false
		}
	}
	return true
}

const (
	barCells   = 10
	barFilled  = '■'
	barEmpty   = '□'
	variation  = '\uFE0F'
	joiner     = '\u200D'
	keycapMark = '\u20E3'
	// Telegram refuses a custom emoji laid over anything but an emoji, so the
	// pieces of a drawn bar stand on these rather than on the bar's characters.
	barOnEmoji  = "🟦"
	barTipEmoji = "🔹"
	barOffEmoji = "⬜"
	// maxCustomEmoji is how many custom emoji Telegram renders in a message.
	maxCustomEmoji = 100
)

// progressBar draws how much of something is left as ten plain characters,
// which an emoji pack turns into a drawn strip. Anything left at all fills at
// least one cell.
func progressBar(left, total time.Duration) string {
	if total <= 0 || left < 0 {
		left, total = 0, 1
	}
	filled := int((left*barCells + total - 1) / total)
	filled = min(filled, barCells)
	return strings.Repeat(string(barFilled), filled) + strings.Repeat(string(barEmpty), barCells-filled)
}

// parseEmojiPack reads the stored pack. Anything malformed is dropped on its
// own, so a hand-edited document never costs the customer a message.
func parseEmojiPack(raw any) *EmojiPack {
	encoded, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var stored EmojiPack
	if json.Unmarshal(encoded, &stored) != nil {
		return nil
	}
	pack := EmojiPack{Text: cleanEmojiMap(stored.Text), Buttons: cleanEmojiMap(stored.Buttons)}
	for _, heading := range stored.Headings {
		valid := heading.Prefix != "" && heading.Emoji != "" && len(heading.IDs) > 0
		for _, id := range heading.IDs {
			valid = valid && validEmojiID(id)
		}
		if valid {
			pack.Headings = append(pack.Headings, heading)
		}
	}
	if stored.Bar.complete() {
		pack.Bar = stored.Bar
	}
	if len(pack.Text) == 0 && len(pack.Buttons) == 0 && len(pack.Headings) == 0 && pack.Bar == (EmojiBar{}) {
		return nil
	}
	return &pack
}

// cleanEmojiMap keys the map by emoji without the variation selector, which
// texts write inconsistently.
func cleanEmojiMap(stored map[string]string) map[string]string {
	cleaned := make(map[string]string, len(stored))
	for emoji, id := range stored {
		emoji = strings.ReplaceAll(strings.TrimSpace(emoji), string(variation), "")
		if utf8.RuneCountInString(emoji) == 1 && validEmojiID(id) {
			cleaned[emoji] = id
		}
	}
	return cleaned
}

func customEmoji(id, emoji string) string {
	return `<tg-emoji emoji-id="` + id + `">` + html.EscapeString(emoji) + `</tg-emoji>`
}

// dressText puts the pack into an HTML message. Tags are copied as they are,
// and nothing is replaced inside code, where Telegram allows no other
// formatting, or inside a custom emoji that is already there.
func (pack *EmojiPack) dressText(source string) string {
	var out strings.Builder
	used := 0
	for _, heading := range pack.Headings {
		if strings.HasPrefix(source, heading.Prefix) {
			for _, id := range heading.IDs {
				out.WriteString(customEmoji(id, heading.Emoji))
			}
			used += len(heading.IDs)
			source = heading.Rest + source[len(heading.Prefix):]
			break
		}
	}
	protected := 0
	previous := rune(0)
	for len(source) > 0 {
		if source[0] == '<' {
			end := strings.IndexByte(source, '>')
			if end < 0 {
				break
			}
			tag := source[:end+1]
			switch name := tagName(tag); name {
			case "code", "pre", "tg-emoji":
				protected++
			case "/code", "/pre", "/tg-emoji":
				protected--
			}
			out.WriteString(tag)
			source, previous = source[end+1:], 0
			continue
		}
		if protected <= 0 && used+barCells <= maxCustomEmoji {
			if bar, size := pack.dressBar(source); size > 0 {
				out.WriteString(bar)
				used += barCells
				source, previous = source[size:], 0
				continue
			}
		}
		symbol, size := utf8.DecodeRuneInString(source)
		if id, known := pack.Text[string(symbol)]; known && protected <= 0 && used < maxCustomEmoji && previous != joiner {
			if whole, ok := wholeEmoji(source, size); ok {
				out.WriteString(customEmoji(id, source[:whole]))
				used++
				source, previous = source[whole:], 0
				continue
			}
		}
		out.WriteString(source[:size])
		source, previous = source[size:], symbol
	}
	out.WriteString(source)
	return out.String()
}

func tagName(tag string) string {
	name := strings.Trim(tag, "<>")
	if cut := strings.IndexAny(name, " \t\n"); cut >= 0 {
		name = name[:cut]
	}
	return strings.ToLower(name)
}

// wholeEmoji measures an emoji with its variation selector. It reports false
// when the symbol only begins a longer emoji: a joined sequence, a keycap, or
// one with a skin tone.
func wholeEmoji(source string, size int) (int, bool) {
	next, width := utf8.DecodeRuneInString(source[size:])
	if next == variation {
		size += width
		next, _ = utf8.DecodeRuneInString(source[size:])
	}
	tone := next >= 0x1F3FB && next <= 0x1F3FF
	return size, next != joiner && next != keycapMark && !tone
}

// dressBar replaces a progressBar at the start of source, returning its length.
func (pack *EmojiPack) dressBar(source string) (string, int) {
	if pack.Bar == (EmojiBar{}) {
		return "", 0
	}
	size, filled := 0, 0
	for cell := range barCells {
		symbol, width := utf8.DecodeRuneInString(source[size:])
		switch {
		case symbol == barFilled && filled == cell:
			filled++
		case symbol == barEmpty:
		default:
			return "", 0
		}
		size += width
	}
	var out strings.Builder
	for cell := range barCells {
		on, tip, off := pack.Bar.MiddleOn, pack.Bar.MiddleTip, pack.Bar.MiddleOff
		switch cell {
		case 0:
			on, tip, off = pack.Bar.LeftOn, pack.Bar.LeftTip, pack.Bar.LeftOff
		case barCells - 1:
			on, tip, off = pack.Bar.RightOn, pack.Bar.RightOn, pack.Bar.RightOff
		}
		switch {
		case cell < filled-1 || filled == barCells:
			out.WriteString(customEmoji(on, barOnEmoji))
		case cell == filled-1:
			out.WriteString(customEmoji(tip, barTipEmoji))
		default:
			out.WriteString(customEmoji(off, barOffEmoji))
		}
	}
	return out.String(), size
}

// dressMarkup moves the emoji that opens an inline button's label into the
// button's icon. Every other field passes through untouched.
func (pack *EmojiPack) dressMarkup(source string) string {
	var markup map[string]json.RawMessage
	var rows [][]map[string]json.RawMessage
	if json.Unmarshal([]byte(source), &markup) != nil || json.Unmarshal(markup["inline_keyboard"], &rows) != nil {
		return source
	}
	changed := false
	for _, buttons := range rows {
		for _, button := range buttons {
			var label string
			if _, styled := button["icon_custom_emoji_id"]; styled || json.Unmarshal(button["text"], &label) != nil {
				continue
			}
			symbol, size := utf8.DecodeRuneInString(label)
			id, known := pack.Buttons[string(symbol)]
			if !known {
				continue
			}
			whole, ok := wholeEmoji(label, size)
			rest := strings.TrimSpace(label[whole:])
			if !ok || rest == "" || !strings.HasPrefix(label[whole:], " ") {
				continue
			}
			text, textErr := json.Marshal(rest)
			icon, iconErr := json.Marshal(id)
			if textErr != nil || iconErr != nil {
				continue
			}
			button["text"], button["icon_custom_emoji_id"] = text, icon
			changed = true
		}
	}
	if !changed {
		return source
	}
	encoded, err := json.Marshal(rows)
	if err != nil {
		return source
	}
	markup["inline_keyboard"] = encoded
	dressed, err := json.Marshal(markup)
	if err != nil {
		return source
	}
	return string(dressed)
}

// emojiPackPause is how long the bot stops trying a pack Telegram refused, so
// an owner whose Premium ran out does not pay for every message twice.
const emojiPackPause = 15 * time.Minute

// EmojiPackTransport applies the active emoji pack to every message the bot
// sends to a customer. It sits under the client, so screens, notifications, and
// broadcasts are all dressed in one place.
//
// A dressed request Telegram refuses is sent again as it was written: a custom
// emoji must never cost the customer a message.
func EmojiPackTransport(next http.RoundTripper, logger *slog.Logger) http.RoundTripper {
	return &emojiTransport{next: next, logger: logger}
}

type emojiTransport struct {
	next        http.RoundTripper
	logger      *slog.Logger
	pausedUntil atomic.Int64
}

var dressedMethods = map[string]bool{
	"sendMessage": true, "editMessageText": true, "editMessageReplyMarkup": true, "editMessageCaption": true,
	"sendPhoto": true, "sendVideo": true,
}

// RoundTrip implements http.RoundTripper.
func (transport *emojiTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	pack := activeCustomization().emoji
	if pack == nil || request.Body == nil || !dressedMethods[path.Base(request.URL.Path)] ||
		time.Now().UnixNano() < transport.pausedUntil.Load() {
		return transport.next.RoundTrip(request)
	}
	plain, err := io.ReadAll(request.Body)
	_ = request.Body.Close()
	if err != nil {
		return nil, err
	}
	dressed, ok := pack.dressForm(plain, request.Header.Get("Content-Type"))
	if !ok {
		return transport.next.RoundTrip(withBody(request, plain))
	}
	response, err := transport.next.RoundTrip(withBody(request, dressed))
	if err != nil || response.StatusCode != http.StatusBadRequest {
		return response, err
	}
	answer, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil {
		return nil, err
	}
	response.Body = io.NopCloser(bytes.NewReader(answer))
	if !emojiMayBeRefused(answer) {
		return response, nil
	}
	retried, err := transport.next.RoundTrip(withBody(request, plain))
	if err == nil && retried.StatusCode == http.StatusOK {
		transport.pausedUntil.Store(time.Now().Add(emojiPackPause).UnixNano())
		transport.logger.Warn("telegram refused the custom emoji pack; sending ordinary emoji for a while")
	}
	return retried, err
}

// emojiMayBeRefused tells a refusal the pack may have caused from one that is
// about the chat or the message, where sending again could only do harm: a
// plain copy of an unmodified screen would be an edit.
func emojiMayBeRefused(answer []byte) bool {
	var reply struct {
		Description string `json:"description"`
	}
	if json.Unmarshal(answer, &reply) != nil {
		return false
	}
	description := strings.ToLower(reply.Description)
	for _, unrelated := range []string{"not modified", "not found", "can't be edited", "chat_id is empty", "no text in the message"} {
		if strings.Contains(description, unrelated) {
			return false
		}
	}
	return true
}

func withBody(request *http.Request, body []byte) *http.Request {
	copied := request.Clone(request.Context())
	copied.Body = io.NopCloser(bytes.NewReader(body))
	copied.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
	copied.ContentLength = int64(len(body))
	return copied
}

// dressForm rewrites the text and keyboard of a multipart Bot API request,
// keeping its boundary so the header stays true. It reports false when nothing
// changed or the message does not go to a private chat: operator groups keep
// ordinary emoji.
func (pack *EmojiPack) dressForm(body []byte, contentType string) ([]byte, bool) {
	kind, params, err := mime.ParseMediaType(contentType)
	if err != nil || kind != "multipart/form-data" {
		return nil, false
	}
	type part struct {
		source *multipart.Part
		data   []byte
	}
	var parts []part
	fields := map[string]string{}
	reader := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	for {
		next, err := reader.NextRawPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, false
		}
		data, err := io.ReadAll(next)
		if err != nil {
			return nil, false
		}
		parts = append(parts, part{source: next, data: data})
		if next.FileName() == "" {
			fields[next.FormName()] = string(data)
		}
	}
	if chat := strings.Trim(fields["chat_id"], `"`); chat == "" || strings.HasPrefix(chat, "-") || strings.HasPrefix(chat, "@") {
		return nil, false
	}
	var out bytes.Buffer
	writer := multipart.NewWriter(&out)
	if writer.SetBoundary(params["boundary"]) != nil {
		return nil, false
	}
	changed := false
	for _, item := range parts {
		data := item.data
		if item.source.FileName() == "" {
			value := string(data)
			switch item.source.FormName() {
			case "text", "caption":
				if fields["parse_mode"] == "HTML" {
					value = pack.dressText(value)
				}
			case "reply_markup":
				value = pack.dressMarkup(value)
			}
			changed = changed || value != string(data)
			data = []byte(value)
		}
		target, err := writer.CreatePart(item.source.Header)
		if err != nil {
			return nil, false
		}
		if _, err = target.Write(data); err != nil {
			return nil, false
		}
	}
	if writer.Close() != nil || !changed {
		return nil, false
	}
	return out.Bytes(), true
}

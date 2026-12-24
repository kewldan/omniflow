package fragmentdirect

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"golang.org/x/net/html"
)

// historyPage is the account's Stars transaction history. Like the rest of
// Fragment, it is an HTML fragment returned inside a JSON envelope for an
// XHR request, not a documented API.
const historyPage = "/stars/history"

// HistoryEntry is one Stars purchase as Fragment's history shows it. The
// history has no request identifier or transaction hash, so matching is by
// recipient, amount, and time.
type HistoryEntry struct {
	Recipient string
	Stars     int
	PriceTON  string
	Date      time.Time
}

// starsHistory reads the account's Stars history, newest first.
func (client *fragmentClient) starsHistory(ctx context.Context) ([]HistoryEntry, error) {
	var page struct {
		H     string `json:"h"`
		Error string `json:"error"`
	}
	err := client.withRetry(ctx, func() error {
		referer := client.baseURL + "/stars"
		request, err := http.NewRequestWithContext(ctx, http.MethodGet,
			client.baseURL+historyPage+"?sort=desc", nil)
		if err != nil {
			return err
		}
		request.Header.Set("Accept", "application/json, text/javascript, */*; q=0.01")
		request.Header.Set("Accept-Language", "en-US,en;q=0.9")
		request.Header.Set("User-Agent", userAgent)
		request.Header.Set("X-Requested-With", "XMLHttpRequest")
		request.Header.Set("Referer", referer)
		request.Header.Set("X-Aj-Referer", referer)
		request.Header.Set("Cookie", client.cookieHeader)
		response, err := client.http.Do(request)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxBody))
			return statusError{status: response.StatusCode}
		}
		body, err := io.ReadAll(io.LimitReader(response.Body, 4*maxBody))
		if err != nil {
			return err
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return fmt.Errorf("decode fragment stars history: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if page.Error != "" {
		return nil, fmt.Errorf("fragment stars history refused: %s", page.Error)
	}
	return parseStarsHistory(page.H)
}

// parseStarsHistory extracts the rows of the Stars history table. It mirrors
// fragment-api-py's parse_stars_history: recipient in `.tm-inline-nowrap`,
// amount in `.tm-value.tm-nowrap`, timestamp in `time[datetime]`.
func parseStarsHistory(markup string) ([]HistoryEntry, error) {
	if strings.TrimSpace(markup) == "" {
		return nil, nil
	}
	root, err := html.Parse(strings.NewReader(markup))
	if err != nil {
		return nil, fmt.Errorf("parse fragment stars history: %w", err)
	}
	tbody := findByTag(root, "tbody")
	if tbody == nil {
		return nil, nil
	}
	var entries []HistoryEntry
	walkElements(tbody, func(row *html.Node) bool {
		if row.Data != "tr" {
			return true
		}
		if findByTag(row, "th") != nil {
			return true
		}
		recipientNode := findByClass(row, "tm-inline-nowrap", nil)
		if recipientNode == nil {
			return true
		}
		recipient := strings.TrimPrefix(strings.TrimSpace(textContent(recipientNode)), "@")
		if recipient == "" {
			return true
		}
		stars := 0
		if starsNode := findByClass(row, "tm-value", []string{"tm-nowrap"}); starsNode != nil {
			stars = parseIntDigits(textContent(starsNode))
		}
		price := ""
		if priceNode := findByClass(row, "icon-ton", nil); priceNode == nil {
			// Price is an `icon-before icon-ton` cell; the class is on the same
			// node in Fragment's markup, so class lookup above covers it.
			price = ""
		} else {
			price = cleanPrice(textContent(priceNode))
		}
		date := time.Time{}
		if timeNode := findByTagAttr(row, "time", "datetime"); timeNode != nil {
			date = parseHistoryTime(attrValue(timeNode, "datetime"))
		}
		entries = append(entries, HistoryEntry{
			Recipient: recipient, Stars: stars, PriceTON: price, Date: date,
		})
		return true
	})
	return entries, nil
}

func parseHistoryTime(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339, time.RFC3339Nano, "2006-01-02 15:04:05"} {
		if parsed, err := time.Parse(layout, raw); err == nil {
			return parsed.UTC()
		}
	}
	return time.Time{}
}

func parseIntDigits(raw string) int {
	var digits strings.Builder
	for _, r := range raw {
		if r >= '0' && r <= '9' {
			digits.WriteRune(r)
		}
	}
	value := 0
	for _, r := range digits.String() {
		value = value*10 + int(r-'0')
	}
	return value
}

func cleanPrice(raw string) string {
	return strings.TrimSpace(strings.NewReplacer(",", "", " ", "", "\u00a0", "").Replace(raw))
}

func findByTag(node *html.Node, tag string) *html.Node {
	var found *html.Node
	walkElements(node, func(current *html.Node) bool {
		if found == nil && current.Data == tag {
			found = current
			return false
		}
		return true
	})
	return found
}

func findByTagAttr(node *html.Node, tag, attr string) *html.Node {
	var found *html.Node
	walkElements(node, func(current *html.Node) bool {
		if found == nil && current.Data == tag && attrValue(current, attr) != "" {
			found = current
			return false
		}
		return true
	})
	return found
}

func findByClass(node *html.Node, class string, also []string) *html.Node {
	var found *html.Node
	walkElements(node, func(current *html.Node) bool {
		if found != nil {
			return false
		}
		classes := strings.Fields(attrValue(current, "class"))
		if !containsString(classes, class) {
			return true
		}
		for _, extra := range also {
			if !containsString(classes, extra) {
				return true
			}
		}
		found = current
		return false
	})
	return found
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func attrValue(node *html.Node, key string) string {
	for _, attr := range node.Attr {
		if attr.Key == key {
			return attr.Val
		}
	}
	return ""
}

func textContent(node *html.Node) string {
	var builder strings.Builder
	var walk func(*html.Node)
	walk = func(current *html.Node) {
		if current.Type == html.TextNode {
			builder.WriteString(current.Data)
		}
		for child := current.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(node)
	return builder.String()
}

// walkElements visits element descendants, newest first, stopping when visit
// returns false.
func walkElements(node *html.Node, visit func(*html.Node) bool) {
	if node == nil {
		return
	}
	if node.Type == html.ElementNode && !visit(node) {
		return
	}
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		walkElements(child, visit)
	}
}

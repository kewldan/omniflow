package panelpg

import (
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

func TestAttentionIsEmptyWhenNothingWaits(t *testing.T) {
	if items := attentionFrom(attentionCounts{outboxAge: int64(outboxLagAlert.Seconds())}); len(items) != 0 {
		t.Fatalf("a healthy installation lists %v", items)
	}
}

// Every entry must open the page and the tab that resolves it. The links once
// named routes the panel never had, and each one was a 404.
func TestAttentionLinksOpenARealTab(t *testing.T) {
	items := attentionFrom(attentionCounts{
		stuckPayments: 1, failedJobs: 1, overdueJobs: 1, failedWebhooks: 1, openDrifts: 1,
		outboxAge: 3600, openSignals: 1, openFlags: 1, openDevices: 1, staleTickets: 1,
	})
	if len(items) != 10 {
		t.Fatalf("%d entries, want 10", len(items))
	}
	panel := filepath.Join("..", "..", "apps", "web", "app", "(admin)", "admin", "(panel)")
	for _, item := range items {
		link, err := url.Parse(item.Href)
		if err != nil {
			t.Fatal(err)
		}
		directory := filepath.Join(panel, filepath.Base(link.Path))
		if link.Path != "/admin/"+filepath.Base(link.Path) {
			t.Fatalf("%s links to a nested route %s", item.Key, item.Href)
		}
		if _, err := os.Stat(filepath.Join(directory, "page.tsx")); err != nil {
			t.Fatalf("%s links to %s, which has no page", item.Key, item.Href)
		}
		tab := link.Query().Get("tab")
		if tab == "" {
			continue
		}
		sources, err := filepath.Glob(filepath.Join(directory, "*.tsx"))
		if err != nil {
			t.Fatal(err)
		}
		trigger := regexp.MustCompile(`<TabsTrigger value="` + regexp.QuoteMeta(tab) + `"`)
		found := false
		for _, source := range sources {
			contents, err := os.ReadFile(source)
			if err != nil {
				t.Fatal(err)
			}
			found = found || trigger.Match(contents)
		}
		if !found {
			t.Fatalf("%s links to the tab %q, which %s does not have", item.Key, tab, link.Path)
		}
	}
}

package botapp

import (
	"context"
	"time"

	"github.com/omniflow/omniflow/internal/installsettings"
)

// readingZone is the zone a customer reads dates in: the one they chose, or
// the installation's (the branding section's timezone), or UTC when neither is
// set. UTC is what every customer starts with, so a stored UTC counts as no
// choice rather than overriding the installation's zone.
func readingZone(ctx context.Context, installation *installsettings.Reader, stored string) *time.Location {
	if stored != "" && stored != "UTC" {
		if location, err := time.LoadLocation(stored); err == nil {
			return location
		}
	}
	if installation == nil {
		return time.UTC
	}
	return installation.Location(ctx)
}

// WithInstallation lets the notifier write dates in the installation's zone
// for customers who have not chosen their own.
func (notifier *Notifier) WithInstallation(installation *installsettings.Reader) *Notifier {
	notifier.installation = installation
	return notifier
}

// zone is the zone a notification to this candidate writes dates in.
func (notifier *Notifier) zone(ctx context.Context, candidate notificationCandidate) *time.Location {
	return readingZone(ctx, notifier.installation, candidate.Timezone)
}

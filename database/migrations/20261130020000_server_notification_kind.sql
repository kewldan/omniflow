-- Outage notices from the smart subscription (a country a customer uses went
-- down, then came back) are claimed under the `server` kind, which the check
-- below never listed: since they shipped every claim failed and no customer
-- was told. Earlier notices are not re-sent, since their outages are over.
ALTER TABLE notification_deliveries DROP CONSTRAINT notification_deliveries_kind_known;
ALTER TABLE notification_deliveries ADD CONSTRAINT notification_deliveries_kind_known CHECK (kind IN (
  'expiry', 'traffic', 'renewal', 'grace', 'recovery', 'payment', 'fulfillment',
  'support', 'news', 'announcement', 'incident', 'maintenance', 'marketing',
  'referral', 'trial', 'test', 'connection', 'device', 'access', 'reminder', 'loyalty',
  'server'
));

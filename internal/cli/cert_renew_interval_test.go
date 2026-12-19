package cli

import (
	"testing"
	"time"

	"github.com/muzimu217/container-mesh/internal/credential"
)

// TestTheRenewalIntervalFitsInsideTheCertificateLife pins the renewal
// cadence to the CERTIFICATE's lifetime, not the credential's.
//
// THE OUTAGE THIS GUARDS. The interval used to be a quarter of the
// credential's remaining life, bounded to [1 h, 30 d]. That was written
// when the default credential itself lived 24 h, so its quarter (6 h)
// landed inside the certificate's own window and the two never disagreed.
// When the default credential became a year (fe1b0b7) the interval grew
// to 22.5 days while enrollment kept clamping every certificate to
// DefaultCertTTL (24 h): the first renewal fired long after the
// certificate had lapsed, and members — even ones that NEVER went
// offline — fell out of the network with 401s. The 2026-12-17 workshop
// outage was that shape, seven devices at once; the long-credential
// members created that day would have hit it again within 24 h.
//
// The rule: whatever the credential says, the interval must renew a
// 24 h certificate about four times over before it lapses — and a
// credential NEAR ITS END must renew on what remains of the credential,
// because past it nothing can mint anything.
func TestTheRenewalIntervalFitsInsideTheCertificateLife(t *testing.T) {
	t.Parallel()
	day := 24 * time.Hour
	halfYear := 182 * day
	year := 365 * day

	tests := []struct {
		name                string
		credentialRemaining time.Duration
		want                time.Duration
	}{
		{
			// The workshop case: a 90-day credential early in its life.
			// The OLD interval here was 22.5 days — 22× past the
			// certificate's expiry.
			name:                "long credential renews on the certificate clock",
			credentialRemaining: 90 * day,
			want:                credential.DefaultCertTTL / 4, // 6 h
		},
		{
			name:                "default-year credential also renews on the certificate clock",
			credentialRemaining: year,
			want:                credential.DefaultCertTTL / 4,
		},
		{
			name:                "half-year credential likewise",
			credentialRemaining: halfYear,
			want:                credential.DefaultCertTTL / 4,
		},
		{
			// A credential SHORTER than the certificate clamp: the
			// quarter-of-remaining rule takes over, exactly as the old
			// behavior did for short-lived guest credentials.
			name:                "credential shorter than the certificate renews on what remains",
			credentialRemaining: 8 * time.Hour,
			want:                2 * time.Hour,
		},
		{
			// Near the credential's end: a quarter of what is left would be
			// 10 min, but the 30-minute floor wins — it keeps a failing
			// endpoint from hammering the anchor, and 30 min still lands
			// inside the 40 min the credential has left.
			name:                "credential near its end floors at 30 minutes",
			credentialRemaining: 40 * time.Minute,
			want:                30 * time.Minute,
		},
		{
			name:                "an almost-spent credential floors at 30 minutes",
			credentialRemaining: time.Minute,
			want:                30 * time.Minute,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := certRenewInterval(tt.credentialRemaining)
			if got != tt.want {
				t.Fatalf("certRenewInterval(%s) = %s, want %s\n"+
					"the interval must sit inside the certificate's %s clamp: "+
					"a longer cadence lets a live member's certificate lapse "+
					"before the first renewal fires (the 2026-12-17 outage)",
					tt.credentialRemaining, got, tt.want, credential.DefaultCertTTL)
			}
		})
	}
}

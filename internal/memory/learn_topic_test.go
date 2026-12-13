package memory

import "testing"

func TestNormalizeLearnedTopic(t *testing.T) {
	cases := []struct {
		in          string
		wantSlug    string
		wantDisplay string
	}{
		{"", "learned", "Learned"},
		{"  ESP-IDF / WiFi ", "esp-idf-wifi", "Esp Idf Wifi"},
		{"romy_architecture", "romy-architecture", "Romy Architecture"},
		{"Gentoo Tuning!!", "gentoo-tuning", "Gentoo Tuning"},
	}
	for _, tc := range cases {
		slug, disp := normalizeLearnedTopic(tc.in)
		if slug != tc.wantSlug || disp != tc.wantDisplay {
			t.Fatalf("normalizeLearnedTopic(%q) = (%q, %q), want (%q, %q)", tc.in, slug, disp, tc.wantSlug, tc.wantDisplay)
		}
	}
}

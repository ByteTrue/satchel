package video

import "testing"

func TestArkSizeMapsToNearestSupportedRatio(t *testing.T) {
	for _, test := range []struct {
		size     string
		ratio    string
		tier     string
		wantFail bool
	}{
		{size: "13:7", ratio: "16:9"},
		{size: "16:9", ratio: "16:9"},
		{size: "21:9", ratio: "21:9"},
		{size: "4k", tier: "4k"},
		{size: "2160p", tier: "4k"},
		{size: "3840x2160", ratio: "16:9", tier: "4k"},
		{size: "1280x720", ratio: "16:9", tier: "720p"},
		{size: "1470x630", ratio: "21:9", tier: "720p"},
		{size: "864x480", ratio: "16:9", tier: "480p"},
		{size: "", ratio: "", tier: ""},
		{size: "auto", ratio: "", tier: ""},
		{size: "wide", wantFail: true},
		{size: "0x720", wantFail: true},
	} {
		ratio, tier, err := arkSize(test.size)
		if test.wantFail {
			if err == nil {
				t.Errorf("arkSize(%q) = %q, %q, want error", test.size, ratio, tier)
			}
			continue
		}
		if err != nil || ratio != test.ratio || tier != test.tier {
			t.Errorf("arkSize(%q) = %q, %q, %v; want %q, %q", test.size, ratio, tier, err, test.ratio, test.tier)
		}
	}
}

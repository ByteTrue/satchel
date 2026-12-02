package imagegen

import (
	"strings"
	"testing"
)

func TestImageTier(t *testing.T) {
	tests := []struct {
		name     string
		arg      string
		size     string
		fallback string
		want     string
		wantErr  bool
	}{
		{name: "nothing asked", want: ""},
		{name: "lowercase tier", arg: "1k", want: "1K"},
		{name: "tier", arg: "4K", want: "4K"},
		{name: "auto", arg: "auto", size: "4K", fallback: "2K", want: ""},
		{name: "size names a tier", size: "4K", want: "4K"},
		{name: "ratio takes the configured default", size: "16:9", fallback: "2k", want: "2K"},
		{name: "configured default", fallback: "1K", want: "1K"},
		{name: "pixels suppress a tier", size: "1024x1024", fallback: "4K", want: ""},
		{name: "pixels beat a tier asked", arg: "4K", size: "1024x1024", want: ""},
		{name: "unknown size leaves the default", size: "auto", fallback: "1K", want: "1K"},
		{name: "bad resolution", arg: "8K", wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := ImageTier(test.arg, test.size, test.fallback)
			if test.wantErr {
				if err == nil || !strings.Contains(err.Error(), "resolution is 1K, 2K or 4K") {
					t.Fatalf("ImageTier() error = %v", err)
				}
				return
			}
			if err != nil || got != test.want {
				t.Fatalf("ImageTier() = %q, %v; want %q", got, err, test.want)
			}
		})
	}
}

func TestAskedTier(t *testing.T) {
	if got := AskedTier("", "4K"); got != "4K" {
		t.Fatalf("AskedTier = %q", got)
	}
	if got := AskedTier("2K", "4K"); got != "2K" {
		t.Fatalf("AskedTier = %q", got)
	}
	if got := AskedTier("", "1024x1024"); got != "" {
		t.Fatalf("AskedTier = %q", got)
	}
}

func TestTierPixels(t *testing.T) {
	tests := []struct {
		tier  string
		ratio string
		gpt   bool
		want  string
	}{
		{tier: "1K", ratio: "16:9", want: "1024x576"},
		{tier: "4K", ratio: "16:9", gpt: true, want: "3840x2160"},
		{tier: "4K", ratio: "16:9", want: "4096x2304"},
		{tier: "4K", ratio: "1:1", gpt: true, want: "2880x2880"},
	}
	for _, test := range tests {
		if got := tierPixels(test.tier, test.ratio, test.gpt); got != test.want {
			t.Errorf("tierPixels(%q, %q, %t) = %q, want %q", test.tier, test.ratio, test.gpt, got, test.want)
		}
	}
}

func TestAspectAndImageSize(t *testing.T) {
	for size, want := range map[string]string{
		"1536x1024": "3:2",
		"1024x1024": "1:1",
		"16:9":      "16:9",
		"auto":      "",
	} {
		if got := aspectOf(size); got != want {
			t.Errorf("aspectOf(%q) = %q, want %q", size, got, want)
		}
	}
	for size, want := range map[string]string{
		"1024x1024": "",
		"1536x1024": "2K",
		"4096x4096": "4K",
		"16:9":      "",
	} {
		if got := imageSizeOf(size); got != want {
			t.Errorf("imageSizeOf(%q) = %q, want %q", size, got, want)
		}
	}
}

func TestSeedreamAndOpenAISizes(t *testing.T) {
	if got, err := seedreamSize("doubao-seedream-4-0-250828", "16:9", "4K"); err != nil || got != "5504x3040" {
		t.Fatalf("seedreamSize = %q, %v", got, err)
	}
	if got, err := seedreamSize("doubao-seedream-4-0-250828", "", "4K"); err != nil || got != "4K" {
		t.Fatalf("seedreamSize tier = %q, %v", got, err)
	}
	if got := openAIImagesSize("gpt-image-2", "16:9", "4K"); got != "3840x2160" {
		t.Fatalf("gpt image size = %q", got)
	}
	if got := openAIImagesSize("dall-e-3", "16:9", "4K"); got != "16:9" {
		t.Fatalf("DALL-E size = %q", got)
	}
}

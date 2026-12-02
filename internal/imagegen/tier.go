// Resolution-tier and image-size mapping is selectively adapted from
// Magpie internal/gateway/draw_tier.go at commit
// 74563e10410e4e3fe3a90cad4f06fc2f5ea38707.
// Magpie is Copyright (c) 2026 yetone, MIT licensed.
package imagegen

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// tierOf is s as a resolution tier, "1K", "2K" or "4K", in any case; "" for
// anything else.
func tierOf(s string) string {
	switch t := strings.ToUpper(strings.TrimSpace(s)); t {
	case "1K", "2K", "4K":
		return t
	}
	return ""
}

// isPixels is whether size is WIDTHxHEIGHT.
func isPixels(size string) bool {
	w, h, ok := strings.Cut(strings.ToLower(strings.TrimSpace(size)), "x")
	if !ok {
		return false
	}
	x, err1 := strconv.Atoi(strings.TrimSpace(w))
	y, err2 := strconv.Atoi(strings.TrimSpace(h))
	return err1 == nil && err2 == nil && x > 0 && y > 0
}

// shapeOf is size without a tier given as size: a ratio, WIDTHxHEIGHT, or "".
func shapeOf(size string) string {
	size = strings.TrimSpace(size)
	if tierOf(size) != "" {
		return ""
	}
	return size
}

// ImageTier is the resolution to ask for: arg (1K, 2K, 4K, or auto for
// none), else a tier given as size, else fallback (the configured default).
// An explicit WIDTHxHEIGHT is the size asked, and no tier goes beside it.
func ImageTier(arg, size, fallback string) (string, error) {
	arg = strings.TrimSpace(arg)
	t := tierOf(arg)
	if t == "" && arg != "" && !strings.EqualFold(arg, "auto") {
		return "", fmt.Errorf("resolution is 1K, 2K or 4K (or auto for the model's own), not %q", arg)
	}
	if !strings.EqualFold(arg, "auto") && t == "" {
		t = tierOf(size)
		if t == "" {
			t = tierOf(fallback)
		}
	}
	if isPixels(size) {
		t = ""
	}
	return t, nil
}

// AskedTier is the tier a drawing was asked at, for PixelsSaid: the one
// sent as resolution, else one given as size ("4K").
func AskedTier(tier, size string) string {
	if tier != "" {
		return tier
	}
	return tierOf(size)
}

// tierEdge is the long side, in pixels, a tier names.
func tierEdge(t string) int {
	switch t {
	case "1K":
		return 1024
	case "2K":
		return 2048
	case "4K":
		return 4096
	}
	return 0
}

func bareModel(model string) string {
	m := strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndex(m, "/"); i >= 0 {
		m = m[i+1:]
	}
	return m
}

func fixedSizes(model string) bool {
	m := bareModel(model)
	return strings.HasPrefix(m, "dall-e") || strings.HasPrefix(m, "gpt-image-1") || strings.HasPrefix(m, "chatgpt-image")
}

func gptImageAny(model string) bool {
	rest, ok := strings.CutPrefix(bareModel(model), "gpt-image-")
	if !ok {
		return false
	}
	n := strings.IndexFunc(rest, func(r rune) bool { return r < '0' || r > '9' })
	if n < 0 {
		n = len(rest)
	}
	v, err := strconv.Atoi(rest[:n])
	return err == nil && v >= 2
}

// takesImageSize is whether a model can be asked for an imageSize past 1K.
func takesImageSize(model string) bool {
	m := bareModel(model)
	switch {
	case strings.HasPrefix(m, "gemini-2"):
		return false
	case strings.HasPrefix(m, "gemini-") || strings.HasPrefix(m, "nano-banana"):
		return !strings.Contains(m, "lite")
	}
	return true
}

var aspectRatios = []string{"1:1", "4:3", "3:4", "16:9", "9:16", "3:2", "2:3", "21:9"}

// aspectOf is the ratio an images API size ("1536x1024") is, as the models
// that take a ratio name it: the nearest of those they take. "" for none or
// "auto"; a ratio is returned as it is.
func aspectOf(size string) string {
	size = strings.ReplaceAll(strings.TrimSpace(size), " ", "")
	if a, b, ok := strings.Cut(size, ":"); ok {
		x, err1 := strconv.ParseFloat(a, 64)
		y, err2 := strconv.ParseFloat(b, 64)
		if err1 == nil && err2 == nil && x > 0 && y > 0 {
			return size
		}
		return ""
	}
	if !isPixels(size) {
		return ""
	}
	w, h, _ := strings.Cut(strings.ToLower(size), "x")
	x, _ := strconv.ParseFloat(w, 64)
	y, _ := strconv.ParseFloat(h, 64)
	best, bestDiff := "", math.Inf(1)
	for _, ratio := range aspectRatios {
		ra, rb := ratioParts(ratio)
		diff := math.Abs(math.Log((x / y) / (ra / rb)))
		if diff < bestDiff {
			best, bestDiff = ratio, diff
		}
	}
	return best
}

func ratioParts(r string) (float64, float64) {
	a, b, ok := strings.Cut(strings.ReplaceAll(r, " ", ""), ":")
	x, err1 := strconv.ParseFloat(a, 64)
	y, err2 := strconv.ParseFloat(b, 64)
	if !ok || err1 != nil || err2 != nil || x <= 0 || y <= 0 {
		return 1, 1
	}
	return x, y
}

// tierPixels is WIDTHxHEIGHT for tier t at ratio r (1:1 for none): its long
// side the tier's, each side a multiple of 16. gpt holds it to GPT Image
// 2's limits: an edge of 3840 at most, 655,360 to 8,294,400 pixels.
func tierPixels(t, r string, gpt bool) string {
	a, b := ratioParts(r)
	edge := float64(tierEdge(t))
	if gpt {
		edge = min(edge, 3840)
	}
	w, h := edge, edge*b/a
	if b > a {
		w, h = edge*a/b, edge
	}
	round := math.Round
	if gpt {
		const most, least = 8294400, 655360
		if area := w * h; area > most {
			f := math.Sqrt(most / area)
			w, h, round = w*f, h*f, math.Floor
		} else if area < least {
			f := math.Sqrt(least / area)
			w, h, round = w*f, h*f, math.Ceil
		}
	}
	px := func(v float64) int { return max(16, int(round(v/16))*16) }
	return fmt.Sprintf("%dx%d", px(w), px(h))
}

// openAIImagesSize is the size an OpenAI-shaped images API is asked for: the
// size asked when no tier is, the model's own size when it only draws those,
// else WIDTHxHEIGHT from the tier and ratio.
func openAIImagesSize(model, size, t string) string {
	if t == "" {
		return size
	}
	if isSeedream(model) {
		if s, err := seedreamSize(model, size, t); err == nil {
			return s
		}
	}
	if fixedSizes(model) {
		return size
	}
	return tierPixels(t, aspectOf(size), gptImageAny(model))
}

// imageSizeOf is the Gemini imageSize bucket an images API size asks for:
// the smallest whose long side covers the size asked, and "" when there is
// nothing to ask.
func imageSizeOf(size string) string {
	w, h, ok := strings.Cut(strings.ToLower(strings.TrimSpace(size)), "x")
	if !ok {
		return ""
	}
	x, err1 := strconv.ParseFloat(w, 64)
	y, err2 := strconv.ParseFloat(h, 64)
	if err1 != nil || err2 != nil || x <= 0 || y <= 0 {
		return ""
	}
	switch m := math.Max(x, y); {
	case m > 2048:
		return "4K"
	case m > 1024:
		return "2K"
	}
	return ""
}

var (
	seedream40Tiers   = []string{"1K", "2K", "4K"}
	seedream45Tiers   = []string{"2K", "4K"}
	seedream5LiteTier = []string{"2K", "3K", "4K"}
	seedream5Tiers    = []string{"1K", "1.5K", "2K"}
)

var arkTierSizes = map[string]map[string]string{
	"1K": {"1:1": "1024x1024", "4:3": "1152x864", "3:4": "864x1152", "16:9": "1280x720", "9:16": "720x1280", "3:2": "1248x832", "2:3": "832x1248", "21:9": "1512x648"},
	"2K": arkRatioSizes,
	"4K": {"1:1": "4096x4096", "4:3": "4704x3520", "3:4": "3520x4704", "16:9": "5504x3040", "9:16": "3040x5504", "3:2": "4992x3328", "2:3": "3328x4992", "21:9": "6240x2656"},
}

var seedream5Sizes = map[string]map[string]string{
	"1K": {"1:1": "1024x1024", "4:3": "1152x864", "3:4": "864x1152", "16:9": "1424x800", "9:16": "800x1424", "3:2": "1248x832", "2:3": "832x1248", "21:9": "1568x672"},
	"2K": {"1:1": "2048x2048", "4:3": "2368x1776", "3:4": "1776x2368", "16:9": "2816x1584", "9:16": "1584x2816", "3:2": "2496x1664", "2:3": "1664x2496", "21:9": "3136x1344"},
}

func seedreamTiersOf(model string) []string {
	m := strings.ReplaceAll(bareModel(model), ".", "-")
	switch {
	case !strings.Contains(m, "seedream"):
		return nil
	case strings.Contains(m, "seedream-4-5"):
		return seedream45Tiers
	case strings.Contains(m, "seedream-4"):
		return seedream40Tiers
	case strings.Contains(m, "seedream-5-0-lite") || strings.Contains(m, "seedream-5-lite"):
		return seedream5LiteTier
	case strings.Contains(m, "seedream-5"):
		return seedream5Tiers
	}
	return nil
}

func tierValue(t string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSuffix(t, "K"), 64)
	return v
}

func nearestTier(t string, tiers []string) string {
	if len(tiers) == 0 || slices.Contains(tiers, t) {
		return t
	}
	best := ""
	for _, x := range tiers {
		if tierValue(x) <= tierValue(t) && (best == "" || tierValue(x) > tierValue(best)) {
			best = x
		}
	}
	if best == "" {
		best = tiers[0]
	}
	return best
}

func isSeedream(model string) bool {
	return strings.Contains(bareModel(model), "seedream")
}

func seedreamSize(model, size, t string) (string, error) {
	if t == "" {
		return arkSize(size)
	}
	t = nearestTier(t, seedreamTiersOf(model))
	size = strings.ReplaceAll(strings.TrimSpace(size), " ", "")
	if size == "" || strings.EqualFold(size, "auto") || !strings.Contains(size, ":") {
		return t, nil
	}
	table := arkTierSizes
	if slices.Equal(seedreamTiersOf(model), seedream5Tiers) {
		table = seedream5Sizes
	}
	if px, ok := table[t][size]; ok {
		return px, nil
	}
	if _, ok := table["2K"][size]; ok {
		return t, nil
	}
	return arkSize(size)
}

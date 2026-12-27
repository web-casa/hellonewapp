package ui

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"
)

// Design tokens, the same values as web/src/styles.css. The shell is neutral;
// colour comes from each app's accent, and green, amber and red mean security.
var (
	cBg         = s.LightDark(s.Hex("#f6f7f8"), s.Hex("#0e1012"))
	cSurface    = s.LightDark(s.Hex("#ffffff"), s.Hex("#16191c"))
	cSunken     = s.LightDark(s.Hex("#eceef1"), s.Hex("#1f2327"))
	cInk        = s.LightDark(s.Hex("#14171a"), s.Hex("#eceef0"))
	cInk2       = s.LightDark(s.Hex("#474f58"), s.Hex("#b3bac1"))
	cInk3       = s.LightDark(s.Hex("#5f6871"), s.Hex("#939ba3"))
	cLine       = s.LightDark(s.RGBA(20, 23, 26, 0.10), s.RGBA(255, 255, 255, 0.10))
	cLineStrong = s.LightDark(s.RGBA(20, 23, 26, 0.22), s.RGBA(255, 255, 255, 0.24))
	cAccent     = s.LightDark(s.Hex("#2446c8"), s.Hex("#9db2ff"))
	cAccentFill = s.LightDark(s.Hex("#2446c8"), s.Hex("#3f62e6"))
	cGood       = s.LightDark(s.Hex("#12693c"), s.Hex("#63cf92"))
	cWarn       = s.LightDark(s.Hex("#855000"), s.Hex("#ebb553"))
	cBad        = s.LightDark(s.Hex("#b3261e"), s.Hex("#ff9389"))
	cGoodTint   = s.LightDark(s.Hex("#12693c").Alpha(0.11), s.Hex("#63cf92").Alpha(0.13))
	cWarnTint   = s.LightDark(s.Hex("#855000").Alpha(0.11), s.Hex("#ebb553").Alpha(0.13))
	cBadTint    = s.LightDark(s.Hex("#b3261e").Alpha(0.10), s.Hex("#ff9389").Alpha(0.13))

	// Screenshot plates follow the captured theme, not the app's.
	cPlateLight = s.Hex("#ffffff")
	cPlateDark  = s.Hex("#12161f")
)

// Type scale and shapes.
var (
	tDisplay = s.Of(s.FontSize(32), s.FontWeight(s.Bold), s.LetterSpacing(-0.6), s.LineHeight(1.15), s.TextColor(cInk))
	tTitle   = s.Of(s.FontSize(20), s.FontWeight(s.Semibold), s.LetterSpacing(-0.2), s.TextColor(cInk))
	tHeading = s.Of(s.FontSize(16), s.FontWeight(s.Semibold), s.TextColor(cInk))
	tStrong  = s.Of(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(cInk))
	tBody    = s.Of(s.FontSize(14), s.LineHeight(1.5), s.TextColor(cInk2))
	tSmall   = s.Of(s.FontSize(12.5), s.LineHeight(1.4), s.TextColor(cInk3))
	tMono    = s.Of(s.FontSize(12), s.Font("monospace"), s.TextColor(cInk2))
	tNumber  = s.Of(s.FontSize(20), s.FontWeight(s.Semibold), s.TextColor(cInk))

	fill     = s.Width(s.Fill)
	page     = s.Of(fill, s.Grow(1), s.Padding(28, 32, 48, 32), s.Gap(36))
	card     = s.Of(s.Background(cSurface), s.BorderWidth(1), s.BorderColor(cLine), s.Radius(16), s.Padding(20))
	tile     = s.Of(s.Radius(20), s.Overflow(s.Clip))
	ruleTop  = s.Of(s.BorderWidth(1, 0, 0, 0), s.BorderColor(cLine))
	ruleLow  = s.Of(s.BorderWidth(0, 0, 1, 0), s.BorderColor(cLine))
	twoUp    = s.Of(fill, s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(16))
	quiet    = s.Of(s.Background(cSurface), s.TextColor(cInk), s.BorderWidth(1), s.BorderColor(cLineStrong), s.Radius(10), s.Padding(7, 14), s.FontWeight(s.Medium), s.Hover(s.Background(cSunken)))
	getPill  = s.Of(s.Background(cAccentFill), s.TextColor(s.Hex("#ffffff")), s.Radius(999), s.Padding(9, 20), s.FontWeight(s.Semibold), s.Hover(s.Opacity(0.92)), s.Disabled(s.Background(cSunken), s.TextColor(cInk3), s.Opacity(1)))
	textLink = s.Of(s.TextColor(cAccent), s.FontWeight(s.Medium), s.FontSize(13.5))
	popShade = s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, 0.12)}, s.BoxShadow{Y: 14, Blur: 40, Color: s.RGBA(0, 0, 0, 0.22)})
	shotLift = s.Shadow(s.BoxShadow{Y: 1, Blur: 1, Color: s.RGBA(0, 0, 0, 0.08)}, s.BoxShadow{Y: 10, Blur: 24, Color: s.RGBA(0, 0, 0, 0.16)})
)

func brand(base *ui.Theme, dark bool) *ui.Theme {
	pick := func(l, d string) s.Color {
		if dark {
			return s.Hex(d)
		}
		return s.Hex(l)
	}
	t := *base.WithAccent(pick("#2446c8", "#3f62e6"))
	t.Background, t.Text, t.TextMuted = pick("#f6f7f8", "#0e1012"), pick("#14171a", "#eceef0"), pick("#5f6871", "#939ba3")
	t.Surface, t.SurfaceHover, t.SurfacePressed = pick("#ffffff", "#16191c"), pick("#eceef1", "#1f2327"), pick("#e1e4e8", "#292e33")
	t.Focus = pick("#2446c8", "#9db2ff")
	t.Radius, t.FontSize = 9, 14
	return &t
}

var lightTheme, darkTheme = brand(ui.LightTheme(), false), brand(ui.DarkTheme(), true)

var accents = map[string]s.Color{}

// accentOf parses an app's accent once; a bad value falls back to neutral grey.
func accentOf(hex string) s.Color {
	if c, ok := accents[hex]; ok {
		return c
	}
	c, err := s.ParseHex(hex)
	if err != nil {
		c = s.Hex("#64748b")
	}
	accents[hex] = c
	return c
}

var washes = map[string]s.Color{}

// washOf tints the surface with an app's accent. Pairs are kept because the
// style package tracks a limited number of distinct ones; past that, plain grey.
func washOf(hex string) s.Color {
	if c, ok := washes[hex]; ok {
		return c
	}
	if len(washes) >= 120 {
		return cSunken
	}
	a := accentOf(hex)
	c := s.LightDark(s.Hex("#ffffff").MixOklab(a, 0.11), s.Hex("#16191c").MixOklab(a, 0.14))
	washes[hex] = c
	return c
}

func icon(body string) *ui.SVG {
	return ui.MustParseSVG(fmt.Appendf(nil, `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">%s</svg>`, body))
}

// Icons, drawn on Lucide's 24px grid (ISC licence).
var (
	icDiscover  = icon(`<circle cx="12" cy="12" r="10"/><path d="m16.2 7.8-2.1 6.3-6.3 2.1 2.1-6.3z"/>`)
	icBrowse    = icon(`<rect x="3" y="3" width="7" height="7" rx="1"/><rect x="14" y="3" width="7" height="7" rx="1"/><rect x="14" y="14" width="7" height="7" rx="1"/><rect x="3" y="14" width="7" height="7" rx="1"/>`)
	icSwap      = icon(`<path d="m16 3 4 4-4 4"/><path d="M20 7H4"/><path d="m8 21-4-4 4-4"/><path d="M4 17h16"/>`)
	icTerminal  = icon(`<path d="m4 17 6-6-6-6"/><path d="M12 19h8"/>`)
	icDownload  = icon(`<path d="M12 15V3"/><path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><path d="m7 10 5 5 5-5"/>`)
	icBookmark  = icon(`<path d="m19 21-7-4-7 4V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2z"/>`)
	icSettings  = icon(`<path d="M20 7h-9"/><path d="M14 17H5"/><circle cx="17" cy="17" r="3"/><circle cx="7" cy="7" r="3"/>`)
	icSearch    = icon(`<circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/>`)
	icBack      = icon(`<path d="m15 18-6-6 6-6"/>`)
	icNext      = icon(`<path d="m9 18 6-6-6-6"/>`)
	icClose     = icon(`<path d="M18 6 6 18"/><path d="m6 6 12 12"/>`)
	icClean     = icon(`<path d="M20 13c0 5-3.5 7.5-7.7 9a1 1 0 0 1-.6 0C7.5 20.500 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.500-1.200 6.200-2.700a1.200 1.200 0 0 1 1.600 0C14.500 3.800 17 5 19 5a1 1 0 0 1 1 1z"/><path d="m9 12 2 2 4-4"/>`)
	icHeuristic = icon(`<path d="M20 13c0 5-3.5 7.5-7.7 9a1 1 0 0 1-.6 0C7.5 20.500 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.500-1.200 6.200-2.700a1.200 1.200 0 0 1 1.600 0C14.500 3.800 17 5 19 5a1 1 0 0 1 1 1z"/><path d="M12 8v4"/><path d="M12 16h.01"/>`)
	icUnknown   = icon(`<circle cx="12" cy="12" r="10"/><path d="M9.100 9a3 3 0 0 1 5.800 1c0 2-3 3-3 3"/><path d="M12 17h.01"/>`)
	icBlocked   = icon(`<path d="M15.300 2a2 2 0 0 1 1.400.6l4.700 4.700a2 2 0 0 1 .6 1.400v6.600a2 2 0 0 1-.6 1.400l-4.700 4.700a2 2 0 0 1-1.400.6H8.700a2 2 0 0 1-1.400-.6l-4.700-4.700a2 2 0 0 1-.6-1.400V8.700a2 2 0 0 1 .6-1.400l4.700-4.700A2 2 0 0 1 8.700 2z"/><path d="m15 9-6 6"/><path d="m9 9 6 6"/>`)
	icRefresh   = icon(`<path d="M3 12a9 9 0 0 1 9-9 9.800 9.800 0 0 1 6.700 2.700L21 8"/><path d="M21 3v5h-5"/><path d="M21 12a9 9 0 0 1-9 9 9.800 9.800 0 0 1-6.700-2.700L3 16"/><path d="M8 16H3v5"/>`)
)

package main

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

// Falconry leather and brass on warm graphite. One dark palette on
// purpose: this is an operator console, and the scope boundary
// should look the same on every machine. Fonts and icons stay the
// toolkit's own — the binary carries no external assets.
var (
	colBG      = hex(0x16, 0x13, 0x0f)
	colPanel   = hex(0x1e, 0x1a, 0x15)
	colPanelHi = hex(0x27, 0x21, 0x19)
	colGraph   = hex(0x1a, 0x16, 0x11)
	colLine    = hex(0x3a, 0x32, 0x27)
	colGrid    = color.NRGBA{R: 0xf0, G: 0xe8, B: 0xda, A: 0x0d}
	colText    = hex(0xf0, 0xe8, 0xda)
	colMuted   = hex(0xb8, 0xab, 0x96)
	colBrass   = hex(0xc9, 0x9a, 0x4a)
	colBrassHi = hex(0xdc, 0xb2, 0x68)
	colInk     = hex(0x24, 0x1b, 0x0e) // text on brass
	colSage    = hex(0x9d, 0xbb, 0x8a)
	colClay    = hex(0xd9, 0x8a, 0x73)
)

func hex(r, g, b uint8) color.NRGBA { return color.NRGBA{R: r, G: g, B: b, A: 0xff} }

type aylmeriTheme struct{ base fyne.Theme }

func newTheme() fyne.Theme { return &aylmeriTheme{base: theme.DarkTheme()} }

func (t *aylmeriTheme) Color(name fyne.ThemeColorName, variant fyne.ThemeVariant) color.Color {
	switch name {
	case theme.ColorNameBackground:
		return colBG
	case theme.ColorNameForeground:
		return colText
	case theme.ColorNameDisabled, theme.ColorNamePlaceHolder:
		return colMuted
	case theme.ColorNamePrimary, theme.ColorNameHyperlink, theme.ColorNameFocus:
		return colBrass
	case theme.ColorNameForegroundOnPrimary:
		return colInk
	case theme.ColorNameSuccess:
		return colSage
	case theme.ColorNameError:
		return colClay
	case theme.ColorNameWarning:
		return colBrassHi
	case theme.ColorNameButton, theme.ColorNameInputBackground,
		theme.ColorNameHeaderBackground:
		return colPanelHi
	case theme.ColorNameDisabledButton:
		return colPanel
	case theme.ColorNameMenuBackground, theme.ColorNameOverlayBackground:
		return colPanel
	case theme.ColorNameHover, theme.ColorNamePressed, theme.ColorNameSelection:
		return color.NRGBA{R: 0xc9, G: 0x9a, B: 0x4a, A: 0x2e}
	case theme.ColorNameSeparator, theme.ColorNameInputBorder,
		theme.ColorNameInnerWindowBorder, theme.ColorNameInnerWindowBorderInactive:
		return colLine
	case theme.ColorNameScrollBar:
		return colLine
	case theme.ColorNameScrollBarBackground:
		return color.Transparent
	case theme.ColorNameShadow:
		return color.NRGBA{A: 0x66}
	}
	return t.base.Color(name, variant)
}

func (t *aylmeriTheme) Font(style fyne.TextStyle) fyne.Resource {
	return t.base.Font(style)
}

func (t *aylmeriTheme) Icon(name fyne.ThemeIconName) fyne.Resource {
	return t.base.Icon(name)
}

func (t *aylmeriTheme) Size(name fyne.ThemeSizeName) float32 {
	switch name {
	case theme.SizeNameText:
		return 13
	case theme.SizeNameCaptionText:
		return 12
	case theme.SizeNameSubHeadingText:
		return 16
	case theme.SizeNameHeadingText:
		return 20
	case theme.SizeNamePadding:
		return 4
	case theme.SizeNameInnerPadding:
		return 4
	case theme.SizeNameInputBorder:
		return 1
	case theme.SizeNameInputRadius:
		return 6
	case theme.SizeNameSelectionRadius:
		return 6
	}
	return t.base.Size(name)
}

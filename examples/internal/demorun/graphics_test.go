package demorun

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	picture "nimbleterminal.dev/ntpicture"
)

func TestSixelResizeCoalescing(t *testing.T) {
	t.Setenv("NTCHARTS_QRCODE_SOLID", "0")
	g := NewGraphics()
	state := picture.TerminalState{ImageProtocol: tea.ImageProtocolSixel}
	update := func(msg tea.Msg) tea.Cmd {
		_, _, _, cmd := g.Update(state, msg)
		return cmd
	}
	support := tea.ImageSupportMsg{Protocol: tea.ImageProtocolSixel, CellWidth: 8, CellHeight: 16}
	if update(support) != nil || g.Resizing() {
		t.Fatal("initial discovery delayed")
	}
	first := update(tea.WindowSizeMsg{Width: 80, Height: 25})
	last := update(tea.WindowSizeMsg{Width: 81, Height: 25})
	if first == nil || last == nil || !g.Resizing() {
		t.Fatal("missing settle timer")
	}
	if update(first()) != nil || !g.Resizing() {
		t.Fatal("stale resize resumed drawing")
	}
	if update(support) != nil || !g.Resizing() {
		t.Fatal("duplicate size report reset pending resize")
	}
	done := last()
	if clear := update(done); clear == nil || clear() != tea.ClearScreen() || g.Resizing() {
		t.Fatal("final resize did not clear and resume")
	}
	if update(done) != nil {
		t.Fatal("duplicate completion cleared screen")
	}
	support.CellWidth++
	font := update(support)
	if font == nil || !g.Resizing() {
		t.Fatal("font resize skipped")
	}
	g.Enabled = false
	update(nil)
	if update(font()) != nil || g.Resizing() {
		t.Fatal("old Sixel timer affected glyphs")
	}
}

func TestPreferredModeAndOverlayGeometry(t *testing.T) {
	t.Setenv("NTCHARTS_QRCODE_SOLID", "0")
	g := NewGraphics()
	state := picture.TerminalState{Kitty: picture.KittyCapabilitySupported, ImageProtocol: tea.ImageProtocolITerm2, CellPixelWidth: 7, CellPixelHeight: 17}
	report := tea.ImageSupportMsg{Protocol: tea.ImageProtocolITerm2, CellWidth: 10, CellHeight: 20}
	if p, w, h, _ := g.Update(state, report); p != tea.ImageProtocolKitty || w != 7 || h != 17 {
		t.Fatalf("expected native Kitty with session geometry, got %v %dx%d", p, w, h)
	}
	state.Kitty = picture.KittyCapabilityUnsupported
	if p, w, h, _ := g.Update(state, nil); p != tea.ImageProtocolITerm2 || w != 10 || h != 20 {
		t.Fatalf("expected overlay with renderer geometry, got %v %dx%d", p, w, h)
	}
	state.ImageProtocol = tea.ImageProtocolSixel
	if p, _, _, _ := g.Update(state, nil); p != tea.ImageProtocolHalfBlocks {
		t.Fatal("used a stale renderer report")
	}
}

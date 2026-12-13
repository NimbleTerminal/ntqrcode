package main

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"
	picture "nimbleterminal.dev/ntpicture"
	"nimbleterminal.dev/ntqrcode/qrcode"
)

// Run the example's real host routing with asynchronous frames and capture
// terminal output without starting a terminal program or probing a terminal.
func pump(m *model, cmd tea.Cmd) (ids []int, raw string) {
	var visit func(tea.Cmd)
	visit = func(c tea.Cmd) {
		if c == nil {
			return
		}
		msg := c()
		if msg == nil {
			return
		}
		if r, ok := msg.(tea.RawMsg); ok {
			data := fmt.Sprint(r.Msg)
			raw += data
			if match := regexp.MustCompile(`\x1b_G[^;]*i=(\d+)`).FindStringSubmatch(data); match != nil && strings.Contains(data, "a=T") {
				id, _ := strconv.Atoi(match[1])
				ids = append(ids, id)
			}
			return
		}
		v := reflect.ValueOf(msg)
		if v.Kind() == reflect.Slice && v.Type().Elem() == reflect.TypeOf(tea.Cmd(nil)) {
			for i := 0; i < v.Len(); i++ {
				visit(v.Index(i).Interface().(tea.Cmd))
			}
			return
		}
		if _, ok := msg.(tea.QuitMsg); ok {
			return
		}
		_, next := m.Update(msg)
		visit(next)
	}
	visit(cmd)
	return
}

func TestTwoComponentsThroughPublicAPI(t *testing.T) {
	m := newModelWithSession(testSession(picture.KittyCapabilitySupported))
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 110, Height: 32})
	ids, _ := pump(m, cmd)
	if len(ids) != 2 || ids[0] == ids[1] {
		t.Fatalf("image IDs: %v", ids)
	}
	for _, qr := range m.codes {
		if qr.Err() != nil || !strings.ContainsRune(qr.View(), kitty.Placeholder) {
			t.Fatal("missing component")
		}
	}
	_, cmd = m.Update(tea.KeyPressMsg{Code: '2'})
	_, raw := pump(m, cmd)
	if m.codes[1] != nil || !strings.Contains(raw, fmt.Sprintf("a=d,d=I,i=%d", ids[1])) {
		t.Fatal("removal did not clean the second image")
	}
	_, cmd = m.Update(tea.KeyPressMsg{Code: '2'})
	replacement, _ := pump(m, cmd)
	for _, id := range replacement {
		if id == ids[0] || id == ids[1] {
			t.Fatal("restoration reused an image ID")
		}
	}
	_, cmd = m.Update(tea.KeyPressMsg{Code: 'n'})
	pump(m, cmd)
	if m.selected != 1 || m.codes[0].Err() != nil {
		t.Fatal("content update failed")
	}
	_, cmd = m.Update(tea.KeyPressMsg{Code: 'g'})
	_, raw = pump(m, cmd)
	if !strings.Contains(raw, "a=d,d=I,i=") || !strings.Contains(m.View().Content, "▀") {
		t.Fatal("glyph transition failed")
	}
	_, cmd = m.Update(tea.WindowSizeMsg{Width: 20, Height: 10})
	pump(m, cmd)
	if m.codes[0].Err() == nil || strings.Contains(m.View().Content, "▀") {
		t.Fatal("small layout cropped the QR")
	}
	_, cmd = m.Update(tea.WindowSizeMsg{Width: 110, Height: 32})
	pump(m, cmd)
	if m.codes[0].Err() != nil {
		t.Fatal("resize did not recover")
	}
	_, cmd = m.Update(tea.KeyPressMsg{Code: 'q'})
	pump(m, cmd)
	for _, qr := range m.codes {
		if qr.View() != "" {
			t.Fatal("quit did not close QR")
		}
	}
}

// A QR that qr.SetSize accepted must survive the host's pane layout unwrapped.
// lipgloss v2 widths include the border, so the pane must hand the QR the width
// that remains inside it. Sweep widths so every code meets its exact limit.
func TestPaneLayoutNeverWrapsAFittedQR(t *testing.T) {
	for _, solid := range []string{"0", "1"} {
		t.Run("solid="+solid, func(t *testing.T) {
			t.Setenv("TERM_PROGRAM", "")
			t.Setenv("NTCHARTS_QRCODE_SOLID", solid)
			m := newModelWithSession(testSession(picture.KittyCapabilityUnsupported))
			fitted := 0
			for width := 20; width <= 220; width++ {
				_, cmd := m.Update(tea.WindowSizeMsg{Width: width, Height: 90})
				pump(m, cmd)
				content := m.View().Content
				for i, qr := range m.codes {
					if qr == nil || qr.Err() != nil {
						continue
					}
					fitted++
					for _, row := range strings.Split(qr.View(), "\n") {
						if !strings.Contains(content, row) {
							t.Fatalf("width %d: QR %d row wrapped or altered by the pane layout", width, i+1)
						}
					}
				}
			}
			if fitted == 0 {
				t.Fatal("sweep never fitted a QR")
			}
		})
	}
}

func testSession(capability picture.KittyCapability) *picture.TerminalSession {
	tmux := false
	return picture.NewTerminalSession(picture.TerminalOptions{Kitty: capability, SharedMemory: picture.KittyCapabilityUnsupported, TmuxPassthrough: &tmux})
}

func TestTmuxSixelDetectionAndPlacement(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "")
	t.Setenv("NTCHARTS_QRCODE_SOLID", "0")
	tmux := true
	m := newModelWithSession(picture.NewTerminalSession(picture.TerminalOptions{
		TmuxPassthrough: &tmux, Kitty: picture.KittyCapabilitySupported,
		SharedMemory: picture.KittyCapabilityUnsupported,
	}))
	send := func(msg tea.Msg) string { _, cmd := m.Update(msg); _, raw := pump(m, cmd); return raw }
	send(tea.WindowSizeMsg{Width: 81, Height: 24})
	raw := send(tea.ImageSupportMsg{Protocol: tea.ImageProtocolSixel, CellWidth: 9, CellHeight: 19})
	v := m.View()
	if !strings.Contains(raw, "a=d,d=I") || !strings.Contains(v.Content, "Sixel") || len(v.Images) != 2 {
		t.Fatalf("switch to Sixel: %d images, %q", len(v.Images), raw)
	}
	for i, im := range v.Images {
		if im.X != 1+i*41 || im.Y != 3 || im.Width > 38 || im.Height > 18 || im.Image.Bounds().Dx() != im.Width*9 || im.Image.Bounds().Dy() != im.Height*19 {
			t.Fatalf("bad placement: %+v", im)
		}
	}
	send(tea.KeyPressMsg{Code: '2'})
	if len(m.View().Images) != 1 {
		t.Fatal("removed overlay still visible")
	}
	send(tea.KeyPressMsg{Code: '2'})
	send(tea.KeyPressMsg{Code: 'g'})
	// The same height that fits two Sixel images is one row short for framed glyphs.
	if len(m.View().Images) != 0 || !errors.Is(m.codes[0].Err(), qrcode.ErrDoesNotFit) {
		t.Fatal("undersized glyph view retained overlay or cropped QR")
	}
	send(tea.KeyPressMsg{Code: '2'})
	if m.codes[0].Err() != nil {
		t.Fatal("single glyph should fit without the frame")
	}
	send(tea.WindowSizeMsg{Width: 81, Height: 25})
	if len(m.View().Images) != 0 || !strings.Contains(m.View().Content, "▀") {
		t.Fatalf("forced glyphs failed: %v, %d overlays", m.codes[0].Err(), len(m.View().Images))
	}
	send(tea.KeyPressMsg{Code: 'g'})
	send(tea.WindowSizeMsg{Width: 11, Height: 7})
	if len(m.View().Images) != 0 {
		t.Fatal("undersized pane kept overlay")
	}
	send(tea.WindowSizeMsg{Width: 81, Height: 24})
	if len(m.View().Images) != 1 {
		t.Fatal("resize did not restore overlay")
	}
	send(tea.KeyPressMsg{Code: 'q'})
	if len(m.View().Images) != 0 {
		t.Fatal("quit kept overlay")
	}
}

func TestITermGlyphGeometryAndRecovery(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "iTerm.app")
	t.Setenv("NTCHARTS_QRCODE_SOLID", "0")
	m := newModelWithSession(testSession(picture.KittyCapabilityUnsupported))
	send := func(msg tea.Msg) {
		_, cmd := m.Update(msg)
		pump(m, cmd)
	}
	send(tea.WindowSizeMsg{Width: 80, Height: 25})
	send(uv.CellSizeEvent{Width: 7, Height: 17})
	send(uv.PixelSizeEvent{Width: 570, Height: 462})
	send(tea.ImageSupportMsg{Protocol: tea.ImageProtocolITerm2, CellWidth: 7, CellHeight: 17})
	if len(m.View().Images) != 2 {
		t.Fatal("missing initial iTerm2 images")
	}
	send(tea.KeyPressMsg{Code: 'g'})
	v := m.View()
	if len(v.Images) != 0 || !strings.Contains(v.Content, "7×17 px/cell") || !strings.Contains(v.Content, "need 56×25 cells, have 37×19") {
		t.Fatalf("missing fit details: %s", v.Content)
	}
	send(tea.KeyPressMsg{Code: '2'})
	v = m.View()
	if m.codes[0].Err() != nil || len(v.Images) != 0 || strings.Count(v.Content, "\n") != 24 || !strings.ContainsAny(v.Content, "▌▐█") {
		t.Fatal("single 7×17 glyph QR did not fit the full pane")
	}
	for _, row := range strings.Split(v.Content, "\n") {
		if ansi.StringWidth(row) > 80 {
			t.Fatal("full pane QR overflow")
		}
	}
	send(tea.KeyPressMsg{Code: '2'})
	// Direct cell reports take priority over estimates from the window or renderer.
	send(uv.CellSizeEvent{Width: 8, Height: 17})
	send(tea.ImageSupportMsg{Protocol: tea.ImageProtocolITerm2, CellWidth: 7, CellHeight: 17})
	v = m.View()
	if len(v.Images) != 0 || !strings.Contains(v.Content, "8×17 px/cell") || !strings.Contains(v.Content, "▀") || m.codes[0].Err() != nil {
		t.Fatal("font change did not restore the fitted glyph QR")
	}
	send(tea.KeyPressMsg{Code: 'q'})
}

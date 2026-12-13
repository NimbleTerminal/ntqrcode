package qrcode

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/png"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi/sixel"
)

// Exercise Bubble Tea's actual terminal encoders, including Sixel band
// rounding, without reading a terminal or depending on its capabilities.
type overlayHost struct{ qr *Model }

func (h overlayHost) Init() tea.Cmd { return tea.RequestImageSupport }

func (h overlayHost) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if support, ok := msg.(tea.ImageSupportMsg); ok {
		return h, h.qr.SetImageProtocol(support.Protocol, support.CellWidth, support.CellHeight)
	}
	cmd := h.qr.Update(msg)
	if len(h.qr.TeaImages(0, 0)) > 0 {
		return h, tea.Sequence(cmd, tea.Quit)
	}
	return h, cmd
}

func (h overlayHost) View() tea.View {
	v := tea.NewView(h.qr.View() + "\nfooter")
	v.Images = h.qr.TeaImages(0, 0)
	return v
}

func TestOverlayWirePixels(t *testing.T) {
	for _, protocol := range []tea.ImageProtocol{tea.ImageProtocolSixel, tea.ImageProtocolITerm2} {
		t.Run(protocol.String(), func(t *testing.T) {
			const payload = "https://nimbleterminal.com/"
			m := component(t, payload, ids())
			run(m.SetSize(40, 20), m)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var out bytes.Buffer
			program := tea.NewProgram(overlayHost{m},
				tea.WithContext(ctx), tea.WithInput(nil), tea.WithOutput(&out),
				tea.WithWindowSize(50, 25), tea.WithImageProtocol(protocol),
				tea.WithoutSignalHandler(),
			)
			if _, err := program.Run(); err != nil {
				t.Fatalf("render: %v, layout: %v", err, m.Err())
			}
			var img image.Image
			var err error
			if protocol == tea.ImageProtocolSixel {
				match := regexp.MustCompile(`\x1bP[0-9;]*q([^\x1b]+)\x1b\\`).FindSubmatch(out.Bytes())
				if match == nil {
					t.Fatal("missing Sixel output")
				}
				img, err = new(sixel.Decoder).Decode(bytes.NewReader(match[1]))
			} else {
				match := regexp.MustCompile(`1337;File=[^:]+:([A-Za-z0-9+/=]+)`).FindSubmatch(out.Bytes())
				if match == nil {
					t.Fatal("missing iTerm2 output")
				}
				img, err = png.Decode(base64.NewDecoder(base64.StdEncoding, bytes.NewReader(match[1])))
			}
			if err != nil {
				t.Fatal(err)
			}
			decode(t, img, payload)
			assertOverlayPixels(t, m, img, 8)
		})
	}
}

func assertOverlayPixels(t *testing.T, m *Model, img image.Image, scale int) {
	t.Helper()
	side := len(m.code.modules) * scale
	if img.Bounds().Dx() < side || img.Bounds().Dy() < side {
		t.Fatal("cropped quiet zone", img.Bounds(), side)
	}
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			want := uint32(65535)
			if x < side && y < side && m.code.modules[y/scale][x/scale] {
				want = 0
			}
			r, g, b, a := img.At(x, y).RGBA()
			if r != want || g != want || b != want || a != 65535 {
				t.Fatalf("altered pixel at %d,%d: %d,%d,%d,%d", x, y, r, g, b, a)
			}
		}
	}
}

func TestSixelBandFitAndOverlayCleanup(t *testing.T) {
	m := component(t, "A", ids())
	n := len(m.code.modules)
	run(m.SetSize(n, n), m)
	run(m.SetImageProtocol(tea.ImageProtocolSixel, 1, 1), m)
	if !errors.Is(m.Err(), ErrDoesNotFit) || len(m.TeaImages(0, 0)) != 0 {
		t.Fatal("partial sixel band must not cut quiet zone")
	}
	run(m.SetSize(n, n+1), m)
	images := m.TeaImages(3, 4)
	if len(images) != 1 || images[0].X != 3 || images[0].Y != 4 || images[0].Height != 30 || images[0].Clip != nil {
		t.Fatalf("placement: %+v, err %v", images, m.Err())
	}
	assertOverlayPixels(t, m, images[0].Image, 1)
	run(m.SetSize(70, 40), m)
	run(m.SetImageProtocol(tea.ImageProtocolITerm2, 9, 19), m)
	stale := messages(m.SetCode(encoded(t, "new", Medium)))
	run(m.SetTerminal(false, 8, 16), m)
	for _, msg := range stale {
		run(func() tea.Msg { return msg }, m)
	}
	if len(m.TeaImages(0, 0)) != 0 || !strings.Contains(m.View(), "▀") {
		t.Fatal("late overlay replaced glyphs")
	}
	run(m.SetImageProtocol(tea.ImageProtocolITerm2, 9, 19), m)
	if len(m.TeaImages(0, 0)) != 1 {
		t.Fatal("missing restored overlay")
	}
	run(m.Close(), m)
	if len(m.TeaImages(0, 0)) != 0 {
		t.Fatal("closed overlay retained")
	}
}

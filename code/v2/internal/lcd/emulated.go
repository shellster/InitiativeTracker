package lcd

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"sync"
)

const (
	screenshotFile = "screencap.png" // URL path served by the web page
	webserverPort  = 5678
)

// screenshotPath is where the PNG debug artifact is written: the temp
// directory, never the working directory (no repo litter).
var screenshotPath = filepath.Join(os.TempDir(), "initiative-tracker-screencap.png")

// Emulated draws to a PNG file served by a local web page instead of a
// serial screen, like v1's LcdEmulated.
type Emulated struct {
	orientation  Orientation
	portraitW    int
	portraitH    int
	screenImage  *image.RGBA
	mu           sync.Mutex
	screenshotMu sync.Mutex
	server       *http.Server
}

// newEmulated creates an emulated screen with the given portrait pixel
// dimensions, matching the real screen it stands in for.
func newEmulated(portraitW, portraitH int) (*Emulated, error) {
	s := &Emulated{
		orientation: OrientationPortrait,
		portraitW:   portraitW,
		portraitH:   portraitH,
		screenImage: newRGBA(portraitW, portraitH, Color{R: 0, G: 0, B: 0}),
	}
	s.saveScreenshotLocked()
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/"+screenshotFile, s.handleScreenshot)
	s.server = &http.Server{Addr: fmt.Sprintf("localhost:%d", webserverPort), Handler: mux}
	go func() {
		if err := s.server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "Error starting webserver! An instance might already be running on port %d.\n", webserverPort)
		}
	}()
	fmt.Fprintf(os.Stderr, "To see your emulated screen, open http://localhost:%d in a browser\n", webserverPort)
	return s, nil
}

func (s *Emulated) Initialize() error { return nil }
func (s *Emulated) Reset() error      { return nil }

// ScreenOff blanks the display to black, like the real screens going dark.
func (s *Emulated) ScreenOff() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.screenImage = newRGBA(s.Width(), s.Height(), Color{R: 0, G: 0, B: 0})
	s.saveScreenshotLocked()
	return nil
}

func (s *Emulated) ScreenOn() error         { return nil }
func (s *Emulated) SetBrightness(int) error { return nil }

func (s *Emulated) Width() int {
	if s.orientation.portraitFamily() {
		return s.portraitW
	}
	return s.portraitH
}

func (s *Emulated) Height() int {
	if s.orientation.portraitFamily() {
		return s.portraitH
	}
	return s.portraitW
}

func (s *Emulated) DisplayConfig() DisplayConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return ComputeDisplayConfig(s.Width(), s.Height(), defaultFont)
}

func (s *Emulated) SetOrientation(o Orientation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.orientation = o
	s.screenImage = newRGBA(s.Width(), s.Height(), Color{R: 0, G: 0, B: 0})
	s.saveScreenshotLocked()
	return nil
}

func (s *Emulated) Clear() error { return s.SetOrientation(s.orientation) }

func (s *Emulated) DisplayImage(img *image.RGBA, x, y, width, height int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if height == 0 {
		height = img.Bounds().Dy()
	}
	if width == 0 {
		width = img.Bounds().Dx()
	}
	if img.Bounds().Dy() > s.Height() {
		height = s.Height()
	}
	if img.Bounds().Dx() > s.Width() {
		width = s.Width()
	}
	// Paste (clipped) at (x, y) like PIL's Image.paste.
	for row := 0; row < height; row++ {
		dy := y + row
		if dy < 0 || dy >= s.Height() {
			continue
		}
		for col := 0; col < width; col++ {
			dx := x + col
			if dx < 0 || dx >= s.Width() {
				continue
			}
			s.screenImage.SetRGBA(dx, dy, img.RGBAAt(col, row))
		}
	}
	s.saveScreenshotLocked()
	return nil
}

func (s *Emulated) Close() error {
	if s.server != nil {
		return s.server.Close()
	}
	return nil
}

func (s *Emulated) saveScreenshotLocked() {
	s.screenshotMu.Lock()
	defer s.screenshotMu.Unlock()
	var buf bytes.Buffer
	if err := png.Encode(&buf, s.screenImage); err != nil {
		fmt.Fprintf(os.Stderr, "Error encoding screenshot: %v\n", err)
		return
	}
	if err := os.WriteFile(screenshotPath, buf.Bytes(), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "Error writing screenshot: %v\n", err)
	}
}

func (s *Emulated) handleIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html")
	fmt.Fprintf(w, `<!DOCTYPE html><html><head><title>Initiative Tracker Screen</title>`+
		`<style>html{background:#000;scrollbar-gutter:stable both-edges}`+
		`body{margin:0;display:flex;align-items:center;`+
		`justify-content:center;min-height:100vh}img{max-width:100%%;height:auto}</style>`+
		`</head><body><img src="/%s" id="myImage" />`+
		`<script>`+
		`setInterval(function(){`+
		`var myImageElement = document.getElementById('myImage');`+
		`myImageElement.src = '%s?rand=' + Math.random();`+
		`},250);`+
		`</script></body></html>`, screenshotFile, screenshotFile)
}

func (s *Emulated) handleScreenshot(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	var buf bytes.Buffer
	err := png.Encode(&buf, s.screenImage)
	s.mu.Unlock()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Write(buf.Bytes())
}

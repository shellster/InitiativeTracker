package lcd

import "fmt"

// New creates the screen driver named by the config's screen_model
// (same names as v1).
func New(model, comPort string) (Lcd, error) {
	switch model {
	case "LcdCommRevA":
		return newRevA(comPort)
	case "LcdCommRevB":
		return newRevB(comPort)
	case "LcdCommRevC":
		return newRevC(comPort)
	case "LcdCommRevD":
		return newRevD(comPort)
	case "LcdEmulated", "LcdSimulated":
		return newEmulated(480, 800)
	default:
		return nil, fmt.Errorf("unknown screen_model %q (supported: LcdCommRevA, LcdCommRevB, LcdCommRevC, LcdCommRevD, LcdEmulated)", model)
	}
}

// Abortable screens expose abort/resume of in-flight writes (all real
// screens share it via baseLcd; the emulated screen has none).
type Abortable interface {
	Abort()
	Resume()
}

// Abort asks in-flight screen writes to stop (used on Ctrl+C).
func Abort(l Lcd) {
	if a, ok := l.(Abortable); ok {
		a.Abort()
	}
}

// Resume re-enables writes (used before the final screen-off on exit).
func Resume(l Lcd) {
	if a, ok := l.(Abortable); ok {
		a.Resume()
	}
}

// NewEmulated creates an emulated screen with the given portrait pixel
// dimensions, for mirroring a real screen of that size.
func NewEmulated(port string, portraitW, portraitH int) (Lcd, error) {
	return newEmulated(portraitW, portraitH)
}

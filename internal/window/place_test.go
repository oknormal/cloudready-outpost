package window

import "testing"

func TestPlace(t *testing.T) {
	size := Size{W: 400, H: 500}
	at := func(x, y int) *Point { return &Point{X: x, Y: y} }
	for name, one := range map[string]struct {
		at   *Point
		size Size
		free Rect
		want Rect
	}{
		"a panel at the bottom":   {at(1196, 760), size, Rect{0, 0, 1280, 760}, Rect{872, 252, 400, 500}},
		"in the middle of it":     {at(600, 760), size, Rect{0, 0, 1280, 760}, Rect{400, 252, 400, 500}},
		"on top":                  {at(1196, 40), size, Rect{0, 40, 1280, 760}, Rect{872, 48, 400, 500}},
		"at the left":             {at(40, 716), size, Rect{40, 0, 1240, 800}, Rect{48, 292, 400, 500}},
		"at the right":            {at(1240, 100), size, Rect{0, 0, 1240, 800}, Rect{832, 8, 400, 500}},
		"the screen at the right": {at(2200, 690), size, Rect{1280, 0, 1000, 700}, Rect{1872, 182, 400, 500}},
		"above the first screen":  {at(-1000, -40), size, Rect{-1280, -1024, 1280, 984}, Rect{-1200, -548, 400, 500}},
		"no place at all":         {at(0, 0), size, Rect{0, 0, 1280, 760}, Rect{8, 8, 400, 500}},
		"far outside":             {at(9999, 9999), size, Rect{0, 0, 1280, 760}, Rect{872, 252, 400, 500}},
		"higher than the screen":  {at(600, 360), Size{W: 400, H: 900}, Rect{0, 0, 640, 360}, Rect{232, 8, 400, 344}},
		"a question by itself":    {nil, size, Rect{0, 0, 1280, 760}, Rect{440, 130, 400, 500}},
	} {
		if got := Place(one.at, one.size, one.free, Gap); got != one.want {
			t.Errorf("%s: %v, not %v", name, got, one.want)
		}
	}
}

func TestSettingsBounds(t *testing.T) {
	for _, tc := range []struct {
		name           string
		scale          float64
		content, frame Size
		free           Rect
		gap            int
		size, least    Size
	}{
		{"opening", 1, Size{400, 360}, Size{}, Rect{W: 1920, H: 1080}, 8, Size{780, 580}, Size{780, 580}},
		{"restoring larger", 1, Size{1000, 700}, Size{16, 39}, Rect{W: 1920, H: 1080}, 8, Size{1016, 739}, Size{796, 619}},
		{"fractional scale and decorations", 1.25, Size{780, 580}, Size{20, 48}, Rect{W: 1920, H: 1080}, 10, Size{995, 773}, Size{995, 773}},
		{"retina native pixels", 2, Size{780, 580}, Size{32, 78}, Rect{W: 3840, H: 2160}, 16, Size{1592, 1238}, Size{1592, 1238}},
		{"smaller display", 1, Size{1000, 700}, Size{16, 39}, Rect{W: 700, H: 550}, 8, Size{684, 534}, Size{684, 534}},
		{"high DPI small work area", 1.5, Size{780, 580}, Size{24, 58}, Rect{W: 1100, H: 850}, 12, Size{1076, 826}, Size{1076, 826}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, least := SettingsBounds(tc.content, tc.scale, tc.frame, tc.free, tc.gap)
			if got != tc.size || least != tc.least {
				t.Fatalf("size %v minimum %v, want %v and %v", got, least, tc.size, tc.least)
			}
		})
	}
}

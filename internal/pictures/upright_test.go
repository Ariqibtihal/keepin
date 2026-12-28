package pictures

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

// A photo shows with its red corner where it was when it was taken, however the
// camera was held.
func TestDecodeUpright(t *testing.T) {
	// The upright picture is 32 wide and 16 high, red at its top left.
	upright := image.NewRGBA(image.Rect(0, 0, 32, 16))
	for y := range 16 {
		for x := range 32 {
			c := color.RGBA{255, 255, 255, 255}
			if x < 16 && y < 8 {
				c = color.RGBA{255, 0, 0, 255}
			}
			upright.Set(x, y, c)
		}
	}
	undo := map[int]int{1: 1, 2: 2, 3: 3, 4: 4, 5: 5, 6: 8, 7: 7, 8: 6}
	for o, back := range undo {
		var b bytes.Buffer
		if err := jpeg.Encode(&b, turn(upright, back), &jpeg.Options{Quality: 95}); err != nil {
			t.Fatal(err)
		}
		exif := append([]byte("Exif\x00\x00MM\x00\x2A\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00"), byte(o), 0, 0, 0, 0, 0, 0)
		data := append([]byte{0xFF, 0xD8, 0xFF, 0xE1, 0, byte(len(exif) + 2)}, exif...)
		data = append(data, b.Bytes()[2:]...)
		img, err := DecodeUpright(data)
		if err != nil {
			t.Fatal(err)
		}
		if img.Bounds().Dx() != 32 || img.Bounds().Dy() != 16 {
			t.Fatalf("orientation %d: %v", o, img.Bounds())
		}
		at := func(x, y int) uint32 { p := img.Bounds().Min; _, g, _, _ := img.At(p.X+x, p.Y+y).RGBA(); return g >> 8 }
		if at(4, 3) > 60 || at(28, 3) < 200 || at(4, 13) < 200 {
			t.Errorf("orientation %d: the red corner is elsewhere", o)
		}
	}
	for _, bad := range [][]byte{nil, {0xFF, 0xD8, 0xFF, 0xE1, 0, 200, 'E'}, []byte("\xFF\xD8\xFF\xE1\x00\x14Exif\x00\x00II\x2A\x00\xFF\xFF\xFF\xFFxxxx")} {
		if orientation(bad) != 1 {
			t.Error("a broken head turns the picture")
		}
	}
}

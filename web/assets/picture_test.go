package assets

import (
	"bytes"
	"image/png"
	"testing"
)

func TestThePictureForLinksAC8(t *testing.T) {
	config, err := png.DecodeConfig(bytes.NewReader(read("img/satelle.png")))
	if err != nil || config.Width != 1200 || config.Height != 630 {
		t.Errorf("AC8: the picture for links is %dx%d: %v", config.Width, config.Height, err)
	}
}

package mediagen

import (
	"encoding/base64"
	"testing"
)

func TestReferenceImageWireFormats(t *testing.T) {
	for _, size := range []int{1, 2, 3, 4097} {
		raw := make([]byte, size)
		for i := range raw {
			raw[i] = byte(i)
		}
		img := localImageData{Raw: raw, MimeType: "image/webp"}
		want := base64.StdEncoding.EncodeToString(raw)
		if img.base64Text() != want || img.dataURI() != "data:image/webp;base64,"+want {
			t.Fatalf("encoding mismatch for %d bytes", size)
		}
	}
}

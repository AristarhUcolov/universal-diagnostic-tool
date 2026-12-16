package j2534

import (
	"bytes"
	"testing"
)

func TestKWPHeader(t *testing.T) {
	cases := []struct {
		header []byte
		n      int
		kwp    bool
		want   []byte
	}{
		{[]byte{0x81, 0x10, 0xF1}, 2, true, []byte{0x82, 0x10, 0xF1}},
		{[]byte{0xC1, 0x33, 0xF1}, 2, true, []byte{0xC2, 0x33, 0xF1}},
		{[]byte{0x81, 0x10, 0xF1}, 100, true, []byte{0x80, 0x10, 0xF1, 100}},
		// ISO 9141-2 headers are fixed.
		{[]byte{0x68, 0x6A, 0xF1}, 2, false, []byte{0x68, 0x6A, 0xF1}},
	}
	for _, c := range cases {
		got, err := kwpHeader(c.header, c.n, c.kwp)
		if err != nil || !bytes.Equal(got, c.want) {
			t.Errorf("kwpHeader(% X, %d) = % X, %v; want % X", c.header, c.n, got, err, c.want)
		}
	}
	if _, err := kwpHeader([]byte{0x81, 0x10, 0xF1}, 300, true); err == nil {
		t.Error("300 bytes accepted")
	}
}

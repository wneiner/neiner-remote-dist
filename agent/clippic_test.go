package main

import (
	"encoding/binary"
	"image"
	"image/color"
	"math/rand"
	"reflect"
	"testing"
)

func dib(hdr, w, h, bpp int, comp uint32, extra, rows []byte) []byte {
	b := make([]byte, hdr)
	le := binary.LittleEndian
	le.PutUint32(b, uint32(hdr))
	le.PutUint32(b[4:], uint32(int32(w)))
	le.PutUint32(b[8:], uint32(int32(h)))
	le.PutUint16(b[12:], 1)
	le.PutUint16(b[14:], uint16(bpp))
	le.PutUint32(b[16:], comp)
	return append(append(b, extra...), rows...)
}

func at(t *testing.T, b []byte, x, y int, want color.NRGBA) {
	t.Helper()
	i, err := decodeDIB(b)
	if err != nil {
		t.Fatal(err)
	}
	if got := i.NRGBAAt(x, y); got != want {
		t.Fatalf("pixel %d,%d is %v, want %v", x, y, got, want)
	}
}

func TestDIB(t *testing.T) {
	red, blue := color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 0, 255, 255}
	// 24 bit, one column of two rows, each row filled up to four bytes, the last row first
	two := []byte{255, 0, 0, 0, 0, 0, 255, 0}
	at(t, dib(40, 1, 2, 24, 0, nil, two), 0, 0, red)
	at(t, dib(40, 1, 2, 24, 0, nil, two), 0, 1, blue)
	at(t, dib(40, 1, -2, 24, 0, nil, two), 0, 0, blue) // top row first
	at(t, dib(40, 1, 1, 32, 0, nil, []byte{0, 0, 255, 0}), 0, 0, red)
	m := make([]byte, 12) // swapped masks behind a short header
	binary.LittleEndian.PutUint32(m, 0xff)
	binary.LittleEndian.PutUint32(m[4:], 0xff00)
	binary.LittleEndian.PutUint32(m[8:], 0xff0000)
	at(t, dib(40, 1, 1, 32, 3, m, []byte{255, 0, 0, 0}), 0, 0, red)
	at(t, dib(40, 1, 1, 16, 0, nil, []byte{0x00, 0x7c, 0, 0}), 0, 0, red)
	at(t, dib(40, 9, 1, 1, 0, []byte{0, 0, 255, 0, 255, 0, 0, 0}, []byte{0, 0x80, 0, 0}), 8, 0, blue)
	at(t, dib(40, 9, 1, 1, 0, []byte{0, 0, 255, 0, 255, 0, 0, 0}, []byte{0, 0x80, 0, 0}), 0, 0, red)
}

func TestDIBThereAndBack(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 37, 21))
	rand.Read(src.Pix)
	for i := 3; i < len(src.Pix); i += 4 {
		src.Pix[i] = 255
	}
	got, err := decodeDIB(encodeDIB(src))
	if err != nil || !reflect.DeepEqual(got.Pix, src.Pix) {
		t.Fatal("changed on the way", err)
	}
	clear := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	at(t, encodeDIB(clear), 0, 0, color.NRGBA{255, 255, 255, 255}) // see-through becomes white, not black
}

func TestDIBNonsense(t *testing.T) {
	for _, b := range [][]byte{nil, make([]byte, 39), make([]byte, 40), dib(40, 1<<20, 1<<20, 32, 0, nil, nil), dib(40, 100, 100, 32, 0, nil, []byte{1}), dib(40, -5, 5, 32, 0, nil, nil), dib(40, 5, 5, 8, 0, nil, []byte{1, 2}), dib(40, 5, 5, 32, 1, nil, make([]byte, 100)), dib(40, 2, 2, 7, 0, nil, make([]byte, 100))} {
		if i, err := decodeDIB(b); err == nil {
			t.Fatal("took", b[:min(40, len(b))], i.Rect)
		}
	}
	r := rand.New(rand.NewSource(1))
	for i := 0; i < 200000; i++ { // never a crash, whatever is in it
		b := dib(40, r.Intn(40)-5, r.Intn(40)-20, []int{1, 4, 8, 16, 24, 32, r.Intn(40)}[r.Intn(7)], uint32(r.Intn(7)), nil, make([]byte, r.Intn(6000)))
		if r.Intn(2) == 0 {
			b[32] = byte(r.Intn(256))
		}
		if r.Intn(9) == 0 {
			b[r.Intn(40)] = byte(r.Intn(256))
		}
		decodeDIB(b)
	}
}

func TestDropFiles(t *testing.T) {
	in := []string{`C:\Users\Mom K\Bilder\Straße 😀.jpg`, `D:\b.txt`}
	if out := parseDropFiles(dropFiles(in)); !reflect.DeepEqual(in, out) {
		t.Fatal(out)
	}
	for _, b := range [][]byte{nil, make([]byte, 20), dropFiles(in)[:31], append(make([]byte, 16), 1, 0, 0, 0, 9)} {
		parseDropFiles(b)
	}
}

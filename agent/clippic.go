package main

// Pictures and files the way the Windows clipboard keeps them. Nothing here needs Windows, so it can be tested anywhere.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"unicode/utf16"
)

const maxPicPixels = 64 << 20 // a wall of 4K screens

var errPic = errors.New("not a picture we can read")

// decodeDIB reads a clipboard bitmap (CF_DIB): a header, maybe masks or a palette, and rows that usually run bottom up.
func decodeDIB(b []byte) (*image.NRGBA, error) {
	if len(b) < 40 {
		return nil, errPic
	}
	le := binary.LittleEndian
	hdr, w, h := int(le.Uint32(b)), int(int32(le.Uint32(b[4:]))), int(int32(le.Uint32(b[8:])))
	bpp, comp, used := int(le.Uint16(b[14:])), le.Uint32(b[16:]), int(le.Uint32(b[32:]))
	up := h > 0 // bottom row first
	if !up {
		h = -h
	}
	if hdr < 40 || hdr > len(b) || w <= 0 || h <= 0 || w > 1<<16 || h > 1<<16 || w*h > maxPicPixels || used < 0 || used > 256 {
		return nil, errPic
	}
	off := hdr
	masks := [3]uint32{0xff0000, 0xff00, 0xff}
	if bpp == 16 {
		masks = [3]uint32{0x7c00, 0x3e0, 0x1f}
	}
	switch {
	case comp == 0:
	case (comp == 3 || comp == 6) && (bpp == 16 || bpp == 32):
		if hdr == 40 { // the masks follow the header, in the longer headers they are part of it
			off += 12
			if comp == 6 {
				off += 4
			}
		}
		if len(b) < 52 {
			return nil, errPic
		}
		masks = [3]uint32{le.Uint32(b[40:]), le.Uint32(b[44:]), le.Uint32(b[48:])}
	default:
		return nil, errPic
	}
	var pal []byte
	if bpp <= 8 {
		if bpp != 1 && bpp != 4 && bpp != 8 {
			return nil, errPic
		}
		if used == 0 {
			used = 1 << bpp
		}
	}
	if used > 0 {
		if off+used*4 > len(b) {
			return nil, errPic
		}
		pal = b[off : off+used*4]
		off += used * 4
	}
	stride := (w*bpp + 31) / 32 * 4
	if off+stride*h > len(b) || bpp < 16 && pal == nil || bpp > 8 && bpp != 16 && bpp != 24 && bpp != 32 {
		return nil, errPic
	}
	var shift, width [3]uint
	for i, m := range masks {
		if m == 0 {
			continue
		}
		for m&1 == 0 {
			m >>= 1
			shift[i]++
		}
		for m&1 == 1 {
			m >>= 1
			width[i]++
		}
	}
	pick := func(v uint32, i int) uint8 {
		if width[i] == 0 {
			return 0
		}
		top := uint32(1)<<width[i] - 1
		return uint8((v >> shift[i] & top) * 255 / top)
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	plain := masks == [3]uint32{0xff0000, 0xff00, 0xff}
	for y := 0; y < h; y++ {
		sy := y
		if up {
			sy = h - 1 - y
		}
		src, dst := b[off+sy*stride:off+(sy+1)*stride], img.Pix[y*img.Stride:]
		for x := 0; x < w; x++ {
			d := dst[x*4 : x*4+4 : x*4+4]
			d[3] = 255 // the fourth byte of a 32 bit pixel means nothing here, most programs leave it at zero
			switch {
			case bpp == 24:
				d[0], d[1], d[2] = src[x*3+2], src[x*3+1], src[x*3]
			case bpp == 32 && plain:
				d[0], d[1], d[2] = src[x*4+2], src[x*4+1], src[x*4]
			case bpp == 32:
				v := le.Uint32(src[x*4:])
				d[0], d[1], d[2] = pick(v, 0), pick(v, 1), pick(v, 2)
			case bpp == 16:
				v := uint32(le.Uint16(src[x*2:]))
				d[0], d[1], d[2] = pick(v, 0), pick(v, 1), pick(v, 2)
			default:
				i := int(src[x*bpp/8]>>(8-bpp-x*bpp%8)) & (1<<bpp - 1)
				if i*4+4 <= len(pal) {
					d[0], d[1], d[2] = pal[i*4+2], pal[i*4+1], pal[i*4]
				}
			}
		}
	}
	return img, nil
}

// encodeDIB makes a clipboard bitmap every program understands: 32 bits, bottom up, see-through parts on white.
func encodeDIB(img image.Image) []byte {
	r := img.Bounds()
	w, h := r.Dx(), r.Dy()
	b := make([]byte, 40+w*h*4)
	le := binary.LittleEndian
	le.PutUint32(b, 40)
	le.PutUint32(b[4:], uint32(w))
	le.PutUint32(b[8:], uint32(h))
	le.PutUint16(b[12:], 1)
	le.PutUint16(b[14:], 32)
	le.PutUint32(b[20:], uint32(w*h*4))
	fast, _ := img.(*image.NRGBA)
	for y := 0; y < h; y++ {
		row := b[40+(h-1-y)*w*4:]
		for x := 0; x < w; x++ {
			var c color.NRGBA
			if fast != nil {
				p := fast.Pix[y*fast.Stride+x*4:]
				c = color.NRGBA{p[0], p[1], p[2], p[3]}
			} else {
				c = color.NRGBAModel.Convert(img.At(r.Min.X+x, r.Min.Y+y)).(color.NRGBA)
			}
			on := func(v uint8) uint8 { return uint8((int(v)*int(c.A) + 255*(255-int(c.A)) + 127) / 255) }
			row[x*4], row[x*4+1], row[x*4+2], row[x*4+3] = on(c.B), on(c.G), on(c.R), 255
		}
	}
	return b
}

// pngInfo is the size of a PNG, without unpacking it.
func pngInfo(b []byte) (w, h int, ok bool) {
	c, err := png.DecodeConfig(bytes.NewReader(b))
	return c.Width, c.Height, err == nil && c.Width > 0 && c.Height > 0 && c.Width*c.Height <= maxPicPixels
}

// dropFiles is a list of files as Explorer puts it on the clipboard (CF_HDROP), parseDropFiles reads one.
func dropFiles(paths []string) []byte {
	b := make([]byte, 20)
	b[0], b[16] = 20, 1 // where the names start, and that they are UTF-16
	for _, p := range append(append([]string{}, paths...), "") {
		for _, u := range append(utf16.Encode([]rune(p)), 0) {
			b = append(b, byte(u), byte(u>>8))
		}
	}
	return b
}

func parseDropFiles(b []byte) (out []string) {
	if len(b) < 20 || b[16] == 0 {
		return nil
	}
	at := int(binary.LittleEndian.Uint32(b))
	var cur []uint16
	for ; at >= 20 && at+1 < len(b); at += 2 {
		u := binary.LittleEndian.Uint16(b[at:])
		if u != 0 {
			cur = append(cur, u)
			continue
		}
		if len(cur) == 0 {
			break
		}
		out, cur = append(out, string(utf16.Decode(cur))), nil
	}
	return out
}

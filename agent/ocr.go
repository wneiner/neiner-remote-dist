//go:build windows

package main

// Copy text out of the picture: error boxes, dialogs, anything that can't be selected. Reads the
// real pixels on the PC with the text recognition built into Windows, so nothing leaves the PC
// except the text.

import (
	"encoding/base64"
	"errors"
	"image"
	"image/png"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"

	"neinerremote/native"
)

const ocrScript = `$ErrorActionPreference='Stop';$ProgressPreference='SilentlyContinue'
[Console]::OutputEncoding=[Text.Encoding]::UTF8
Add-Type -AssemblyName System.Runtime.WindowsRuntime
$null=[Windows.Storage.StorageFile,Windows.Storage,ContentType=WindowsRuntime]
$null=[Windows.Media.Ocr.OcrEngine,Windows.Foundation,ContentType=WindowsRuntime]
$null=[Windows.Graphics.Imaging.BitmapDecoder,Windows.Graphics,ContentType=WindowsRuntime]
$null=[Windows.Graphics.Imaging.SoftwareBitmap,Windows.Graphics,ContentType=WindowsRuntime]
$as=([WindowsRuntimeSystemExtensions].GetMethods()|?{$_.Name -eq 'AsTask' -and $_.GetParameters().Count -eq 1 -and $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncOperation` + "`" + `1'})[0]
function W($op,$t){$k=$as.MakeGenericMethod($t).Invoke($null,@($op));$null=$k.Wait(-1);$k.Result}
$e=[Windows.Media.Ocr.OcrEngine]::TryCreateFromUserProfileLanguages()
if(!$e){$l=@([Windows.Media.Ocr.OcrEngine]::AvailableRecognizerLanguages);if(!$l.Count){'NO-OCR';exit};$e=[Windows.Media.Ocr.OcrEngine]::TryCreateFromLanguage($l[0])}
$f=W ([Windows.Storage.StorageFile]::GetFileFromPathAsync('@FILE@')) ([Windows.Storage.StorageFile])
$s=W ($f.OpenAsync([Windows.Storage.FileAccessMode]::Read)) ([Windows.Storage.Streams.IRandomAccessStream])
$d=W ([Windows.Graphics.Imaging.BitmapDecoder]::CreateAsync($s)) ([Windows.Graphics.Imaging.BitmapDecoder])
$b=W ($d.GetSoftwareBitmapAsync([Windows.Graphics.Imaging.BitmapPixelFormat]::Bgra8,[Windows.Graphics.Imaging.BitmapAlphaMode]::Premultiplied)) ([Windows.Graphics.Imaging.SoftwareBitmap])
$r=W ($e.RecognizeAsync($b)) ([Windows.Media.Ocr.OcrResult])
$r.Lines|%{$_.Text}
$s.Dispose()`

// readText reads the text in r (x0, y0, x1, y1; 0..65535 over the monitor).
func readText(m monRect, r [4]int) (string, error) {
	px := func(v, size int) int { return min(max(v, 0), 65535) * size / 65535 }
	x0, y0, x1, y1 := px(min(r[0], r[2]), m.W), px(min(r[1], r[3]), m.H), px(max(r[0], r[2]), m.W), px(max(r[1], r[3]), m.H)
	w, h := x1-x0, y1-y0
	if w < 8 || h < 8 {
		return "", errors.New("That area is too small to read.")
	}
	pix, err := native.GrabRect(m.X+x0, m.Y+y0, w, h)
	if err != nil {
		return "", err
	}
	src := &image.RGBA{Pix: pix, Stride: w * 4, Rect: image.Rect(0, 0, w, h)}
	// Screen text is small for the recognizer. Enlarging helps, up to its 2600 pixel limit,
	// and a margin helps with text right at the edge.
	k := 1
	for k < 3 && (k+1)*(max(w, h)+32) <= 2600 {
		k++
	}
	img := enlarge(src, k, 16)
	f, err := os.CreateTemp(dataDir, "read-*.png")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	err = (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(f, img)
	f.Close()
	if err != nil {
		return "", err
	}
	u := utf16.Encode([]rune(strings.Replace(ocrScript, "@FILE@", strings.ReplaceAll(f.Name(), "'", "''"), 1)))
	b := make([]byte, len(u)*2)
	for i, c := range u {
		b[i*2], b[i*2+1] = byte(c), byte(c>>8)
	}
	out, err := runCapture(30*time.Second, "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-OutputFormat", "Text", "-EncodedCommand", base64.StdEncoding.EncodeToString(b))
	if err != nil {
		return "", errors.New("Windows couldn't read that area. " + firstLine(out))
	}
	var lines []string
	for _, l := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		if !strings.HasPrefix(l, "#< CLIXML") && !strings.HasPrefix(l, "<Objs ") { // PowerShell's own chatter
			lines = append(lines, l)
		}
	}
	// The recognizer likes to turn the hyphen in names and dates into a long dash.
	out = longDash.ReplaceAllString(strings.TrimSpace(strings.Join(lines, "\n")), "$1-")
	if out == "NO-OCR" {
		return "", errors.New("Text reading isn't installed in Windows on that PC.")
	}
	return out, nil
}

var longDash = regexp.MustCompile(`([0-9A-Za-z])\x{2014}`)

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(s)
}

// enlarge scales src k times with smooth edges and adds a margin in its corner color.
func enlarge(src *image.RGBA, k, pad int) *image.RGBA {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	W, H := (w+2*pad)*k, (h+2*pad)*k
	dst := image.NewRGBA(image.Rect(0, 0, W, H))
	at := func(x, y int) []byte {
		if x < 0 || y < 0 || x >= w || y >= h {
			return src.Pix[:4]
		}
		i := y*src.Stride + x*4
		return src.Pix[i : i+4]
	}
	for y := 0; y < H; y++ {
		fy := (2*y+1-k)*128/k + 0 // 8.8 fixed point source position
		y0 := fy>>8 - pad
		ty := fy & 255
		for x := 0; x < W; x++ {
			fx := (2*x + 1 - k) * 128 / k
			x0 := fx>>8 - pad
			tx := fx & 255
			a, b, c, d := at(x0, y0), at(x0+1, y0), at(x0, y0+1), at(x0+1, y0+1)
			o := dst.Pix[y*dst.Stride+x*4:]
			for i := 0; i < 3; i++ {
				o[i] = byte(((int(a[i])*(256-tx)+int(b[i])*tx)*(256-ty) + (int(c[i])*(256-tx)+int(d[i])*tx)*ty) >> 16)
			}
			o[3] = 255
		}
	}
	return dst
}

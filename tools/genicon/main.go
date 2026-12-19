// genicon renders the Wurmloch logo as PNG and ICO files (run: go run ./tools/genicon).
package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
)

func lerp(a, b uint8, t float64) uint8 { return uint8(float64(a) + (float64(b)-float64(a))*t) }

// render draws the logo at size px using 4x4 supersampling.
func render(size int, gray bool) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	const ss = 4
	c1 := color.NRGBA{0x8b, 0x73, 0xff, 255}
	c2 := color.NRGBA{0x4a, 0x2f, 0xd6, 255}
	if gray {
		c1 = color.NRGBA{0x9a, 0x98, 0xa8, 255}
		c2 = color.NRGBA{0x5c, 0x5a, 0x6a, 255}
	}
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var r, g, b, a float64
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					// coordinates in 64-unit logo space
					u := (float64(x) + (float64(sx)+0.5)/ss) / float64(size) * 64
					v := (float64(y) + (float64(sy)+0.5)/ss) / float64(size) * 64
					if !inRoundRect(u, v, 64, 14) {
						continue
					}
					t := (u + v) / 128
					pr, pg, pb := float64(lerp(c1.R, c2.R, t)), float64(lerp(c1.G, c2.G, t)), float64(lerp(c1.B, c2.B, t))
					// white rings
					w := 0.0
					for _, ring := range []struct{ rx, ry, op float64 }{{22, 9, .35}, {15, 6, .6}, {8, 3.2, 1}} {
						if onEllipse(u, v, ring.rx, ring.ry, 1.6+float64(64/size)*0.3) {
							w = math.Max(w, ring.op)
						}
					}
					if (u-32)*(u-32)+(v-32)*(v-32) < 2.4*2.4 {
						w = 1
					}
					pr = pr*(1-w) + 255*w
					pg = pg*(1-w) + 255*w
					pb = pb*(1-w) + 255*w
					r += pr
					g += pg
					b += pb
					a++
				}
			}
			if a > 0 {
				n := float64(ss * ss)
				img.SetNRGBA(x, y, color.NRGBA{uint8(r / a), uint8(g / a), uint8(b / a), uint8(255 * a / n)})
			}
		}
	}
	return img
}

func inRoundRect(u, v, s, rad float64) bool {
	cx := math.Max(rad, math.Min(s-rad, u))
	cy := math.Max(rad, math.Min(s-rad, v))
	return (u-cx)*(u-cx)+(v-cy)*(v-cy) <= rad*rad
}

func onEllipse(u, v, rx, ry, half float64) bool {
	dx, dy := u-32, v-32
	// approximate distance to ellipse outline
	k := math.Sqrt(dx*dx/(rx*rx) + dy*dy/(ry*ry))
	if k == 0 {
		return false
	}
	grad := math.Sqrt(dx*dx/(rx*rx*rx*rx)+dy*dy/(ry*ry*ry*ry)) / k
	d := math.Abs(k-1) / grad
	return d <= half
}

func pngBytes(img image.Image) []byte {
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

func ico(sizes []int, gray bool) []byte {
	var imgs [][]byte
	for _, s := range sizes {
		imgs = append(imgs, pngBytes(render(s, gray)))
	}
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, []uint16{0, 1, uint16(len(sizes))})
	off := 6 + 16*len(sizes)
	for i, s := range sizes {
		w := uint8(s)
		if s >= 256 {
			w = 0
		}
		b.Write([]byte{w, w, 0, 0})
		_ = binary.Write(&b, binary.LittleEndian, []uint16{1, 32})
		_ = binary.Write(&b, binary.LittleEndian, []uint32{uint32(len(imgs[i])), uint32(off)})
		off += len(imgs[i])
	}
	for _, d := range imgs {
		b.Write(d)
	}
	return b.Bytes()
}

func write(path string, data []byte) {
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		panic(err)
	}
}

func main() {
	write("internal/tray/icon.png", pngBytes(render(64, false)))
	write("internal/tray/icon_off.png", pngBytes(render(64, true)))
	write("internal/tray/icon.ico", ico([]int{16, 24, 32, 48}, false))
	write("internal/tray/icon_off.ico", ico([]int{16, 24, 32, 48}, true))
	write("packaging/icons/wurmloch.ico", ico([]int{16, 24, 32, 48, 64, 128, 256}, false))
	write("packaging/icons/wurmloch-256.png", pngBytes(render(256, false)))
	write("packaging/icons/wurmloch-512.png", pngBytes(render(512, false)))
}

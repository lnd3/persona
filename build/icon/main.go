// Command icon draws persona's icon, a white head-and-shoulders figure
// on a rounded indigo square, and writes every copy of it the repo
// keeps (modelled on notevault's build/icon):
//
//   - internal/tray/icon.png and icon.ico, and internal/webui/static/icon.png
//     (64 px): the tray icon and the page's favicon;
//   - build/icon.png (256 px): the launcher icon hearth installs on
//     Linux and macOS (release.json desktop.icon, at the top of those
//     archives);
//   - cmd/persona/rsrc_windows_{386,amd64,arm64}.syso: a Windows
//     resource object Go links into persona.exe, holding the icon from
//     16 to 256 px and the program's name. Windows Explorer, the Start
//     menu shortcut hearth makes (IconLocation exe,0), the taskbar and
//     the Add/Remove programs entry all take the icon from there.
//
// Run it from the repository root after changing the drawing:
//
//	(cd build/icon && go run .)
//
// It lives in its own module so that its one dependency, tc-hib/winres
// for the resource object format, stays out of persona itself. The
// output is the same every run, so the committed files only change when
// the drawing does.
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

	"github.com/tc-hib/winres"
	"github.com/tc-hib/winres/version"
)

// The drawing is laid out on a 64-unit square and scaled to each size.
const unit = 64

// Windows picks the closest size for each place it shows an icon; these
// cover 100% to 200% display scaling.
var exeSizes = []int{16, 20, 24, 32, 40, 48, 64, 256}

func main() {
	root := filepath.Join("..", "..")
	png64 := encode(draw(64))
	must(os.WriteFile(filepath.Join(root, "internal", "tray", "icon.png"), png64, 0o644))
	must(os.WriteFile(filepath.Join(root, "internal", "tray", "icon.ico"), ico(png64, 64), 0o644))
	must(os.WriteFile(filepath.Join(root, "internal", "webui", "static", "icon.png"), png64, 0o644))
	must(os.WriteFile(filepath.Join(root, "build", "icon.png"), encode(draw(256)), 0o644))

	var imgs []image.Image
	for _, s := range exeSizes {
		imgs = append(imgs, draw(s))
	}
	icon, err := winres.NewIconFromImages(imgs)
	must(err)
	var rs winres.ResourceSet
	must(rs.SetIcon(winres.ID(1), icon))
	var vi version.Info
	for _, kv := range [][2]string{
		{version.ProductName, "persona"},
		{version.FileDescription, "persona"},
		{version.CompanyName, "cinderapps"},
		{version.OriginalFilename, "persona.exe"},
	} {
		must(vi.Set(0x0409, kv[0], kv[1]))
	}
	rs.SetVersionInfo(vi)
	for _, arch := range []winres.Arch{winres.ArchI386, winres.ArchAMD64, winres.ArchARM64} {
		var b bytes.Buffer
		must(rs.WriteObject(&b, arch))
		name := "rsrc_windows_" + string(arch) + ".syso"
		must(os.WriteFile(filepath.Join(root, "cmd", "persona", name), b.Bytes(), 0o644))
	}
}

// draw renders the icon at size×size pixels.
func draw(size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	bg := color.NRGBA{0x3b, 0x2f, 0x80, 0xff}
	fg := color.NRGBA{0xff, 0xff, 0xff, 0xff}
	scale := float64(unit) / float64(size)
	const ss = 4 // supersampling per axis, for smooth edges
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var inBg, inFg int
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					px := (float64(x) + (float64(sx)+0.5)/ss) * scale
					py := (float64(y) + (float64(sy)+0.5)/ss) * scale
					if roundedSquare(px, py, 2, 62, 14) {
						inBg++
						if figure(px, py) {
							inFg++
						}
					}
				}
			}
			if inBg == 0 {
				continue
			}
			f := float64(inFg) / float64(inBg)
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8(float64(bg.R)*(1-f) + float64(fg.R)*f),
				G: uint8(float64(bg.G)*(1-f) + float64(fg.G)*f),
				B: uint8(float64(bg.B)*(1-f) + float64(fg.B)*f),
				A: uint8(255 * inBg / (ss * ss)),
			})
		}
	}
	return img
}

func roundedSquare(x, y, lo, hi, r float64) bool {
	cx := math.Max(lo+r, math.Min(x, hi-r))
	cy := math.Max(lo+r, math.Min(y, hi-r))
	return x >= lo && x <= hi && y >= lo && y <= hi && math.Hypot(x-cx, y-cy) <= r
}

// figure: a round head over the top of a pair of shoulders, cut off by
// the square's lower edge band.
func figure(x, y float64) bool {
	if math.Hypot(x-32, y-23) <= 9.5 {
		return true
	}
	// Shoulders: the top half of an ellipse, with a gap under the head.
	if y >= 37 && y <= 52 {
		dx, dy := (x-32)/19, (y-53)/16
		return dx*dx+dy*dy <= 1
	}
	return false
}

func encode(img image.Image) []byte {
	var buf bytes.Buffer
	must(png.Encode(&buf, img))
	return buf.Bytes()
}

// ico wraps one PNG image in an ICO container, as Windows Vista and
// later accept.
func ico(p []byte, size int) []byte {
	var b bytes.Buffer
	w := func(v any) { binary.Write(&b, binary.LittleEndian, v) }
	w(uint16(0))      // reserved
	w(uint16(1))      // type: icon
	w(uint16(1))      // one image
	w(uint8(size))    // width
	w(uint8(size))    // height
	w(uint8(0))       // no palette
	w(uint8(0))       // reserved
	w(uint16(1))      // planes
	w(uint16(32))     // bits per pixel
	w(uint32(len(p))) // size of the image data
	w(uint32(6 + 16)) // offset of the image data
	b.Write(p)
	return b.Bytes()
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

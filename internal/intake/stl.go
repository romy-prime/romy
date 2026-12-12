package intake

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"sort"
	"strconv"
	"strings"
)

type vec3 struct {
	x, y, z float64
}

func (a vec3) sub(b vec3) vec3 { return vec3{a.x - b.x, a.y - b.y, a.z - b.z} }
func (a vec3) cross(b vec3) vec3 {
	return vec3{
		a.y*b.z - a.z*b.y,
		a.z*b.x - a.x*b.z,
		a.x*b.y - a.y*b.x,
	}
}
func (a vec3) dot(b vec3) float64 { return a.x*b.x + a.y*b.y + a.z*b.z }
func (a vec3) norm() vec3 {
	l := math.Sqrt(a.x*a.x + a.y*a.y + a.z*a.z)
	if l < 1e-12 {
		return vec3{0, 0, 1}
	}
	return vec3{a.x / l, a.y / l, a.z / l}
}

type stlTriangle struct {
	v0, v1, v2 vec3
	normal     vec3
}

// STLAnalysis holds geometric facts and a rendered 3D isometric preview PNG
// extracted purely in Go from a Binary or ASCII .stl mesh.
type STLAnalysis struct {
	Format        string  `json:"format"` // binary, ascii
	Header        string  `json:"header,omitempty"`
	TriangleCount int     `json:"triangle_count"`
	SizeX         float64 `json:"size_x"`
	SizeY         float64 `json:"size_y"`
	SizeZ         float64 `json:"size_z"`
	SurfaceArea   float64 `json:"surface_area"`
	Volume        float64 `json:"volume"`
	PreviewPNG    []byte  `json:"-"`
}

// ParseAndRenderSTL parses either a Binary or ASCII STL file, computes exact
// dimensions, triangle count, surface area, and volume, and renders a 512x512
// shaded 3D isometric PNG preview suitable for both Romy-Face and a Vision LLM.
func ParseAndRenderSTL(raw []byte) (STLAnalysis, error) {
	if len(raw) < 15 {
		return STLAnalysis{}, errors.New("STL file is too small or empty")
	}

	var tris []stlTriangle
	var format, header string
	var err error

	if isBinarySTL(raw) {
		format = "binary"
		header = cleanSTLHeader(raw[:80])
		tris, err = parseBinarySTL(raw)
	} else {
		format = "ascii"
		tris, header, err = parseASCIISTL(raw)
	}
	if err != nil {
		return STLAnalysis{}, err
	}
	if len(tris) == 0 {
		return STLAnalysis{}, errors.New("STL file contains no valid triangles")
	}

	minV := vec3{math.Inf(1), math.Inf(1), math.Inf(1)}
	maxV := vec3{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	var area, signedVol float64

	for i := range tris {
		t := &tris[i]
		for _, v := range []vec3{t.v0, t.v1, t.v2} {
			if v.x < minV.x {
				minV.x = v.x
			}
			if v.y < minV.y {
				minV.y = v.y
			}
			if v.z < minV.z {
				minV.z = v.z
			}
			if v.x > maxV.x {
				maxV.x = v.x
			}
			if v.y > maxV.y {
				maxV.y = v.y
			}
			if v.z > maxV.z {
				maxV.z = v.z
			}
		}
		e1 := t.v1.sub(t.v0)
		e2 := t.v2.sub(t.v0)
		cr := e1.cross(e2)
		l := math.Sqrt(cr.x*cr.x + cr.y*cr.y + cr.z*cr.z)
		area += 0.5 * l
		if l > 1e-12 {
			t.normal = vec3{cr.x / l, cr.y / l, cr.z / l}
		}
		signedVol += t.v0.dot(t.v1.cross(t.v2)) / 6.0
	}

	preview, err := renderSTLPreviewPNG(tris, minV, maxV, 512, 512)
	if err != nil {
		return STLAnalysis{}, err
	}

	return STLAnalysis{
		Format:        format,
		Header:        header,
		TriangleCount: len(tris),
		SizeX:         maxV.x - minV.x,
		SizeY:         maxV.y - minV.y,
		SizeZ:         maxV.z - minV.z,
		SurfaceArea:   area,
		Volume:        math.Abs(signedVol),
		PreviewPNG:    preview,
	}, nil
}

// MarkdownSummary returns clean searchable Markdown for romy-know indexing.
func (a STLAnalysis) MarkdownSummary(filename string) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("# 3D Mesh Asset: %s\n\n", filename))
	b.WriteString("## Geometry Summary\n")
	b.WriteString(fmt.Sprintf("- **Format:** STL (%s)\n", a.Format))
	if a.Header != "" {
		b.WriteString(fmt.Sprintf("- **Header / Solid Name:** %s\n", a.Header))
	}
	b.WriteString(fmt.Sprintf("- **Triangles:** %d\n", a.TriangleCount))
	b.WriteString(fmt.Sprintf("- **Bounding Box (X × Y × Z):** %.2f × %.2f × %.2f units (typically mm)\n", a.SizeX, a.SizeY, a.SizeZ))
	b.WriteString(fmt.Sprintf("- **Surface Area:** %.2f sq units\n", a.SurfaceArea))
	b.WriteString(fmt.Sprintf("- **Estimated Volume:** %.2f cubic units (%.2f cm³ if mm)\n", a.Volume, a.Volume/1000.0))
	return b.String()
}

func isBinarySTL(raw []byte) bool {
	if len(raw) < 84 {
		return false
	}
	count := binary.LittleEndian.Uint32(raw[80:84])
	expected := uint64(84) + uint64(count)*50
	if uint64(len(raw)) == expected {
		return true
	}
	// If it doesn't start with "solid", treat as binary even if trailing padding exists.
	head := strings.TrimSpace(string(raw[:min(len(raw), 64)]))
	return !strings.HasPrefix(strings.ToLower(head), "solid")
}

func cleanSTLHeader(hdr []byte) string {
	var b strings.Builder
	for _, ch := range hdr {
		if ch >= 32 && ch <= 126 {
			b.WriteByte(ch)
		}
	}
	return strings.TrimSpace(b.String())
}

func parseBinarySTL(raw []byte) ([]stlTriangle, error) {
	if len(raw) < 84 {
		return nil, errors.New("truncated binary STL header")
	}
	count := int(binary.LittleEndian.Uint32(raw[80:84]))
	if count <= 0 || count > 2000000 {
		return nil, fmt.Errorf("invalid binary STL triangle count %d", count)
	}
	need := 84 + count*50
	if len(raw) < need {
		return nil, fmt.Errorf("truncated binary STL: have %d bytes, need %d", len(raw), need)
	}
	tris := make([]stlTriangle, 0, count)
	off := 84
	readF32 := func(pos int) float64 {
		return float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[pos : pos+4])))
	}
	for i := 0; i < count; i++ {
		n := vec3{readF32(off), readF32(off + 4), readF32(off + 8)}
		v0 := vec3{readF32(off + 12), readF32(off + 16), readF32(off + 20)}
		v1 := vec3{readF32(off + 24), readF32(off + 28), readF32(off + 32)}
		v2 := vec3{readF32(off + 36), readF32(off + 40), readF32(off + 44)}
		tris = append(tris, stlTriangle{v0: v0, v1: v1, v2: v2, normal: n})
		off += 50
	}
	return tris, nil
}

func parseASCIISTL(raw []byte) ([]stlTriangle, string, error) {
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	var tris []stlTriangle
	var verts [3]vec3
	vIdx := 0
	solidName := ""
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		lower := strings.ToLower(line)
		if strings.HasPrefix(lower, "solid ") && solidName == "" {
			solidName = strings.TrimSpace(line[6:])
			continue
		}
		if strings.HasPrefix(lower, "vertex ") {
			fields := strings.Fields(line)
			if len(fields) >= 4 {
				x, err1 := strconv.ParseFloat(fields[1], 64)
				y, err2 := strconv.ParseFloat(fields[2], 64)
				z, err3 := strconv.ParseFloat(fields[3], 64)
				if err1 == nil && err2 == nil && err3 == nil {
					verts[vIdx] = vec3{x, y, z}
					vIdx++
					if vIdx == 3 {
						tris = append(tris, stlTriangle{v0: verts[0], v1: verts[1], v2: verts[2]})
						vIdx = 0
					}
				}
			}
		}
	}
	return tris, solidName, scanner.Err()
}

// renderSTLPreviewPNG renders a clean isometric shaded 3D preview of the mesh
// using pure Go stdlib (decimating gracefully if a mesh has > 60k triangles).
func renderSTLPreviewPNG(tris []stlTriangle, minV, maxV vec3, width, height int) ([]byte, error) {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	bg := color.RGBA{R: 13, G: 20, B: 38, A: 255}
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.SetRGBA(x, y, bg)
		}
	}

	center := vec3{
		(minV.x + maxV.x) * 0.5,
		(minV.y + maxV.y) * 0.5,
		(minV.z + maxV.z) * 0.5,
	}
	dx, dy, dz := maxV.x-minV.x, maxV.y-minV.y, maxV.z-minV.z
	span := math.Sqrt(dx*dx + dy*dy + dz*dz)
	if span < 1e-9 {
		span = 1
	}

	// Standard 3/4 isometric camera basis (yaw 40°, pitch 30°).
	yaw := 40.0 * math.Pi / 180.0
	pitch := 30.0 * math.Pi / 180.0
	cy, sy := math.Cos(yaw), math.Sin(yaw)
	cp, sp := math.Cos(pitch), math.Sin(pitch)

	project := func(p vec3) (sx, syOut, depth float64) {
		p = p.sub(center)
		// Rotate around Z (yaw), then tilt by pitch so Z is up.
		rx := p.x*cy - p.y*sy
		ry := p.x*sy + p.y*cy
		rz := p.z
		py := ry*cp - rz*sp
		pz := ry*sp + rz*cp
		scale := float64(min(width, height)) * 0.78 / span
		sx = float64(width)*0.5 + rx*scale
		syOut = float64(height)*0.5 - pz*scale
		depth = py
		return sx, syOut, depth
	}

	lightDir := vec3{0.45, -0.55, 0.70}.norm()
	step := 1
	if len(tris) > 60000 {
		step = len(tris) / 60000
	}

	type projTri struct {
		x0, y0, x1, y1, x2, y2 float64
		depth                  float64
		col                    color.RGBA
	}
	projected := make([]projTri, 0, len(tris)/step+1)
	for i := 0; i < len(tris); i += step {
		t := tris[i]
		x0, y0, d0 := project(t.v0)
		x1, y1, d1 := project(t.v1)
		x2, y2, d2 := project(t.v2)
		shade := math.Abs(t.normal.dot(lightDir))*0.72 + 0.24
		if shade > 1 {
			shade = 1
		}
		// Clean cyan-steel 3D CAD shading.
		col := color.RGBA{
			R: uint8(math.Min(255, 70+shade*120)),
			G: uint8(math.Min(255, 130+shade*110)),
			B: uint8(math.Min(255, 175+shade*80)),
			A: 255,
		}
		projected = append(projected, projTri{
			x0: x0, y0: y0, x1: x1, y1: y1, x2: x2, y2: y2,
			depth: (d0 + d1 + d2) / 3.0,
			col:   col,
		})
	}

	// Painter's algorithm (back-to-front).
	sort.Slice(projected, func(i, j int) bool {
		return projected[i].depth > projected[j].depth
	})

	for _, pt := range projected {
		fillTriangle(img, pt.x0, pt.y0, pt.x1, pt.y1, pt.x2, pt.y2, pt.col)
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func fillTriangle(img *image.RGBA, x0, y0, x1, y1, x2, y2 float64, c color.RGBA) {
	b := img.Bounds()
	minX := max(b.Min.X, int(math.Floor(math.Min(x0, math.Min(x1, x2)))))
	maxX := min(b.Max.X-1, int(math.Ceil(math.Max(x0, math.Max(x1, x2)))))
	minY := max(b.Min.Y, int(math.Floor(math.Min(y0, math.Min(y1, y2)))))
	maxY := min(b.Max.Y-1, int(math.Ceil(math.Max(y0, math.Max(y1, y2)))))

	area := (x1-x0)*(y2-y0) - (y1-y0)*(x2-x0)
	if math.Abs(area) < 1e-4 {
		return
	}
	invArea := 1.0 / area
	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5
			w0 := ((x1-px)*(y2-py) - (y1-py)*(x2-px)) * invArea
			w1 := ((x2-px)*(y0-py) - (y2-py)*(x0-px)) * invArea
			w2 := 1.0 - w0 - w1
			if w0 >= -1e-4 && w1 >= -1e-4 && w2 >= -1e-4 {
				img.SetRGBA(x, y, c)
			}
		}
	}
}

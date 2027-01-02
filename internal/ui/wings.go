package ui

import (
	"bytes"
	_ "embed"
	"image/jpeg"
	"math"
	"os"
	"runtime"
	"sync"

	"github.com/charmbracelet/colorprofile"
)

// The butterfly of the intro is the project's emblem itself, drawn with coloured
// characters. A cell of the terminal is cut into 2 x 4 points; the block character
// and the two colours that come closest to those points are taken, so a cell shows
// far more than one dot. The wings are not a flat picture that is squeezed: they are
// two bending sheets in space, seen from a side, with a light over them.

//go:embed emblem.jpg
var emblemJPG []byte

// Places in the emblem, in half-widths of the picture from its middle: x to the
// right, y down from the top edge.
const (
	emTall   = 740.0 / 480 // height of the picture
	emBody   = 0.66        // the head begins here
	emMiddle = 0.79        // where the wings join the body
	cellTall = 2.1         // a character is this much taller than wide
	eye      = 3.6         // from where it is seen: what is nearer is larger
)

// picture holds colours from 0 to 1, three floats to a point.
type picture struct {
	w, h int
	p    []float32
}

func (i *picture) at(x, y int) []float32 {
	if x < 0 || y < 0 || x >= i.w || y >= i.h {
		return nothing
	}
	o := (y*i.w + x) * 3
	return i.p[o : o+3]
}

var nothing = make([]float32, 3)

// soft reads between the points.
func (i *picture) soft(x, y float64) (c [3]float64) {
	x0, y0 := math.Floor(x), math.Floor(y)
	fx, fy := x-x0, y-y0
	a, b := i.at(int(x0), int(y0)), i.at(int(x0)+1, int(y0))
	d, e := i.at(int(x0), int(y0)+1), i.at(int(x0)+1, int(y0)+1)
	for k := range c {
		c[k] = (float64(a[k])*(1-fx)+float64(b[k])*fx)*(1-fy) + (float64(d[k])*(1-fx)+float64(e[k])*fx)*fy
	}
	return c
}

var emblem = sync.OnceValue(func() *picture {
	im, err := jpeg.Decode(bytes.NewReader(emblemJPG))
	if err != nil {
		return &picture{}
	}
	b := im.Bounds()
	out := &picture{w: b.Dx(), h: b.Dy(), p: make([]float32, b.Dx()*b.Dy()*3)}
	for y := range out.h {
		for x := range out.w {
			r, g, bl, _ := im.At(b.Min.X+x, b.Min.Y+y).RGBA()
			for k, v := range [3]uint32{r, g, bl} { // the cut-out left a trace of light around the wings: below 3 % is black
				out.p[(y*out.w+x)*3+k] = float32(max(0, float64(v)/65535-0.03) / 0.97)
			}
		}
	}
	return out
})

// glass is the emblem made ready for one window size.
type glass struct {
	w, h        int // in points: 2 to a column, 4 to a row
	wings, body *picture
}

var (
	glassMu   sync.Mutex
	glassLast *glass
)

func glassFor(cols, rows int) *glass {
	glassMu.Lock()
	defer glassMu.Unlock()
	if glassLast == nil || glassLast.w != cols*2 || glassLast.h != rows*4 {
		glassLast = newGlass(cols*2, rows*4)
	}
	return glassLast
}

func newGlass(w, h int) *glass {
	src := emblem()
	small := &picture{w: w, h: h, p: make([]float32, w*h*3)}
	if src.w == 0 {
		return &glass{w, h, small, small}
	}
	// every point is the mean of its piece of the emblem
	for y := range h {
		y0, y1 := y*src.h/h, max((y+1)*src.h/h, y*src.h/h+1)
		for x := range w {
			x0, x1 := x*src.w/w, max((x+1)*src.w/w, x*src.w/w+1)
			var s [3]float32
			for j := y0; j < y1; j++ {
				for i := x0; i < x1; i++ {
					for k, v := range src.at(i, j) {
						s[k] += v
					}
				}
			}
			for k := range s {
				small.p[(y*w+x)*3+k] = s[k] / float32((y1-y0)*(x1-x0))
			}
		}
	}
	// small pictures lose the veins first: bring back what differs from the surroundings, and let the light spill a little
	near, far := blur(small, max(1, w/70)), blur(small, max(2, w/22))
	g := &glass{w: w, h: h, wings: &picture{w: w, h: h, p: make([]float32, w*h*3)}, body: &picture{w: w, h: h, p: make([]float32, w*h*3)}}
	for y := range h {
		for x := range w {
			o := (y*w + x) * 3
			to := g.wings
			if isBody(math.Abs((float64(x)+0.5)/float64(w)*2-1), (float64(y)+0.5)/float64(h)*emTall) {
				to = g.body
			}
			grey := (float64(small.p[o]) + float64(small.p[o+1]) + float64(small.p[o+2])) / 3
			for k := range 3 {
				v := float64(small.p[o+k])
				v = math.Max(0, grey+1.25*(v-grey)) // the rainbow in the glass, easier to see in so few points
				v += 1.7 * (v - float64(near.p[o+k]))
				to.p[o+k] = float32(math.Pow(clamp01(v), 1.12)*1.2 + 0.12*float64(far.p[o+k]))
			}
		}
	}
	return g
}

// isBody: the body and the antennae, which do not turn with the wings.
func isBody(ax, y float64) bool {
	if y < emBody {
		return ax < 0.05+(emBody-y)*0.74
	}
	return ax < 0.045 && y < 1.07
}

// blur is the mean of r points on every side, across and then down.
func blur(in *picture, r int) *picture {
	pass := func(in *picture, n, step, lines, next int) *picture {
		out := &picture{w: in.w, h: in.h, p: make([]float32, len(in.p))}
		for l := range lines {
			for k := range 3 {
				at, sum := l*next*3+k, float32(0)
				for i := -r; i < n; i++ { // i is the middle; the sum slides along
					if i+r < n {
						sum += in.p[at+(i+r)*step*3]
					}
					if i-r-1 >= 0 {
						sum -= in.p[at+(i-r-1)*step*3]
					}
					if i >= 0 {
						out.p[at+i*step*3] = sum / float32(2*r+1)
					}
				}
			}
		}
		return out
	}
	return pass(pass(in, in.w, 1, in.h, in.w), in.h, in.w, in.w, 1)
}

// pose is the butterfly at one moment.
type pose struct {
	beat    float64 // where in the beat the wings are, in radians
	force   float64 // 0..1: how wide they beat; 0 is the flat emblem
	tilt    float64 // how far its back leans away from the eye, in radians
	heading float64 // where the head points: 0 is up
	x, y    float64 // where it flies, in half-widths from its place
	size    float64

	grown float64 // 0..1: how far from the body the glass has come; before that it is made of code
	light float64 // how far from the body the wave of colour has come, in half-widths; below -0.5 there is none
	code  float64 // how far from the body the code shows through; 2.5 is all of it
	t     float64 // seconds, for the play of colours
}

type vec struct{ x, y, z float64 }

func (a vec) sub(b vec) vec     { return vec{a.x - b.x, a.y - b.y, a.z - b.z} }
func (a vec) dot(b vec) float64 { return a.x*b.x + a.y*b.y + a.z*b.z }
func (a vec) cross(b vec) vec {
	return vec{a.y*b.z - a.z*b.y, a.z*b.x - a.x*b.z, a.x*b.y - a.y*b.x}
}
func (a vec) unit() vec {
	l := math.Sqrt(a.dot(a)) + 1e-9
	return vec{a.x / l, a.y / l, a.z / l}
}

var (
	lamp  = vec{-0.45, -0.6, 0.85}.unit() // above, to the left, in front
	shine = vec{lamp.x, lamp.y, lamp.z + 1}.unit()
)

// look turns a point of the butterfly to the eye. Its own axes: x to the right
// wing, y to the tail, z up from its back.
func (p pose) look(v vec) vec {
	sh, ch := math.Sincos(p.heading)
	st, ct := math.Sincos(p.tilt)
	v.x, v.y = v.x*ch-v.y*sh, v.x*sh+v.y*ch
	return vec{v.x*p.size + p.x, (v.y*ct-v.z*st)*p.size + p.y, (v.z*ct + v.y*st) * p.size}
}

// corner is one knot of a sheet: its place in space and in the emblem.
type corner struct {
	v    vec
	u, w float64 // in the emblem: half-widths from the middle and from the top
}

const (
	knotsAcross = 20
	knotsDown   = 22
)

// wing bends one wing. The beat begins at the body and runs to the tip, and the
// hind wing follows the front one: this lag is what makes a wing look soft.
func (p pose) wing(side float64) [][]corner {
	out := make([][]corner, knotsDown+1)
	const root = 0.02
	ds := (1.0 - root) / knotsAcross
	for j := range out {
		w := emTall * float64(j) / knotsDown
		at := vec{x: root}
		out[j] = make([]corner, knotsAcross+1)
		for i := range out[j] {
			s := root + ds*float64(i)
			out[j][i] = corner{p.look(vec{side * at.x, w - emMiddle, at.z}), side * s, w}
			phase := p.beat - 1.15*s - 0.5*(w-emMiddle)
			lift := p.force * (0.22 + 0.98*math.Sin(phase+0.25*math.Sin(phase)))
			at.x += math.Cos(lift) * ds
			at.z += math.Sin(lift) * ds
		}
	}
	return out
}

// trunk is the body with the antennae, which rise a little ahead of the head.
func (p pose) trunk() [][]corner {
	const half = 0.5
	out := make([][]corner, 17)
	for j := range out {
		w := 1.12 * float64(j) / 16
		z := 0.03*p.force + math.Max(0, emBody-w)*0.55*p.force
		for _, x := range []float64{-half, 0, half} {
			out[j] = append(out[j], corner{p.look(vec{x * (1 + 0.5*p.force), w - emMiddle, z}), x, w})
		}
	}
	return out
}

// scene is what the eye sees: colour, and how far from the body of the butterfly that point is.
type scene struct {
	w, h   int
	fine   int     // points in one of the eight of a character, across and down
	sx, sy float64 // points in one half-width
	cx, cy float64 // the middle of the butterfly
	c      []float32
}

// sheet draws a net of corners over what is already there. The glass lets the wing behind shine through.
func (s *scene) sheet(net [][]corner, tex *picture, p pose, wing bool) {
	for j := 1; j < len(net); j++ {
		for i := 1; i < len(net[j]); i++ {
			a, b, c, d := net[j-1][i-1], net[j-1][i], net[j][i-1], net[j][i]
			light := 1.0
			glint, turned := 0.0, 0.0
			if wing {
				n := b.v.sub(c.v).cross(d.v.sub(a.v)).unit()
				light = min(1.15, 0.34+0.66*math.Abs(n.dot(lamp))/lamp.z)
				glint = math.Pow(math.Abs(n.dot(shine)), 26) * p.force
				turned = 1 - math.Abs(n.z)
			}
			s.triangle(a, b, c, tex, p, wing, light, glint, turned)
			s.triangle(b, d, c, tex, p, wing, light, glint, turned)
		}
	}
}

func (s *scene) triangle(a, b, c corner, tex *picture, p pose, wing bool, light, glint, turned float64) {
	place := func(k corner) (float64, float64) {
		near := eye / (eye - k.v.z)
		return s.cx + k.v.x*near*s.sx, s.cy + k.v.y*near*s.sy
	}
	ax, ay := place(a)
	bx, by := place(b)
	cx, cy := place(c)
	area := (bx-ax)*(cy-ay) - (by-ay)*(cx-ax)
	if math.Abs(area) < 1e-6 {
		return
	}
	x0, x1 := max(0, int(math.Ceil(min(ax, bx, cx)-0.5))), min(s.w-1, int(math.Floor(max(ax, bx, cx)-0.5)))
	y0, y1 := max(0, int(math.Ceil(min(ay, by, cy)-0.5))), min(s.h-1, int(math.Floor(max(ay, by, cy)-0.5)))
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			px, py := float64(x)+0.5, float64(y)+0.5
			kb := ((px-ax)*(cy-ay) - (py-ay)*(cx-ax)) / area
			kc := ((bx-ax)*(py-ay) - (by-ay)*(px-ax)) / area
			ka := 1 - kb - kc
			if ka < 0 || kb < 0 || kc < 0 {
				continue
			}
			u, w := ka*a.u+kb*b.u+kc*c.u, ka*a.w+kb*b.w+kc*c.w
			v := tex.soft((1+u)/2*float64(tex.w)-0.5, w/emTall*float64(tex.h)-0.5)
			lum := (v[0] + v[1] + v[2]) / 3
			if lum < 0.004 {
				continue
			}
			if wing {
				// glass plays: cold at the body, warmer at the tips, and the colours walk as it turns
				k := clamp01(0.1 + 0.7*math.Abs(u) + 0.22*math.Sin(p.t*2.2+math.Abs(u)*5-w*4) + 0.5*turned)
				tint := mix(rgb{0.72, 1.1, 1.18}, rgb{1.16, 0.74, 1.2}, k)
				// a wave of colour is born in the body and runs along the veins to the edges, a weaker one after it, like a heartbeat
				ring := math.Hypot(u, w-emMiddle) - p.light
				pulse := math.Exp(-ring*ring/0.012) + 0.55*math.Exp(-(ring+0.34)*(ring+0.34)/0.012)
				// and a thin film over it: every colour there is, a little, as on a soap bubble
				film := 2 * math.Pi * (0.9*math.Abs(u) + 0.55*w + 0.9*turned + 0.16*p.t + 0.45*pulse)
				tint.r *= 1.04 + (0.36+0.3*pulse)*math.Cos(film)
				tint.g *= 0.98 + (0.3+0.3*pulse)*math.Cos(film-2.1)
				tint.b *= 1.06 + 0.2*math.Cos(film-4.2)
				light := light * (1 + 0.45*pulse)
				add := lum*lum*0.12*pulse + glint*(0.05+0.4*lum)*min(1, lum*12)
				v[0], v[1], v[2] = v[0]*tint.r*light+add, v[1]*tint.g*light+add, v[2]*tint.b*light+add
			}
			if !wing { // seen from the side the body is thinner and would be lost
				for k := range v {
					v[k] *= 1 + 0.6*p.force
				}
			}
			o := (y*s.w + x) * 4
			behind := float32(1 - min(0.9, lum*1.5+0.25*min(1, lum*12)))
			for k := range 3 {
				s.c[o+k] = s.c[o+k]*behind + float32(v[k])
			}
			s.c[o+3] = float32(math.Hypot(u, w-emMiddle))
		}
	}
}

// see draws the whole butterfly, what is farther first.
func (g introGeom) see(p pose, half int) *scene {
	fine := 2 // every point of a cell is made of 2 x 2, so that edges are smooth
	if half > 50 {
		fine = 1
	}
	s := &scene{fine: fine, w: 2 * half * 2 * fine, h: g.h * 4 * fine, sx: g.ux * 2 * float64(fine), sy: g.uy * 4 * float64(fine)}
	s.cx, s.cy = float64(s.w)/2, (g.top+emMiddle*g.uy)*4*float64(fine)
	s.c = make([]float32, s.w*s.h*4)
	tex := glassFor(min(240, int(2*g.ux)*fine), min(92, int(emTall*g.uy)*fine))
	left, right := p.wing(-1), p.wing(1)
	deep := func(net [][]corner) (z float64) {
		for _, row := range net {
			z += row[len(row)/2].v.z
		}
		return z
	}
	if deep(left) > deep(right) {
		left, right = right, left
	}
	s.sheet(left, tex.wings, p, true)
	s.sheet(p.trunk(), tex.body, p, false)
	s.sheet(right, tex.wings, p, true)
	return s
}

// cell reads the eight points of a character.
func (s *scene) cell(x, y int) (pts [8][3]float64, far float64) {
	fine := s.fine
	n := float64(fine * fine)
	far = 9
	for i := range pts {
		for dy := range fine {
			for dx := range fine {
				o := (((y*4+i>>1)*fine+dy)*s.w + (x*2+i&1)*fine + dx) * 4
				for k := range 3 {
					pts[i][k] += float64(s.c[o+k]) / n
				}
				if f := float64(s.c[o+3]); f > 0 {
					far = min(far, f)
				}
			}
		}
	}
	return pts, far
}

// The characters a cell can take and which of its 2 x 4 points they fill; bit 0
// is the top left point, bit 1 the one to the right of it, and so down.
var (
	blocksAll = []block{{'▀', 0x0f}, {'▌', 0x55}, {'▘', 0x05}, {'▝', 0x0a}, {'▖', 0x50}, {'▗', 0xa0}, {'▚', 0xa5}, {'▂', 0xc0}, {'▆', 0xfc}}
	// old consoles have only these in their font
	blocksOld = []block{{'▀', 0x0f}, {'▌', 0x55}}
)

type block struct {
	ch   rune
	mask uint8
}

// cell finds the character and its two colours for eight points.
func cell(pts *[8][3]float64, set []block) (ch rune, fg, bg rgb) {
	var all [3]float64
	for _, p := range pts {
		for k := range all {
			all[k] += p[k]
		}
	}
	best := -1.0
	for _, b := range set {
		var in [3]float64
		n := 0.0
		for i, p := range pts {
			if b.mask>>i&1 == 1 {
				n++
				for k := range in {
					in[k] += p[k]
				}
			}
		}
		// the error is least where the two parts explain most
		gain := 0.0
		for k := range in {
			gain += in[k]*in[k]/n + (all[k]-in[k])*(all[k]-in[k])/(8-n)
		}
		if gain > best+1e-9 {
			best, ch = gain, b.ch
			fg = rgb{in[0] / n, in[1] / n, in[2] / n}
			bg = rgb{(all[0] - in[0]) / (8 - n), (all[1] - in[1]) / (8 - n), (all[2] - in[2]) / (8 - n)}
		}
	}
	return ch, fg.paint(), bg.paint()
}

// paint turns 0..1 into a colour over the night of the intro.
func (c rgb) paint() rgb {
	one := func(v, night float64) float64 { return math.Min(255, math.Round(night+math.Max(0, v)*(255-night))) }
	return rgb{one(c.r, colNight.r), one(c.g, colNight.g), one(c.b, colNight.b)}
}

// butterfly draws the emblem: first as running code, then the code turns into
// glass from the body to the tips of the wings.
func (g introGeom) butterfly(p pose, f int, set []block) []icell {
	half := min(int(math.Ceil(g.ux*1.25)), g.w/2+1)
	seen := g.see(p, half)
	var out []icell
	for y := range g.h {
		var src []rune
		for x := max(0, g.cx-half); x < min(g.w, g.cx+half); x++ {
			pts, far := seen.cell(x-g.cx+half, y)
			var m rgb
			for _, q := range pts {
				m.r, m.g, m.b = m.r+q[0]/8, m.g+q[1]/8, m.b+q[2]/8
			}
			light := (m.r + m.g + m.b) / 3
			if light < 0.012 {
				continue
			}
			c := icell{x: float64(x), y: float64(y)}
			far += 0.1 * math.Sin(cellPhase(x, y))
			since := p.grown*1.5 - far // how far this cell is behind the front of the glass
			if p.grown > 0 && since > 0 && len(set) > 0 {
				if spark := 1 - since/0.12; spark > 0 { // the front itself burns white
					for i := range pts {
						l := (pts[i][0] + pts[i][1] + pts[i][2]) / 3
						for k := range pts[i] {
							pts[i][k] += 1.8 * spark * spark * l
						}
					}
				}
				c.ch, c.c, c.bg = cell(&pts, set)
			} else {
				appear := clamp01(p.code - far*1.4)
				if appear == 0 {
					continue
				}
				if src == nil {
					src = introCode(y, f)
				}
				c.ch = src[x%len(src)]
				if light < 0.1 {
					c.ch = '·'
				}
				c.c, c.bg = m.dim(1.5*appear).paint(), m.dim(0.3*appear).paint()
				if len(set) == 0 { // of sixteen colours none is dim enough to lie behind
					c.bg = colNight
				}
			}
			out = append(out, c)
		}
	}
	return out
}

// blocks are the characters this terminal can show. With sixteen colours or
// fewer there is nothing to draw glass with: the butterfly stays made of code.
func (m Model) blocks() []block {
	switch {
	case m.colors != colorprofile.Unknown && m.colors < colorprofile.ANSI256:
		return nil
	case runtime.GOOS == "windows" && os.Getenv("WT_SESSION") == "":
		return blocksOld
	}
	return blocksAll
}

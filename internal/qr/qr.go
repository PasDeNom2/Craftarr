// Package qr encode un texte court en QR code (mode octets, correction M, versions 1 à 10), pour
// afficher l'adresse otpauth:// de la double authentification sans dépendance ni script externe.
// D'après l'algorithme de référence de Project Nayuki (licence MIT).
package qr

import "errors"

// tables pour la correction M, versions 0 (inutilisée) à 10
var (
	eccPerBlock = [11]int{-1, 10, 16, 26, 18, 24, 16, 18, 22, 22, 26}
	numBlocks   = [11]int{-1, 1, 1, 1, 2, 2, 4, 4, 4, 5, 5}
)

const formatBitsM = 0

var ErrTooLong = errors.New("texte trop long pour un QR code")

type code struct {
	ver    int
	size   int
	mod    [][]bool
	isFunc [][]bool
}

// Encode renvoie la matrice des modules (true = sombre), sans marge : lignes puis colonnes.
func Encode(text string) ([][]bool, error) {
	data := []byte(text)
	ver := 0
	for v := 1; v <= 10; v++ {
		cc := 8
		if v >= 10 {
			cc = 16
		}
		if 4+cc+8*len(data) <= dataCodewords(v)*8 {
			ver = v
			break
		}
	}
	if ver == 0 {
		return nil, ErrTooLong
	}
	// flux de bits
	var bits []bool
	put := func(v, n int) {
		for i := n - 1; i >= 0; i-- {
			bits = append(bits, (v>>i)&1 != 0)
		}
	}
	put(0b0100, 4)
	if ver >= 10 {
		put(len(data), 16)
	} else {
		put(len(data), 8)
	}
	for _, b := range data {
		put(int(b), 8)
	}
	capBits := dataCodewords(ver) * 8
	put(0, min(4, capBits-len(bits)))
	put(0, (8-len(bits)%8)%8)
	for pad := 0xEC; len(bits) < capBits; pad ^= 0xEC ^ 0x11 {
		put(pad, 8)
	}
	words := make([]byte, len(bits)/8)
	for i, b := range bits {
		if b {
			words[i>>3] |= 1 << (7 - i&7)
		}
	}

	c := &code{ver: ver, size: ver*4 + 17}
	c.mod, c.isFunc = grid(c.size), grid(c.size)
	c.drawFunctionPatterns()
	c.drawCodewords(c.addECC(words))

	best, bestPen := -1, 1<<62
	for m := 0; m < 8; m++ {
		c.applyMask(m)
		c.drawFormat(m)
		if p := c.penalty(); p < bestPen {
			best, bestPen = m, p
		}
		c.applyMask(m) // annule (XOR)
	}
	c.applyMask(best)
	c.drawFormat(best)
	return c.mod, nil
}

func grid(n int) [][]bool {
	g := make([][]bool, n)
	for i := range g {
		g[i] = make([]bool, n)
	}
	return g
}

func rawDataModules(ver int) int {
	r := (16*ver+128)*ver + 64
	if ver >= 2 {
		na := ver/7 + 2
		r -= (25*na-10)*na - 55
		if ver >= 7 {
			r -= 36
		}
	}
	return r
}

func dataCodewords(ver int) int { return rawDataModules(ver)/8 - eccPerBlock[ver]*numBlocks[ver] }

func (c *code) set(x, y int, dark bool) {
	c.mod[y][x] = dark
	c.isFunc[y][x] = true
}

func (c *code) alignPositions() []int {
	if c.ver == 1 {
		return nil
	}
	na := c.ver/7 + 2
	step := (c.ver*4 + na*2 + 1) / (na*2 - 2) * 2
	res := make([]int, na)
	res[0] = 6
	for i, pos := na-1, c.size-7; i >= 1; i, pos = i-1, pos-step {
		res[i] = pos
	}
	return res
}

func (c *code) drawFunctionPatterns() {
	for i := 0; i < c.size; i++ {
		c.set(6, i, i%2 == 0)
		c.set(i, 6, i%2 == 0)
	}
	for _, f := range [][2]int{{3, 3}, {c.size - 4, 3}, {3, c.size - 4}} {
		for dy := -4; dy <= 4; dy++ {
			for dx := -4; dx <= 4; dx++ {
				d := max(abs(dx), abs(dy))
				x, y := f[0]+dx, f[1]+dy
				if x >= 0 && x < c.size && y >= 0 && y < c.size {
					c.set(x, y, d != 2 && d != 4)
				}
			}
		}
	}
	al := c.alignPositions()
	n := len(al)
	for i := 0; i < n; i++ {
		for j := 0; j < n; j++ {
			if (i == 0 && j == 0) || (i == 0 && j == n-1) || (i == n-1 && j == 0) {
				continue
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					c.set(al[i]+dx, al[j]+dy, max(abs(dx), abs(dy)) != 1)
				}
			}
		}
	}
	c.drawFormat(0)
	if c.ver >= 7 {
		rem := c.ver
		for i := 0; i < 12; i++ {
			rem = (rem << 1) ^ ((rem >> 11) * 0x1F25)
		}
		b := c.ver<<12 | rem
		for i := 0; i < 18; i++ {
			bit := (b>>i)&1 != 0
			a, bb := c.size-11+i%3, i/3
			c.set(a, bb, bit)
			c.set(bb, a, bit)
		}
	}
}

func (c *code) drawFormat(mask int) {
	data := formatBitsM<<3 | mask
	rem := data
	for i := 0; i < 10; i++ {
		rem = (rem << 1) ^ ((rem >> 9) * 0x537)
	}
	b := (data<<10 | rem) ^ 0x5412
	bit := func(i int) bool { return (b>>i)&1 != 0 }
	for i := 0; i <= 5; i++ {
		c.set(8, i, bit(i))
	}
	c.set(8, 7, bit(6))
	c.set(8, 8, bit(7))
	c.set(7, 8, bit(8))
	for i := 9; i < 15; i++ {
		c.set(14-i, 8, bit(i))
	}
	for i := 0; i < 8; i++ {
		c.set(c.size-1-i, 8, bit(i))
	}
	for i := 8; i < 15; i++ {
		c.set(8, c.size-15+i, bit(i))
	}
	c.set(8, c.size-8, true)
}

func gfMul(x, y int) int {
	z := 0
	for i := 7; i >= 0; i-- {
		z = (z << 1) ^ ((z >> 7) * 0x11D)
		z ^= ((y >> i) & 1) * x
	}
	return z
}

func rsDivisor(deg int) []int {
	res := make([]int, deg)
	res[deg-1] = 1
	root := 1
	for i := 0; i < deg; i++ {
		for j := range res {
			res[j] = gfMul(res[j], root)
			if j+1 < len(res) {
				res[j] ^= res[j+1]
			}
		}
		root = gfMul(root, 2)
	}
	return res
}

func rsRemainder(data []byte, div []int) []byte {
	res := make([]int, len(div))
	for _, b := range data {
		f := int(b) ^ res[0]
		copy(res, res[1:])
		res[len(res)-1] = 0
		for i := range res {
			res[i] ^= gfMul(div[i], f)
		}
	}
	out := make([]byte, len(res))
	for i, v := range res {
		out[i] = byte(v)
	}
	return out
}

func (c *code) addECC(data []byte) []byte {
	nb, eccLen := numBlocks[c.ver], eccPerBlock[c.ver]
	raw := rawDataModules(c.ver) / 8
	numShort := nb - raw%nb
	shortLen := raw / nb
	div := rsDivisor(eccLen)
	var blocks [][]byte
	k := 0
	for i := 0; i < nb; i++ {
		n := shortLen - eccLen
		if i >= numShort {
			n++
		}
		dat := append([]byte{}, data[k:k+n]...)
		k += n
		ecc := rsRemainder(dat, div)
		if i < numShort {
			dat = append(dat, 0)
		}
		blocks = append(blocks, append(dat, ecc...))
	}
	var out []byte
	for i := range blocks[0] {
		for j, b := range blocks {
			if i != shortLen-eccLen || j >= numShort {
				out = append(out, b[i])
			}
		}
	}
	return out
}

func (c *code) drawCodewords(data []byte) {
	i := 0
	for right := c.size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for vert := 0; vert < c.size; vert++ {
			for j := 0; j < 2; j++ {
				x := right - j
				y := vert
				if (right+1)&2 == 0 {
					y = c.size - 1 - vert
				}
				if !c.isFunc[y][x] && i < len(data)*8 {
					c.mod[y][x] = (data[i>>3]>>(7-i&7))&1 != 0
					i++
				}
			}
		}
	}
}

func (c *code) applyMask(m int) {
	for y := 0; y < c.size; y++ {
		for x := 0; x < c.size; x++ {
			var inv bool
			switch m {
			case 0:
				inv = (x+y)%2 == 0
			case 1:
				inv = y%2 == 0
			case 2:
				inv = x%3 == 0
			case 3:
				inv = (x+y)%3 == 0
			case 4:
				inv = (x/3+y/2)%2 == 0
			case 5:
				inv = x*y%2+x*y%3 == 0
			case 6:
				inv = (x*y%2+x*y%3)%2 == 0
			case 7:
				inv = ((x+y)%2+x*y%3)%2 == 0
			}
			if inv && !c.isFunc[y][x] {
				c.mod[y][x] = !c.mod[y][x]
			}
		}
	}
}

// penalty : règles 1 (suites), 2 (carrés 2×2) et 4 (équilibre) de la norme ; la règle 3 est omise
// (elle n'affecte que le choix du masque, tout masque reste valide).
func (c *code) penalty() int {
	p := 0
	n := c.size
	for y := 0; y < n; y++ {
		for _, horiz := range []bool{true, false} {
			run := 0
			var last bool
			for x := 0; x < n; x++ {
				v := c.mod[y][x]
				if !horiz {
					v = c.mod[x][y]
				}
				if x > 0 && v == last {
					run++
					if run == 5 {
						p += 3
					} else if run > 5 {
						p++
					}
				} else {
					run, last = 1, v
				}
			}
		}
	}
	dark := 0
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			if c.mod[y][x] {
				dark++
			}
			if x+1 < n && y+1 < n {
				v := c.mod[y][x]
				if c.mod[y][x+1] == v && c.mod[y+1][x] == v && c.mod[y+1][x+1] == v {
					p += 3
				}
			}
		}
	}
	total := n * n
	k := (abs(dark*20-total*10)+total-1)/total - 1
	return p + max(k, 0)*10
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

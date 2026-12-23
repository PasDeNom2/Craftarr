package nbt

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// ---- SNBT : écriture ----

var bareKey = regexp.MustCompile(`^[A-Za-z0-9_+.-]+$`)

func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`, "\t", `\t`).Replace(s) + `"`
}

// Text rend la racine en SNBT indenté.
func (f *File) Text() string {
	var b strings.Builder
	write(&b, f.Root, "")
	b.WriteByte('\n')
	return b.String()
}

func float(v float64, bits int, suffix string) string {
	switch {
	case math.IsNaN(v):
		return "NaN" + suffix
	case math.IsInf(v, 1):
		return "Infinity" + suffix
	case math.IsInf(v, -1):
		return "-Infinity" + suffix
	}
	return strconv.FormatFloat(v, 'g', -1, bits) + suffix
}

func write(b *strings.Builder, v any, ind string) {
	switch n := v.(type) {
	case int8:
		fmt.Fprintf(b, "%db", n)
	case int16:
		fmt.Fprintf(b, "%ds", n)
	case int32:
		fmt.Fprintf(b, "%d", n)
	case int64:
		fmt.Fprintf(b, "%dL", n)
	case float32:
		b.WriteString(float(float64(n), 32, "f"))
	case float64:
		b.WriteString(float(n, 64, "d"))
	case string:
		b.WriteString(quote(n))
	case []int8:
		b.WriteString("[B;")
		for i, x := range n {
			sep(b, i)
			fmt.Fprintf(b, "%db", x)
		}
		b.WriteByte(']')
	case []int32:
		b.WriteString("[I;")
		for i, x := range n {
			sep(b, i)
			fmt.Fprintf(b, "%d", x)
		}
		b.WriteByte(']')
	case []int64:
		b.WriteString("[L;")
		for i, x := range n {
			sep(b, i)
			fmt.Fprintf(b, "%dL", x)
		}
		b.WriteByte(']')
	case List:
		if len(n.Items) == 0 {
			b.WriteString("[]")
			return
		}
		if t := typeOf(n.Items[0]); t != CompoundTag && t != ListTag && t != String { // nombres : sur une ligne
			b.WriteByte('[')
			for i, x := range n.Items {
				if i > 0 {
					b.WriteString(", ")
				}
				write(b, x, "")
			}
			b.WriteByte(']')
			return
		}
		b.WriteString("[\n")
		for i, x := range n.Items {
			b.WriteString(ind + "  ")
			write(b, x, ind+"  ")
			end(b, i, len(n.Items))
		}
		b.WriteString(ind + "]")
	case Compound:
		if len(n) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteString("{\n")
		for i, f := range n {
			b.WriteString(ind + "  ")
			if bareKey.MatchString(f.Name) {
				b.WriteString(f.Name)
			} else {
				b.WriteString(quote(f.Name))
			}
			b.WriteString(": ")
			write(b, f.Value, ind+"  ")
			end(b, i, len(n))
		}
		b.WriteString(ind + "}")
	}
}

func sep(b *strings.Builder, i int) {
	if i > 0 {
		b.WriteByte(',')
	}
	b.WriteByte(' ')
}

func end(b *strings.Builder, i, n int) {
	if i < n-1 {
		b.WriteByte(',')
	}
	b.WriteByte('\n')
}

// ---- SNBT : lecture ----

// SyntaxError situe une erreur de saisie.
type SyntaxError struct {
	Line int
	Msg  string
}

func (e *SyntaxError) Error() string { return fmt.Sprintf("ligne %d : %s", e.Line, e.Msg) }

type parser struct {
	s string
	i int
}

func (p *parser) fail(msg string) {
	panic(&SyntaxError{Line: 1 + strings.Count(p.s[:min(p.i, len(p.s))], "\n"), Msg: msg})
}

func (p *parser) ws() {
	for p.i < len(p.s) && strings.IndexByte(" \t\r\n", p.s[p.i]) >= 0 {
		p.i++
	}
}

func (p *parser) peek() byte {
	p.ws()
	if p.i >= len(p.s) {
		p.fail("fin du texte inattendue")
	}
	return p.s[p.i]
}

func (p *parser) expect(c byte) {
	if p.peek() != c {
		p.fail(fmt.Sprintf("« %c » attendu, « %c » trouvé", c, p.s[p.i]))
	}
	p.i++
}

// next : vrai s'il reste un élément après une virgule ; consomme le caractère fermant sinon.
func (p *parser) next(closing byte) bool {
	c := p.peek()
	p.i++
	if c == ',' {
		if p.peek() == closing { // virgule finale tolérée
			p.i++
			return false
		}
		return true
	}
	if c != closing {
		p.i--
		p.fail(fmt.Sprintf("« , » ou « %c » attendu", closing))
	}
	return false
}

func (p *parser) quoted() string {
	q := p.s[p.i]
	p.i++
	var b strings.Builder
	for p.i < len(p.s) {
		c := p.s[p.i]
		p.i++
		switch c {
		case q:
			return b.String()
		case '\\':
			if p.i >= len(p.s) {
				p.fail("texte non terminé")
			}
			e := p.s[p.i]
			p.i++
			switch e {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case 'u':
				if p.i+4 > len(p.s) {
					p.fail("séquence \\u incomplète")
				}
				n, err := strconv.ParseUint(p.s[p.i:p.i+4], 16, 16)
				if err != nil {
					p.fail("séquence \\u invalide")
				}
				b.WriteRune(rune(n))
				p.i += 4
			default:
				b.WriteByte(e)
			}
		default:
			b.WriteByte(c)
		}
	}
	p.fail("texte non terminé")
	return ""
}

func (p *parser) word() string {
	p.ws()
	st := p.i
	for p.i < len(p.s) && (p.s[p.i] == '_' || p.s[p.i] == '-' || p.s[p.i] == '+' || p.s[p.i] == '.' ||
		p.s[p.i] >= '0' && p.s[p.i] <= '9' || p.s[p.i] >= 'a' && p.s[p.i] <= 'z' || p.s[p.i] >= 'A' && p.s[p.i] <= 'Z') {
		p.i++
	}
	if st == p.i {
		p.fail(fmt.Sprintf("caractère inattendu « %c »", p.peek()))
	}
	return p.s[st:p.i]
}

var (
	intRe   = regexp.MustCompile(`^[+-]?\d+[bBsSlL]?$`)
	floatRe = regexp.MustCompile(`^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?[fFdD]?$`)
	specRe  = regexp.MustCompile(`^-?(NaN|Infinity)[fd]$`)
)

func (p *parser) scalar(w string) any {
	switch w {
	case "true":
		return int8(1)
	case "false":
		return int8(0)
	}
	last := w[len(w)-1] | 0x20
	if intRe.MatchString(w) {
		bits, num := 32, w
		switch last {
		case 'b':
			bits = 8
		case 's':
			bits = 16
		case 'l':
			bits = 64
		}
		if bits != 32 {
			num = w[:len(w)-1]
		}
		n, err := strconv.ParseInt(num, 10, bits)
		if err != nil {
			p.fail("nombre hors limites : " + w)
		}
		switch bits {
		case 8:
			return int8(n)
		case 16:
			return int16(n)
		case 64:
			return n
		}
		return int32(n)
	}
	if floatRe.MatchString(w) || specRe.MatchString(w) {
		num := w
		if last == 'f' || last == 'd' {
			num = w[:len(w)-1]
		}
		bits := 64
		if last == 'f' {
			bits = 32
		}
		f, err := strconv.ParseFloat(num, bits)
		if err != nil {
			p.fail("nombre hors limites : " + w)
		}
		if bits == 32 {
			return float32(f)
		}
		return f
	}
	return w // texte sans guillemets
}

func (p *parser) value(depth int) any {
	if depth > maxDepth {
		p.fail("trop de niveaux imbriqués")
	}
	switch c := p.peek(); c {
	case '{':
		p.i++
		c := Compound{}
		if p.peek() == '}' {
			p.i++
			return c
		}
		seen := map[string]bool{}
		for {
			var k string
			if q := p.peek(); q == '"' || q == '\'' {
				k = p.quoted()
			} else {
				k = p.word()
			}
			if seen[k] {
				p.fail("clé en double : " + k)
			}
			seen[k] = true
			p.expect(':')
			c = append(c, Field{k, p.value(depth + 1)})
			if !p.next('}') {
				return c
			}
		}
	case '[':
		p.i++
		if p.i+1 < len(p.s) && p.s[p.i+1] == ';' {
			return p.array()
		}
		l := List{}
		if p.peek() == ']' {
			p.i++
			return l
		}
		for {
			v := p.value(depth + 1)
			t := typeOf(v)
			if len(l.Items) > 0 && t != l.Elem {
				p.fail("une liste ne peut contenir qu'un seul type de valeurs")
			}
			l.Elem = t
			l.Items = append(l.Items, v)
			if !p.next(']') {
				return l
			}
		}
	case '"', '\'':
		return p.quoted()
	}
	return p.scalar(p.word())
}

func (p *parser) array() any {
	kind := p.s[p.i]
	p.i += 2
	var ns []int64
	bits := map[byte]int{'B': 8, 'I': 32, 'L': 64}[kind]
	if bits == 0 {
		p.fail("tableau inconnu (B, I ou L attendu)")
	}
	if p.peek() == ']' {
		p.i++
	} else {
		for {
			w := strings.TrimRight(p.word(), "bBlL")
			n, err := strconv.ParseInt(w, 10, bits)
			if err != nil {
				p.fail("nombre invalide dans le tableau : " + w)
			}
			ns = append(ns, n)
			if !p.next(']') {
				break
			}
		}
	}
	switch kind {
	case 'B':
		out := make([]int8, len(ns))
		for i, n := range ns {
			out[i] = int8(n)
		}
		return out
	case 'I':
		out := make([]int32, len(ns))
		for i, n := range ns {
			out[i] = int32(n)
		}
		return out
	}
	if ns == nil {
		ns = []int64{}
	}
	return ns
}

// ParseText lit une racine en SNBT.
func ParseText(s string) (c Compound, err error) {
	p := &parser{s: s}
	defer func() {
		if r := recover(); r != nil {
			se, ok := r.(*SyntaxError)
			if !ok {
				panic(r)
			}
			c, err = nil, se
		}
	}()
	v := p.value(0)
	p.ws()
	if p.i < len(p.s) {
		p.fail("texte en trop après la fin")
	}
	c, ok := v.(Compound)
	if !ok {
		return nil, &SyntaxError{Line: 1, Msg: "la racine doit être un ensemble { … }"}
	}
	return c, nil
}

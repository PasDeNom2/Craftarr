// Package nbt lit et écrit le format binaire de Minecraft (fichiers .dat, .nbt, .schem…) et sa forme texte (SNBT).
package nbt

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"unicode/utf16"
	"unicode/utf8"
)

// Types de balises.
const (
	End byte = iota
	Byte
	Short
	Int
	Long
	Float
	Double
	ByteArray
	String
	ListTag
	CompoundTag
	IntArray
	LongArray
)

// Field : une entrée nommée. Value est l'un de int8, int16, int32, int64, float32, float64, []int8, string,
// List, Compound, []int32 ou []int64.
type Field struct {
	Name  string
	Value any
}

// Compound garde l'ordre du fichier.
type Compound []Field

// List : éléments d'un même type.
type List struct {
	Elem  byte
	Items []any
}

// File : contenu d'un fichier et son enveloppe, rendue telle quelle à l'écriture.
type File struct {
	Compression string // gzip, zlib ou vide
	RootName    string
	Root        Compound
}

const (
	maxInflate = 64 << 20 // garde-fou contre les archives piégées
	maxDepth   = 512      // limite de Minecraft
)

var ErrInvalid = errors.New("fichier NBT illisible")

// Get : valeur d'une clé, ou nil.
func (c Compound) Get(name string) any {
	for i := range c {
		if c[i].Name == name {
			return c[i].Value
		}
	}
	return nil
}

func (c Compound) Compound(name string) Compound { v, _ := c.Get(name).(Compound); return v }
func (c Compound) List(name string) []any        { v, _ := c.Get(name).(List); return v.Items }
func (c Compound) Str(name string) string        { v, _ := c.Get(name).(string); return v }

// Num : nombre de n'importe quel type ; ok = false si la clé manque.
func (c Compound) Num(name string) (float64, bool) { return Number(c.Get(name)) }

// Number convertit une valeur numérique.
func Number(v any) (float64, bool) {
	switch n := v.(type) {
	case int8:
		return float64(n), true
	case int16:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case float32:
		return float64(n), true
	case float64:
		return n, true
	}
	return 0, false
}

func typeOf(v any) byte {
	switch v.(type) {
	case int8:
		return Byte
	case int16:
		return Short
	case int32:
		return Int
	case int64:
		return Long
	case float32:
		return Float
	case float64:
		return Double
	case []int8:
		return ByteArray
	case string:
		return String
	case List:
		return ListTag
	case Compound:
		return CompoundTag
	case []int32:
		return IntArray
	case []int64:
		return LongArray
	}
	return End
}

// ---- lecture ----

type reader struct{ b []byte }

func (r *reader) take(n int) []byte {
	if n < 0 || n > len(r.b) {
		panic(ErrInvalid)
	}
	b := r.b[:n]
	r.b = r.b[n:]
	return b
}
func (r *reader) u16() uint16 { return binary.BigEndian.Uint16(r.take(2)) }
func (r *reader) u32() uint32 { return binary.BigEndian.Uint32(r.take(4)) }
func (r *reader) u64() uint64 { return binary.BigEndian.Uint64(r.take(8)) }
func (r *reader) str() string { return decodeMUTF8(r.take(int(r.u16()))) }

// count : nombre d'éléments, borné par ce qui reste à lire.
func (r *reader) count(size int) int {
	n := int(int32(r.u32()))
	if n < 0 || n*size > len(r.b) {
		panic(ErrInvalid)
	}
	return n
}

func (r *reader) value(t byte, depth int) any {
	if depth > maxDepth {
		panic(ErrInvalid)
	}
	switch t {
	case Byte:
		return int8(r.take(1)[0])
	case Short:
		return int16(r.u16())
	case Int:
		return int32(r.u32())
	case Long:
		return int64(r.u64())
	case Float:
		return math.Float32frombits(r.u32())
	case Double:
		return math.Float64frombits(r.u64())
	case ByteArray:
		b := r.take(r.count(1))
		out := make([]int8, len(b))
		for i, x := range b {
			out[i] = int8(x)
		}
		return out
	case String:
		return r.str()
	case ListTag:
		l := List{Elem: r.take(1)[0]}
		if l.Elem == End { // liste vide (ou d'éléments sans contenu : jamais produite par Minecraft)
			if r.u32() != 0 {
				panic(ErrInvalid)
			}
			return l
		}
		n := r.count(1)
		l.Items = make([]any, n)
		for i := range l.Items {
			l.Items[i] = r.value(l.Elem, depth+1)
		}
		return l
	case CompoundTag:
		c := Compound{}
		for {
			ft := r.take(1)[0]
			if ft == End {
				return c
			}
			name := r.str()
			c = append(c, Field{name, r.value(ft, depth+1)})
		}
	case IntArray:
		out := make([]int32, r.count(4))
		for i := range out {
			out[i] = int32(r.u32())
		}
		return out
	case LongArray:
		out := make([]int64, r.count(8))
		for i := range out {
			out[i] = int64(r.u64())
		}
		return out
	}
	panic(ErrInvalid)
}

// Decode lit un fichier, compressé ou non.
func Decode(b []byte) (f *File, err error) {
	f = &File{}
	var zr io.Reader
	switch {
	case len(b) > 2 && b[0] == 0x1f && b[1] == 0x8b:
		f.Compression = "gzip"
		zr, err = gzip.NewReader(bytes.NewReader(b))
	case len(b) > 2 && b[0] == 0x78:
		f.Compression = "zlib"
		zr, err = zlib.NewReader(bytes.NewReader(b))
	}
	if err != nil {
		return nil, ErrInvalid
	}
	if zr != nil {
		if b, err = io.ReadAll(io.LimitReader(zr, maxInflate+1)); err != nil || len(b) > maxInflate {
			return nil, ErrInvalid
		}
	}
	defer func() {
		if recover() != nil { // lecture hors limites ou type inconnu
			f, err = nil, ErrInvalid
		}
	}()
	r := &reader{b}
	if r.take(1)[0] != CompoundTag {
		return nil, ErrInvalid
	}
	f.RootName = r.str()
	f.Root = r.value(CompoundTag, 0).(Compound)
	return f, nil
}

// ---- écriture ----

func put(w *bytes.Buffer, v any) error {
	be := binary.BigEndian
	switch n := v.(type) {
	case int8:
		w.WriteByte(byte(n))
	case int16:
		w.Write(be.AppendUint16(nil, uint16(n)))
	case int32:
		w.Write(be.AppendUint32(nil, uint32(n)))
	case int64:
		w.Write(be.AppendUint64(nil, uint64(n)))
	case float32:
		w.Write(be.AppendUint32(nil, math.Float32bits(n)))
	case float64:
		w.Write(be.AppendUint64(nil, math.Float64bits(n)))
	case []int8:
		w.Write(be.AppendUint32(nil, uint32(len(n))))
		for _, x := range n {
			w.WriteByte(byte(x))
		}
	case string:
		return putStr(w, n)
	case List:
		el := n.Elem
		if len(n.Items) > 0 {
			el = typeOf(n.Items[0])
		}
		w.WriteByte(el)
		w.Write(be.AppendUint32(nil, uint32(len(n.Items))))
		for _, x := range n.Items {
			if typeOf(x) != el {
				return errors.New("une liste ne peut contenir qu'un seul type de valeurs")
			}
			if err := put(w, x); err != nil {
				return err
			}
		}
	case Compound:
		for _, f := range n {
			w.WriteByte(typeOf(f.Value))
			if err := putStr(w, f.Name); err != nil {
				return err
			}
			if err := put(w, f.Value); err != nil {
				return err
			}
		}
		w.WriteByte(End)
	case []int32:
		w.Write(be.AppendUint32(nil, uint32(len(n))))
		for _, x := range n {
			w.Write(be.AppendUint32(nil, uint32(x)))
		}
	case []int64:
		w.Write(be.AppendUint32(nil, uint32(len(n))))
		for _, x := range n {
			w.Write(be.AppendUint64(nil, uint64(x)))
		}
	default:
		return fmt.Errorf("valeur non prise en charge : %T", v)
	}
	return nil
}

func putStr(w *bytes.Buffer, s string) error {
	b := encodeMUTF8(s)
	if len(b) > math.MaxUint16 {
		return errors.New("texte trop long (65 535 octets au plus)")
	}
	w.Write(binary.BigEndian.AppendUint16(nil, uint16(len(b))))
	w.Write(b)
	return nil
}

// Encode écrit le fichier avec sa compression d'origine.
func (f *File) Encode() ([]byte, error) {
	var raw bytes.Buffer
	raw.WriteByte(CompoundTag)
	if err := putStr(&raw, f.RootName); err != nil {
		return nil, err
	}
	if err := put(&raw, f.Root); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	var zw io.WriteCloser
	switch f.Compression {
	case "gzip":
		zw = gzip.NewWriter(&out)
	case "zlib":
		zw = zlib.NewWriter(&out)
	default:
		return raw.Bytes(), nil
	}
	if _, err := zw.Write(raw.Bytes()); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// ---- « Modified UTF-8 » de Java : U+0000 sur deux octets, caractères hors BMP en deux demi-codets ----

func decodeMUTF8(b []byte) string {
	if utf8.Valid(b) && !bytes.Contains(b, []byte{0xC0, 0x80}) {
		return string(b)
	}
	var u []uint16
	for i := 0; i < len(b); {
		c := b[i]
		switch {
		case c < 0x80:
			u = append(u, uint16(c))
			i++
		case c>>5 == 6 && i+1 < len(b):
			u = append(u, uint16(c&0x1f)<<6|uint16(b[i+1]&0x3f))
			i += 2
		case c>>4 == 14 && i+2 < len(b):
			u = append(u, uint16(c&0x0f)<<12|uint16(b[i+1]&0x3f)<<6|uint16(b[i+2]&0x3f))
			i += 3
		default:
			panic(ErrInvalid)
		}
	}
	return string(utf16.Decode(u))
}

func encodeMUTF8(s string) []byte {
	simple := true
	for _, r := range s {
		if r == 0 || r > 0xFFFF {
			simple = false
			break
		}
	}
	if simple {
		return []byte(s)
	}
	var out []byte
	for _, u := range utf16.Encode([]rune(s)) {
		switch {
		case u != 0 && u < 0x80:
			out = append(out, byte(u))
		case u < 0x800:
			out = append(out, 0xC0|byte(u>>6), 0x80|byte(u&0x3f))
		default:
			out = append(out, 0xE0|byte(u>>12), 0x80|byte(u>>6&0x3f), 0x80|byte(u&0x3f))
		}
	}
	return out
}

package main

import (
	"fmt"
	"go/token"
	"io"
	"strconv"
	"strings"
)

// generator writes Go code for a Program to w.
type generator struct {
	w io.Writer
	p *Program
}

func (g *generator) printf(format string, args ...interface{}) {
	fmt.Fprintf(g.w, format, args...)
}

// scalars maps the eRPC basic types to their wire size in bytes.
// erpc_basic_codec writes them little endian in their own width; enums are int32.
var scalars = map[string]int{
	"bool": 1, "uint8": 1, "int8": 1,
	"uint16": 2, "int16": 2,
	"uint32": 4, "int32": 4,
}

// wireInts holds, per wire size, the client expression that reads an unsigned
// integer at payload[widx] and the server reader and writer methods for it.
var wireInts = map[int]struct{ get, srvGet, srvPut string }{
	1: {"payload[widx]", "r.u8()", "w.u8"},
	2: {"binary.LittleEndian.Uint16(payload[widx:])", "r.u16()", "w.u16"},
	4: {"binary.LittleEndian.Uint32(payload[widx:])", "r.u32()", "w.u32"},
}

// sizeOf returns the wire size of a basic type or an IDL enum.
func (g *generator) sizeOf(t string) (int, bool) {
	if n, ok := scalars[t]; ok {
		return n, true
	}
	if _, ok := g.p.Enums[t]; ok {
		return 4, true
	}
	return 0, false
}

// fromWire converts u, the unsigned wire integer of size bytes, to a Go value of type t.
func fromWire(t, u string, size int) string {
	switch {
	case t == "bool":
		return u + " != 0"
	case t == fmt.Sprintf("uint%d", size*8):
		return u
	}
	return t + "(" + u + ")"
}

// toWire converts expr of type t to the unsigned integer of size bytes.
func toWire(t, expr string, size int) string {
	if u := fmt.Sprintf("uint%d", size*8); t != u {
		return u + "(" + expr + ")"
	}
	return expr
}

// payloadExpr returns the expression that reads the scalar or enum t at payload[widx].
func (g *generator) payloadExpr(t string) string {
	size, _ := g.sizeOf(t)
	return fromWire(t, wireInts[size].get, size)
}

// goArgName returns a Go identifier for an IDL argument name.
// len is renamed as well because the generated code calls the builtin.
func goArgName(name string) string {
	switch name {
	case "func":
		return "fn"
	case "len":
		return "length"
	}
	if token.IsKeyword(name) {
		return name + "_"
	}
	return name
}

// isNullable reports whether the IDL options contain @nullable.
func isNullable(opts []string) bool {
	for _, o := range opts {
		if o == "nullable" {
			return true
		}
	}
	return false
}

// goFieldName converts an IDL snake_case field name to an exported Go name.
func goFieldName(name string) string {
	parts := strings.Split(name, "_")
	for i, p := range parts {
		if p != "" {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, "")
}

// types emits the Go declarations of the IDL enums and structs.
func (g *generator) types() {
	for _, stmt := range g.p.Statements {
		switch stmt := stmt.(type) {
		case *EnumStatement:
			if stmt == nil {
				continue
			}
			g.printf("// %s is an eRPC enum, which is written as int32.\n", stmt.Name.Value)
			g.printf("type %s int32\n\n", stmt.Name.Value)
		case *StructStatement:
			if stmt == nil {
				continue
			}
			g.printf("// %s is an eRPC struct, which is written field by field in declaration order.\n", stmt.Name.Value)
			g.printf("type %s struct {\n", stmt.Name.Value)
			for _, d := range stmt.Definitions {
				t := strings.Join(d.Type, " ")
				if d.ArraySize != "" {
					t = fmt.Sprintf("[%s]%s", d.ArraySize, t)
				}
				g.printf("	%s %s\n", goFieldName(d.Name), t)
			}
			g.printf("}\n\n")
		}
	}
}

// A leaf emits the code for one scalar or one fixed uint8 array.
// walk calls it for every leaf of a struct or an array.
type leaf interface {
	scalar(expr, t string) error
	bytes(expr string, n int)
}

// walk emits the code for the value expr of IDL type t by walking the fields of
// structs and the elements of arrays down to their leaves.
// arraySize is the IDL array length of expr, or "".
func (g *generator) walk(l leaf, expr, t, arraySize string, depth int) error {
	if arraySize != "" {
		n, err := strconv.Atoi(arraySize)
		if err != nil {
			return err
		}
		if t == "uint8" {
			l.bytes(expr, n)
			return nil
		}
		i := fmt.Sprintf("i%d", depth)
		g.printf("	for %s := range %s {\n", i, expr)
		if err := g.walk(l, fmt.Sprintf("%s[%s]", expr, i), t, "", depth+1); err != nil {
			return err
		}
		g.printf("	}\n")
		return nil
	}
	if st, ok := g.p.Structs[t]; ok {
		for _, d := range st.Definitions {
			if err := g.walk(l, expr+"."+goFieldName(d.Name), strings.Join(d.Type, " "), d.ArraySize, depth); err != nil {
				return err
			}
		}
		return nil
	}
	return l.scalar(expr, t)
}

// clientEncode appends the leaves to msg.
type clientEncode struct{ *generator }

func (e clientEncode) scalar(expr, t string) error {
	size, ok := e.sizeOf(t)
	if !ok {
		return fmt.Errorf("unsupported type %q", t)
	}
	if t == "bool" {
		e.printf("	if %s {\n		msg = append(msg, 1)\n	} else {\n		msg = append(msg, 0)\n	}\n", expr)
		return nil
	}
	bs := []string{fmt.Sprintf("byte(%s)", expr)}
	for i := 1; i < size; i++ {
		bs = append(bs, fmt.Sprintf("byte(%s>>%d)", expr, i*8))
	}
	e.printf("	msg = append(msg, %s)\n", strings.Join(bs, ", "))
	return nil
}

func (e clientEncode) bytes(expr string, _ int) {
	e.printf("	msg = append(msg, %s[:]...)\n", expr)
}

// clientDecode reads the leaves from payload[widx:].
type clientDecode struct{ *generator }

func (e clientDecode) scalar(lv, t string) error {
	size, ok := e.sizeOf(t)
	if !ok {
		return fmt.Errorf("unsupported type %q", t)
	}
	e.printf("	%s = %s\n	widx += %d\n", lv, e.payloadExpr(t), size)
	return nil
}

func (e clientDecode) bytes(lv string, n int) {
	e.printf("	copy(%s[:], payload[widx:widx+%d])\n	widx += %d\n", lv, n, n)
}

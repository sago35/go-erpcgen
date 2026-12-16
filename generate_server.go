package main

import (
	"bytes"
	"fmt"
	"io"
	"io/ioutil"
	"os"
	"strconv"
	"strings"
)

// serverHelpers is emitted once at the top of the server file.
// The reader aliases the request and never allocates, so a handler must not
// keep the slices or strings it is given after it returns.
const serverHelpers = `// Framing shared by the generated servers.
const (
	serverMsgReply = 2
	serverVersion  = 1
)

var (
	errServerShortArgs   = errors.New("rtl8720dn: truncated eRPC request arguments")
	errServerReplyFull   = errors.New("rtl8720dn: eRPC reply does not fit the buffer")
	errServerUnknownFunc = errors.New("rtl8720dn: unknown eRPC function")
)

// serverReader decodes request arguments; after the first short read err is set and reads return zero values.
type serverReader struct {
	b   []byte
	off int
	err error
}

func (r *serverReader) take(n int) []byte {
	if r.err != nil || n < 0 || len(r.b)-r.off < n {
		r.err = errServerShortArgs
		return nil
	}
	s := r.b[r.off : r.off+n : r.off+n]
	r.off += n
	return s
}

func (r *serverReader) u8() uint8 {
	if s := r.take(1); s != nil {
		return s[0]
	}
	return 0
}

func (r *serverReader) u16() uint16 {
	if s := r.take(2); s != nil {
		return binary.LittleEndian.Uint16(s)
	}
	return 0
}

func (r *serverReader) u32() uint32 {
	if s := r.take(4); s != nil {
		return binary.LittleEndian.Uint32(s)
	}
	return 0
}

func (r *serverReader) fill(dst []byte) { copy(dst, r.take(len(dst))) }

// bytes reads a length prefixed binary that aliases the request.
func (r *serverReader) bytes() []byte {
	n := r.u32()
	if r.err != nil || n > uint32(len(r.b)-r.off) {
		r.err = errServerShortArgs
		return nil
	}
	return r.take(int(n))
}

// str reads a length prefixed string that aliases the request.
func (r *serverReader) str() string {
	b := r.bytes()
	if len(b) == 0 {
		return ""
	}
	return unsafe.String(&b[0], len(b))
}

// nbytes reads a null flag and, unless it is set, a binary. A null binary is nil.
func (r *serverReader) nbytes() []byte {
	if r.u8() == 1 {
		return nil
	}
	return r.bytes()
}

// nstr reads a null flag and, unless it is set, a string. A null string is empty.
func (r *serverReader) nstr() string {
	if r.u8() == 1 {
		return ""
	}
	return r.str()
}

// serverWriter encodes a reply into a caller supplied buffer; after the first write that does not fit err is set and writes are dropped.
type serverWriter struct {
	b   []byte
	n   int
	err error
}

// newServerWriter starts a reply to the request seq of function fid of service.
func newServerWriter(reply []byte, fid, service uint8, seq uint32) serverWriter {
	w := serverWriter{b: reply}
	w.header(fid, service, seq)
	return w
}

func (w *serverWriter) grow(n int) []byte {
	if w.err != nil || len(w.b)-w.n < n {
		w.err = errServerReplyFull
		return nil
	}
	s := w.b[w.n : w.n+n]
	w.n += n
	return s
}

func (w *serverWriter) u8(v uint8) {
	if s := w.grow(1); s != nil {
		s[0] = v
	}
}

func (w *serverWriter) u16(v uint16) {
	if s := w.grow(2); s != nil {
		binary.LittleEndian.PutUint16(s, v)
	}
}

func (w *serverWriter) u32(v uint32) {
	if s := w.grow(4); s != nil {
		binary.LittleEndian.PutUint32(s, v)
	}
}

func (w *serverWriter) bool(v bool) {
	if v {
		w.u8(1)
	} else {
		w.u8(0)
	}
}

func (w *serverWriter) raw(b []byte) { copy(w.grow(len(b)), b) }

func (w *serverWriter) bytes(b []byte) {
	w.u32(uint32(len(b)))
	w.raw(b)
}

func (w *serverWriter) str(s string) {
	w.u32(uint32(len(s)))
	copy(w.grow(len(s)), s)
}

func (w *serverWriter) header(fid, service uint8, seq uint32) {
	w.u8(serverMsgReply)
	w.u8(fid)
	w.u8(service)
	w.u8(serverVersion)
	w.u32(seq)
}

// finish returns the reply length, or the error of the first write that failed.
func (w *serverWriter) finish() (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	return w.n, nil
}

`

// srvArg is an IDL argument as seen by the generated server.
type srvArg struct {
	Name     string
	In, Out  bool
	Type     string // IDL type
	Array    int    // length of a fixed uint8 array, or 0
	Nullable bool
}

// srvFunc is one IDL function as seen by the generated server.
type srvFunc struct {
	Name      string
	FID       int
	Oneway    bool
	Args      []srvArg
	Ret       string // IDL return type, or "" for void
	RetNull   bool
	RetStruct bool
}

// isBlob reports whether t is carried as a length prefixed byte sequence.
func isBlob(t string) bool { return t == "string" || t == "binary" }

// known reports whether the server can decode and encode the IDL type t.
func (g *generator) known(t string) bool {
	_, ok := g.sizeOf(t)
	return ok || isBlob(t) || g.p.Structs[t] != nil
}

func (g *generator) srvFunction(x InterfaceDefinitionStatement, fid int) (srvFunc, error) {
	f := srvFunc{Name: x.Name.Value, FID: fid, Oneway: x.Oneway}
	fail := func(format string, args ...interface{}) (srvFunc, error) {
		return f, fmt.Errorf("%s: %s", f.Name, fmt.Sprintf(format, args...))
	}

	for _, arg := range x.Arguments {
		a := srvArg{In: true, Name: goArgName(arg.Name), Nullable: isNullable(arg.Options)}
		var types []string
		for _, t := range arg.Type {
			switch t {
			case "in":
				a.In, a.Out = true, false
			case "inout":
				a.In, a.Out = true, true
			case "out":
				a.In, a.Out = false, true
			default:
				types = append(types, t)
			}
		}
		a.Type = strings.Join(types, " ")
		if arg.ArraySize != "" {
			n, err := strconv.Atoi(arg.ArraySize)
			if err != nil {
				return fail("argument %s: %v", arg.Name, err)
			}
			a.Array = n
		}
		switch {
		case !g.known(a.Type):
			return fail("argument %s: unsupported type %q", arg.Name, a.Type)
		case a.Array != 0 && (a.Type != "uint8" || a.Nullable):
			return fail("argument %s: only non-nullable uint8 arrays are supported", arg.Name)
		case a.Nullable && !isBlob(a.Type):
			return fail("argument %s: nullable %s is not supported", arg.Name, a.Type)
		}
		f.Args = append(f.Args, a)
	}

	if !x.Oneway {
		f.Ret = strings.Join(x.Return.Type, " ")
		if f.Ret == "void" {
			f.Ret = ""
		}
		f.RetNull = isNullable(x.Return.Options)
		f.RetStruct = g.p.Structs[f.Ret] != nil
		switch {
		case f.Ret != "" && !g.known(f.Ret):
			return fail("unsupported return type %q", f.Ret)
		case f.RetNull && !f.RetStruct && f.Ret != "binary":
			return fail("nullable return of %q is not supported", f.Ret)
		}
	}
	return f, nil
}

// goType returns the Go type of a value of IDL type t.
func goType(t string, array int) string {
	switch {
	case array != 0:
		return fmt.Sprintf("[%d]uint8", array)
	case t == "binary":
		return "[]byte"
	}
	return t
}

// signature returns the handler method.
// It takes the in and inout arguments, plus a want_ flag for every nullable out
// argument, and returns the out and inout arguments in IDL order followed by the return value.
func (f srvFunc) signature() string {
	var ps, rs []string
	for _, a := range f.Args {
		switch {
		case a.In:
			ps = append(ps, a.Name+" "+goType(a.Type, a.Array))
		case a.Nullable:
			ps = append(ps, "want_"+a.Name+" bool")
		}
		if a.Out {
			rs = append(rs, goType(a.Type, a.Array))
		}
	}
	if f.Ret != "" {
		t := goType(f.Ret, 0)
		if f.RetNull && f.RetStruct {
			t = "*" + t
		}
		rs = append(rs, t)
	}
	s := fmt.Sprintf("%s(%s)", f.Name, strings.Join(ps, ", "))
	switch len(rs) {
	case 0:
	case 1:
		s += " " + rs[0]
	default:
		s += " (" + strings.Join(rs, ", ") + ")"
	}
	return s
}

// serverGet reads the leaves from the request reader r.
// With define the value is declared instead of assigned; with nullable a string or binary is preceded by a null flag.
type serverGet struct {
	*generator
	define, nullable bool
}

func (e serverGet) scalar(lv, t string) error {
	op, n := "=", ""
	if e.define {
		op = ":="
	}
	if e.nullable {
		n = "n"
	}
	var expr string
	switch t {
	case "string":
		expr = "r." + n + "str()"
	case "binary":
		expr = "r." + n + "bytes()"
	default:
		size, ok := e.sizeOf(t)
		if !ok {
			return fmt.Errorf("unsupported type %q", t)
		}
		expr = fromWire(t, wireInts[size].srvGet, size)
	}
	e.printf("	%s %s %s\n", lv, op, expr)
	return nil
}

func (e serverGet) bytes(lv string, _ int) { e.printf("	r.fill(%s[:])\n", lv) }

// serverPut writes the leaves to the reply writer w.
type serverPut struct{ *generator }

func (e serverPut) scalar(expr, t string) error {
	switch t {
	case "string":
		e.printf("	w.str(%s)\n", expr)
	case "binary":
		e.printf("	w.bytes(%s)\n", expr)
	case "bool":
		e.printf("	w.bool(%s)\n", expr)
	default:
		size, ok := e.sizeOf(t)
		if !ok {
			return fmt.Errorf("unsupported type %q", t)
		}
		e.printf("	%s(%s)\n", wireInts[size].srvPut, toWire(t, expr, size))
	}
	return nil
}

func (e serverPut) bytes(expr string, _ int) { e.printf("	w.raw(%s[:])\n", expr) }

// runServer writes the server code for the IDL file to serverPath.
// Nothing is written when generation fails.
func runServer(filePath, serverPath string) error {
	b, err := ioutil.ReadFile(filePath)
	if err != nil {
		return err
	}
	program := NewParser(NewLexer(string(b))).ParserProgram()
	if program == nil {
		return fmt.Errorf("ParserProgram() returned nil")
	}
	var buf bytes.Buffer
	if err := generateServer(&buf, program); err != nil {
		return err
	}
	return os.WriteFile(serverPath, buf.Bytes(), 0o644)
}

// generateServer writes the Go server code for p to w.
//
// For every interface it emits the k<iface>_service_id and k<iface>_<function>_id
// constants, an <iface>_handler interface and serve_<iface>(h, fid, seq, args, reply),
// which decodes the request arguments (the payload after the 8 byte message header),
// calls h and writes the whole reply message into reply. It returns the reply length,
// which is 0 for a oneway function.
//
// A handler method takes the in and inout arguments in IDL order and returns the out and
// inout arguments in IDL order followed by the return value. A nullable out argument is a
// leading want_<name> bool parameter. A nullable in string or binary is empty or nil when
// absent. uint8[N] is [N]uint8. A @nullable struct result is a pointer and a @nullable
// binary result is nil when null.
//
// The output does not allocate so that TinyGo can run it on a device: string and binary
// arguments alias args and are only valid until the handler returns, and the reply goes
// into the caller's buffer. Only uint8 arrays and nullable string and binary arguments are
// supported; anything else is a generation error.
func generateServer(w io.Writer, p *Program) error {
	g := &generator{w: w, p: p}

	g.printf("// Automatically generated file. DO NOT EDIT.\n")
	g.printf("// Generated by github.com/sago35/go-erpcgen.\n")
	g.printf("\n")
	g.printf("package rtl8720dn\n")
	g.printf("\n")
	g.printf("import (\n")
	g.printf("	\"encoding/binary\"\n")
	g.printf("	\"errors\"\n")
	g.printf("	\"unsafe\"\n")
	g.printf(")\n")
	g.printf("\n")
	g.printf("%s", serverHelpers)

	sid := 1
	for _, stmt := range p.Statements {
		is, ok := stmt.(*InterfaceStatement)
		if !ok || is == nil {
			continue
		}
		if err := g.serverInterface(is, sid); err != nil {
			return fmt.Errorf("%s: %w", is.Name.Value, err)
		}
		sid++
	}
	return nil
}

func (g *generator) serverInterface(is *InterfaceStatement, sid int) error {
	name := is.Name.Value
	funcs := make([]srvFunc, 0, len(is.Interfaces))
	for j, x := range is.Interfaces {
		f, err := g.srvFunction(x, j+1)
		if err != nil {
			return err
		}
		funcs = append(funcs, f)
	}

	g.printf("const (\n")
	g.printf("	k%s_service_id = 0x%02X\n", name, sid)
	for _, f := range funcs {
		g.printf("	k%s_%s_id = 0x%02X\n", name, f.Name, f.FID)
	}
	g.printf(")\n\n")

	g.printf("// %s_handler implements the functions of %s; arguments alias the request until the method returns.\n", name, name)
	g.printf("type %s_handler interface {\n", name)
	for _, f := range funcs {
		g.printf("	%s\n", f.signature())
	}
	g.printf("}\n\n")

	// r is only declared when a function reads arguments, or Go reports it unused.
	var cases bytes.Buffer
	cg := &generator{w: &cases, p: g.p}
	needReader := false
	for _, f := range funcs {
		reads, err := cg.serverCase(name, f)
		if err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
		needReader = needReader || reads
	}

	g.printf("// serve_%s calls h for function fid and writes the reply to seq into reply; it returns the reply length, 0 for oneway.\n", name)
	g.printf("func serve_%s(h %s_handler, fid uint8, seq uint32, args, reply []byte) (int, error) {\n", name, name)
	if needReader {
		g.printf("	r := serverReader{b: args}\n")
	}
	g.printf("	w := newServerWriter(reply, fid, k%s_service_id, seq)\n", name)
	g.printf("	switch fid {\n")
	g.printf("%s", cases.String())
	g.printf("	default:\n")
	g.printf("		return 0, errServerUnknownFunc\n")
	g.printf("	}\n")
	g.printf("	return w.finish()\n")
	g.printf("}\n\n")
	return nil
}

// serverCase emits the dispatcher case of one function: decode the arguments,
// call the handler and encode the reply. It reports whether the case reads the request.
func (g *generator) serverCase(iface string, f srvFunc) (readsArgs bool, err error) {
	g.printf("	case k%s_%s_id:\n", iface, f.Name)

	var call, results []string
	for _, a := range f.Args {
		in := "in_" + a.Name
		switch {
		case a.In:
			readsArgs = true
			// A nullable string or binary starts with a null flag.
			get := serverGet{g, a.Array == 0 && g.p.Structs[a.Type] == nil, a.Nullable}
			if !get.define {
				g.printf("	var %s %s\n", in, goType(a.Type, a.Array))
			}
			size := ""
			if a.Array != 0 {
				size = strconv.Itoa(a.Array)
			}
			if err := g.walk(get, in, a.Type, size, 0); err != nil {
				return false, err
			}
			call = append(call, in)
		case a.Nullable:
			// The request only says whether the device wants the value back.
			readsArgs = true
			g.printf("	want_%s := r.u8() != 1\n", a.Name)
			call = append(call, "want_"+a.Name)
		}
		if a.Out {
			results = append(results, "out_"+a.Name)
		}
	}
	if readsArgs {
		g.printf("	if r.err != nil {\n")
		g.printf("		return 0, r.err\n")
		g.printf("	}\n")
	}
	if f.Ret != "" {
		results = append(results, "ret")
	}
	callExpr := fmt.Sprintf("h.%s(%s)", f.Name, strings.Join(call, ", "))
	if len(results) > 0 {
		callExpr = strings.Join(results, ", ") + " := " + callExpr
	}
	g.printf("	%s\n", callExpr)

	if f.Oneway {
		g.printf("	return 0, nil\n")
		return readsArgs, nil
	}

	put := serverPut{g}
	for _, a := range f.Args {
		if !a.Out {
			continue
		}
		size := ""
		if a.Array != 0 {
			size = strconv.Itoa(a.Array)
		}
		if !a.Nullable {
			if err := g.walk(put, "out_"+a.Name, a.Type, size, 0); err != nil {
				return false, err
			}
			continue
		}
		// The value follows only when the request asked for it.
		cond := "want_" + a.Name
		if a.In {
			cond = "in_" + a.Name + " != nil"
			if a.Type == "string" {
				cond = "in_" + a.Name + ` != ""`
			}
		}
		g.printf("	if %s {\n", cond)
		if err := g.walk(put, "out_"+a.Name, a.Type, size, 0); err != nil {
			return false, err
		}
		g.printf("	}\n")
	}
	switch {
	case f.Ret == "":
	case f.RetNull:
		// A nil binary or struct pointer is a null result.
		g.printf("	w.bool(ret == nil)\n")
		g.printf("	if ret != nil {\n")
		if err := g.walk(put, "ret", f.Ret, "", 0); err != nil {
			return false, err
		}
		g.printf("	}\n")
	default:
		if err := g.walk(put, "ret", f.Ret, "", 0); err != nil {
			return false, err
		}
	}
	return readsArgs, nil
}

package rtl8720dn

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

type calc struct {
	rec      bool // keep copies of the aliased arguments
	s, t     string
	d, n     []byte
	nNil     bool
	notified []uint8
	pinged   []uint8
}

func (c *calc) add(a uint8, b int16, c32 uint32, d bool, e int8) int32 {
	v := int32(a) + int32(b) + int32(c32) + int32(e)
	if d {
		v += 100
	}
	return v
}

func (c *calc) swap(x, y uint16) (uint16, uint16) { return y, x }

func (c *calc) split(v int32) (uint8, uint8, bool) { return uint8(v >> 8), uint8(v), v > 0 }

func (c *calc) kind(k E_KIND) E_KIND { return k + 1 }

func (c *calc) make(p S_PARAM) (S_PARAM, uint8) {
	q := p
	q.Value *= 2
	q.Inner.Addr[0], q.Inner.Addr[1] = p.Inner.Addr[1], p.Inner.Addr[0]
	q.Inner.Ok = !p.Inner.Ok
	return q, uint8(p.Interval)
}

func (c *calc) find(idx uint8) *S_PARAM {
	if idx == 0 {
		return nil
	}
	return &S_PARAM{Interval: uint16(idx) * 256, Kind: 2, Inner: S_INNER{Addr: [2]uint8{idx, idx + 1}, Ok: true}, Value: -int32(idx)}
}

func (c *calc) mac(a [6]uint8) [6]uint8 {
	var b [6]uint8
	for i := range a {
		b[5-i] = a[i]
	}
	return b
}

func (c *calc) name(s string, t string, d []byte, n []byte) uint16 {
	if c.rec {
		c.s, c.t, c.d, c.n = string([]byte(s)), string([]byte(t)), append([]byte(nil), d...), append([]byte(nil), n...)
		c.nNil = n == nil
	}
	return uint16(len(s) + len(t) + len(d) + len(n))
}

func (c *calc) echo(d []byte) []byte { return d }

func (c *calc) peek(want_o bool) ([]byte, uint8) {
	if want_o {
		return []byte{9, 8, 7}, 1
	}
	return nil, 0
}

func (c *calc) blob() []byte { return []byte{1, 2, 3} }

func (c *calc) maybe(idx uint8) []byte {
	if idx == 0 {
		return nil
	}
	return []byte{idx}
}

func (c *calc) greet() string { return "hello" }

func (c *calc) notify(x uint8) {
	if c.rec {
		c.notified = append(c.notified, x)
	}
}

func (c *calc) ping(x uint8) {
	if c.rec {
		c.pinged = append(c.pinged, x)
	}
}

func u32(v uint32) []byte { return binary.LittleEndian.AppendUint32(nil, v) }
func bin(b []byte) []byte { return append(u32(uint32(len(b))), b...) }
func cat(parts ...[]byte) []byte {
	return bytes.Join(parts, nil)
}

// header is the reply header [2, fid, sid, 1, seq].
func header(fid uint8, seq uint32) []byte {
	return cat([]byte{2, fid, krpc_calc_service_id, 1}, u32(seq))
}

func TestRoundTrip(t *testing.T) {
	c := &calc{rec: true}
	r := &rtl8720dn{h: c}

	if got, want := r.add(1, -2, 0x01020304, true, -1), int32(1-2+0x01020304+100-1); got != want {
		t.Errorf("add = %d, want %d", got, want)
	}

	x, y := uint16(1), uint16(0x2345)
	r.swap(&x, &y)
	if x != 0x2345 || y != 1 {
		t.Errorf("swap = %x %x", x, y)
	}

	var hi, lo uint8
	if !r.split(0x1234, &hi, &lo) || hi != 0x12 || lo != 0x34 {
		t.Errorf("split = %x %x", hi, lo)
	}
	if r.split(-1, &hi, &lo) {
		t.Error("split(-1) = true")
	}

	if got := r.kind(E_KIND(1)); got != 2 {
		t.Errorf("kind = %d", got)
	}

	p := S_PARAM{Interval: 0x0105, Kind: 2, Inner: S_INNER{Addr: [2]uint8{1, 2}, Ok: true}, Value: -7}
	var q S_PARAM
	if got := r.make(p, &q); got != 5 {
		t.Errorf("make = %d", got)
	}
	want := S_PARAM{Interval: 0x0105, Kind: 2, Inner: S_INNER{Addr: [2]uint8{2, 1}}, Value: -14}
	if q != want {
		t.Errorf("make out = %+v, want %+v", q, want)
	}

	if got := r.find(0); got != nil {
		t.Errorf("find(0) = %+v", got)
	}
	if got := r.find(5); got == nil || *got != *c.find(5) {
		t.Errorf("find(5) = %+v", got)
	}

	b := make([]byte, 6)
	r.mac([]byte{1, 2, 3, 4, 5, 6}, b)
	if !bytes.Equal(b, []byte{6, 5, 4, 3, 2, 1}) {
		t.Errorf("mac = %v", b)
	}

	if got := r.name("ab", "", []byte{1, 2, 3}, nil); got != 5 {
		t.Errorf("name = %d", got)
	}
	if c.s != "ab" || c.t != "" || !bytes.Equal(c.d, []byte{1, 2, 3}) || !c.nNil {
		t.Errorf("name args = %q %q %v nil=%v", c.s, c.t, c.d, c.nNil)
	}
	if got := r.name("ab", "xyz", nil, []byte{7}); got != 6 {
		t.Errorf("name = %d", got)
	}
	if c.t != "xyz" || c.nNil || !bytes.Equal(c.n, []byte{7}) {
		t.Errorf("name args = %q %v nil=%v", c.t, c.n, c.nNil)
	}

	o := make([]byte, 3)
	r.echo([]byte{4, 5, 6}, o)
	if !bytes.Equal(o, []byte{4, 5, 6}) {
		t.Errorf("echo = %v", o)
	}

	r.notify(3)
	r.ping(4)
	if !bytes.Equal(c.notified, []byte{3}) || !bytes.Equal(c.pinged, []byte{4}) {
		t.Errorf("notified %v pinged %v", c.notified, c.pinged)
	}
	if r.err != nil {
		t.Errorf("server error: %v", r.err)
	}
}

func TestServe_Wire(t *testing.T) {
	c := &calc{}
	tests := []struct {
		name string
		fid  uint8
		args []byte
		want []byte
	}{
		{"scalars", krpc_calc_add_id,
			cat([]byte{1}, []byte{0xFE, 0xFF}, u32(0x01020304), []byte{1}, []byte{0xFF}),
			u32(uint32(1-2+0x01020304+100-1))},
		{"inout", krpc_calc_swap_id, cat([]byte{1, 0}, []byte{2, 0}), []byte{2, 0, 1, 0}},
		{"out then return", krpc_calc_split_id, u32(0x0102), []byte{1, 2, 1}},
		{"enum is int32", krpc_calc_kind_id, u32(1), u32(2)},
		{"struct", krpc_calc_make_id,
			cat([]byte{5, 1}, u32(2), []byte{1, 2, 1}, u32(3)),
			cat([]byte{5, 1}, u32(2), []byte{2, 1, 0}, u32(6), []byte{5})},
		{"null struct", krpc_calc_find_id, []byte{0}, []byte{1}},
		{"struct return", krpc_calc_find_id, []byte{2},
			cat([]byte{0}, []byte{0, 2}, u32(2), []byte{2, 3, 1}, u32(0xFFFFFFFE))},
		{"array", krpc_calc_mac_id, []byte{1, 2, 3, 4, 5, 6}, []byte{6, 5, 4, 3, 2, 1}},
		{"binary in and out", krpc_calc_echo_id, bin([]byte{9, 9}), bin([]byte{9, 9})},
		{"nullable out requested", krpc_calc_peek_id, []byte{0}, cat(bin([]byte{9, 8, 7}), []byte{1})},
		{"nullable out not requested", krpc_calc_peek_id, []byte{1}, []byte{0}},
		{"binary return", krpc_calc_blob_id, nil, bin([]byte{1, 2, 3})},
		{"null binary return", krpc_calc_maybe_id, []byte{0}, []byte{1}},
		{"binary return with null flag", krpc_calc_maybe_id, []byte{4}, cat([]byte{0}, bin([]byte{4}))},
		{"string return", krpc_calc_greet_id, nil, bin([]byte("hello"))},
		{"void", krpc_calc_notify_id, []byte{1}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reply := make([]byte, 64)
			n, err := serve_rpc_calc(c, tt.fid, 0x11223344, tt.args, reply)
			if err != nil {
				t.Fatal(err)
			}
			want := cat(header(tt.fid, 0x11223344), tt.want)
			if !bytes.Equal(reply[:n], want) {
				t.Errorf("reply = % X, want % X", reply[:n], want)
			}
		})
	}
}

func TestServe_Oneway(t *testing.T) {
	c := &calc{rec: true}
	n, err := serve_rpc_calc(c, krpc_calc_ping_id, 1, []byte{7}, make([]byte, 64))
	if n != 0 || err != nil {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if !bytes.Equal(c.pinged, []byte{7}) {
		t.Errorf("pinged %v", c.pinged)
	}
}

func TestServe_Errors(t *testing.T) {
	c := &calc{}
	tests := []struct {
		name  string
		fid   uint8
		args  []byte
		reply int
		want  error
	}{
		{"unknown function", 0x7F, nil, 64, errServerUnknownFunc},
		{"unknown function 0", 0, nil, 64, errServerUnknownFunc},
		{"truncated scalar", krpc_calc_kind_id, []byte{1, 0}, 64, errServerShortArgs},
		{"truncated binary", krpc_calc_echo_id, cat(u32(4), []byte{1, 2}), 64, errServerShortArgs},
		{"binary length overflows", krpc_calc_echo_id, cat(u32(0xFFFFFFFF), []byte{1, 2}), 64, errServerShortArgs},
		{"reply too small for header", krpc_calc_blob_id, nil, 7, errServerReplyFull},
		{"reply too small for result", krpc_calc_blob_id, nil, 8 + 6, errServerReplyFull},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n, err := serve_rpc_calc(c, tt.fid, 1, tt.args, make([]byte, tt.reply))
			if !errors.Is(err, tt.want) || n != 0 {
				t.Errorf("n=%d err=%v, want %v", n, err, tt.want)
			}
		})
	}
}

func TestServe_AllocationFree(t *testing.T) {
	c := &calc{}
	reply := make([]byte, 256)
	tests := []struct {
		name string
		fid  uint8
		args []byte
	}{
		{"scalars", krpc_calc_add_id, cat([]byte{1}, []byte{2, 0}, u32(3), []byte{1}, []byte{4})},
		{"struct", krpc_calc_make_id, cat([]byte{5, 1}, u32(2), []byte{1, 2, 1}, u32(3))},
		{"strings and binaries", krpc_calc_name_id, cat(bin([]byte("ab")), []byte{0}, bin([]byte("xy")), bin([]byte{1}), []byte{0}, bin([]byte{2}))},
		{"array", krpc_calc_mac_id, []byte{1, 2, 3, 4, 5, 6}},
		{"binary", krpc_calc_echo_id, bin([]byte{1, 2, 3})},
		{"oneway", krpc_calc_ping_id, []byte{1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := serve_rpc_calc(c, tt.fid, 1, tt.args, reply); err != nil {
				t.Fatal(err)
			}
			got := testing.AllocsPerRun(100, func() {
				serve_rpc_calc(c, tt.fid, 1, tt.args, reply)
			})
			if got != 0 {
				t.Errorf("allocs = %v, want 0", got)
			}
		})
	}
}

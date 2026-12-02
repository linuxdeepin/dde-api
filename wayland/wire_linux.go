// SPDX-FileCopyrightText: 2026 UnionTech Software Technology Co., Ltd.
//
// SPDX-License-Identifier: GPL-3.0-or-later

package wayland

import (
	"fmt"
	"strings"
	"syscall"
	"unicode/utf8"
)

// Fixed is a signed 24.8 Wayland fixed-point number.
type Fixed int32

func (f Fixed) Float64() float64 { return float64(f) / 256 }

const maxMessage = 4096

var padding [3]byte

type Encoder struct {
	conn *Conn
	data []byte
	fds  []int
	err  error
}

func (e *Encoder) Uint(v uint32) {
	if len(e.data)+4 > maxMessage {
		e.err = fmt.Errorf("Wayland message exceeds %d bytes", maxMessage)
		return
	}
	start := len(e.data)
	e.data = append(e.data, 0, 0, 0, 0)
	order.PutUint32(e.data[start:], v)
}

func (e *Encoder) Int(v int32)   { e.Uint(uint32(v)) }
func (e *Encoder) Fixed(v Fixed) { e.Int(int32(v)) }

func (e *Encoder) String(v string) {
	if len(v) >= maxMessage || !utf8.ValidString(v) || strings.IndexByte(v, 0) >= 0 {
		e.err = fmt.Errorf("invalid Wayland string")
		return
	}
	n := len(v) + 1
	padded := (n + 3) &^ 3
	if len(e.data)+4+padded > maxMessage {
		e.err = fmt.Errorf("Wayland string exceeds message limit")
		return
	}
	e.Uint(uint32(n))
	e.data = append(e.data, v...)
	e.data = append(e.data, 0)
	e.data = append(e.data, padding[:padded-n]...)
}

func (e *Encoder) NullableString(v *string) {
	if v == nil {
		e.Uint(0)
		return
	}
	e.String(*v)
}

func (e *Encoder) Array(v []byte) {
	if len(v) > maxMessage || len(e.data)+4+((len(v)+3)&^3) > maxMessage {
		e.err = fmt.Errorf("Wayland array exceeds message limit")
		return
	}
	e.Uint(uint32(len(v)))
	e.data = append(e.data, v...)
	e.data = append(e.data, padding[:(-len(v))&3]...)
}

func (e *Encoder) Object(v *Object, iface string, nullable bool) {
	if v != nil && !v.dead && v.conn == e.conn && (iface == "" || v.spec.Name == iface) {
		e.Uint(v.id)
	} else if v == nil && nullable {
		e.Uint(0)
	} else {
		e.err = fmt.Errorf("invalid Wayland object argument (%s)", iface)
	}
}

func (e *Encoder) FD(fd int) {
	if fd < 0 {
		e.err = fmt.Errorf("invalid Wayland file descriptor")
		return
	}
	e.fds = append(e.fds, fd)
}

type Decoder struct {
	object       *Object
	data         []byte
	fds          []int
	discard      bool
	destructor   bool
	created      bool
	err          error
	traceMessage *Message
	traceData    []byte
}

func (d *Decoder) take(n uint32) []byte {
	if n > uint32(len(d.data)) || (n+3)&^3 > uint32(len(d.data)) {
		d.err = fmt.Errorf("truncated Wayland argument")
		return nil
	}
	v := d.data[:n]
	d.data = d.data[(n+3)&^3:]
	return v
}

func (d *Decoder) Uint() uint32 {
	v := d.take(4)
	if v == nil {
		return 0
	}
	return order.Uint32(v)
}

func (d *Decoder) Int() int32   { return int32(d.Uint()) }
func (d *Decoder) Fixed() Fixed { return Fixed(d.Int()) }

func (d *Decoder) text(n uint32) string {
	v := d.take(n)
	if len(v) == 0 || v[len(v)-1] != 0 || !utf8.Valid(v[:len(v)-1]) {
		d.err = fmt.Errorf("invalid Wayland string")
		return ""
	}
	s := string(v[:len(v)-1])
	if strings.IndexByte(s, 0) >= 0 {
		d.err = fmt.Errorf("embedded NUL in Wayland string")
	}
	return s
}

func (d *Decoder) String() string { return d.text(d.Uint()) }

func (d *Decoder) NullableString() *string {
	n := d.Uint()
	if n == 0 {
		return nil
	}
	s := d.text(n)
	return &s
}

func (d *Decoder) Array() []byte { return append([]byte(nil), d.take(d.Uint())...) }

func (d *Decoder) Object(iface string, nullable bool) *Object {
	id := d.Uint()
	if id == 0 && nullable {
		return nil
	}
	o := d.object.conn.objects[id]
	if o == nil || (iface != "" && o.spec.Name != iface) {
		d.err = fmt.Errorf("unknown Wayland object %d (%s)", id, iface)
		return nil
	}
	if o.dead {
		return nil
	}
	return o
}

func (d *Decoder) NewID(iface string) *Object {
	id := d.Uint()
	c := d.object.conn
	spec := c.interfaces[iface]
	if o := c.objects[id]; id < serverID || spec == nil || (o != nil && !o.dead) {
		d.err = fmt.Errorf("invalid server-created Wayland object %d (%s)", id, iface)
		return nil
	}
	d.created = true
	return c.add(id, spec, childVersion(d.object.version, spec.Version))
}

// FD transfers ownership of a received descriptor to the event handler.
func (d *Decoder) FD() int {
	c := d.object.conn
	if len(c.fds) == 0 {
		d.err = fmt.Errorf("missing Wayland file descriptor")
		return -1
	}
	fd := c.fds[0]
	c.fds = c.fds[1:]
	d.fds = append(d.fds, fd)
	return fd
}

func (d *Decoder) closeFDs() {
	for _, fd := range d.fds {
		_ = syscall.Close(fd)
	}
	d.fds = nil
}

// Finish validates the message before a listener may consume its arguments.
func (d *Decoder) Finish(hasListener bool) error {
	if d.err == nil && len(d.data) != 0 {
		d.err = fmt.Errorf("trailing bytes in Wayland event")
	}
	if d.err == nil && d.created && (!hasListener || d.discard) {
		// A server-created object may send more events immediately; dropping its ID is unsafe.
		d.err = fmt.Errorf("unhandled Wayland event creating an object")
	}
	if d.err == nil && d.traceMessage != nil {
		d.object.trace("<-", d.traceMessage, d.traceData, d.fds, "")
	}
	if !hasListener || d.discard || d.err != nil {
		d.closeFDs()
	}
	d.fds = nil
	if d.err == nil && d.destructor {
		d.object.destroy()
	}
	return d.err
}

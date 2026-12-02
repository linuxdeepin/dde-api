// SPDX-FileCopyrightText: 2026 UnionTech Software Technology Co., Ltd.
//
// SPDX-License-Identifier: GPL-3.0-or-later

// Package wayland is the transport for generated Go Wayland clients.
package wayland

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"
)

var order binary.ByteOrder = binary.LittleEndian

func init() {
	x := uint16(1)
	if *(*byte)(unsafe.Pointer(&x)) == 0 {
		order = binary.BigEndian
	}
}

const serverID = 0xff000000

var ErrInvalidBinding = errors.New("Wayland bind requires an interface name and nonzero version")

// Interface describes a generated protocol object's requests and events.
type Interface struct {
	Name     string
	Version  uint32
	Requests []Message
	Events   []Event
}

type Event struct {
	Message    Message
	Since      uint32
	FDs        int
	Destructor bool
	Decode     func(*Object, *Decoder) error
}

type Object struct {
	conn        *Conn
	id, version uint32
	spec        *Interface
	dead        bool
	handlers    map[uint16]any
}

func (o *Object) Version() uint32 { return o.version }

func (o *Object) On(opcode uint16, handler any) {
	if o.handlers == nil {
		o.handlers = make(map[uint16]any)
	}
	o.handlers[opcode] = handler
}

func (o *Object) Handler(opcode uint16) any {
	if o.dead {
		return nil
	}
	return o.handlers[opcode]
}

// Conn is owned by one goroutine. Handlers may send requests but must not
// dispatch recursively. Close releases file descriptors not yet delivered.
type Conn struct {
	sock       *net.UnixConn
	objects    map[uint32]*Object
	interfaces map[string]*Interface
	next       uint32
	free       []uint32
	in         []byte
	readAt     int
	fds        []int
	out        []byte
	sendFDs    []int
	debug      bool
	oob        [2048]byte
}

func Dial(ctx context.Context, display *Interface) (*Conn, *Object, error) {
	name := os.Getenv("WAYLAND_DISPLAY")
	if name == "" {
		name = "wayland-0"
	}
	if !filepath.IsAbs(name) {
		dir := os.Getenv("XDG_RUNTIME_DIR")
		if dir == "" {
			return nil, nil, fmt.Errorf("XDG_RUNTIME_DIR is unset")
		}
		name = filepath.Join(dir, name)
	}
	var dialer net.Dialer
	sock, err := dialer.DialContext(ctx, "unix", name)
	if err != nil {
		return nil, nil, err
	}
	c, root := NewConn(sock.(*net.UnixConn), display)
	return c, root, nil
}

// NewConn takes ownership of an already connected socket.
func NewConn(sock *net.UnixConn, display *Interface) (*Conn, *Object) {
	c := &Conn{sock: sock, objects: make(map[uint32]*Object), interfaces: make(map[string]*Interface), next: 2}
	c.debug = clientDebugEnabled(os.Getenv("WAYLAND_DEBUG"))
	root := c.add(1, display, 1)
	return c, root
}

func (c *Conn) SetDeadline(t time.Time) error { return c.sock.SetDeadline(t) }

func (c *Conn) Close() error {
	for _, fd := range c.fds {
		_ = syscall.Close(fd)
	}
	c.fds = nil
	return c.sock.Close()
}

func (c *Conn) Register(specs ...*Interface) {
	for _, spec := range specs {
		c.interfaces[spec.Name] = spec
	}
}

func (c *Conn) add(id uint32, spec *Interface, version uint32) *Object {
	o := &Object{conn: c, id: id, version: version, spec: spec}
	c.objects[id] = o
	return o
}

// DeleteID handles wl_display.delete_id. An ID cannot be reused until the
// server has acknowledged its destruction.
func (c *Conn) DeleteID(id uint32) {
	if o := c.objects[id]; id > 1 && id < serverID && o != nil {
		o.destroy()
		delete(c.objects, id)
		c.free = append(c.free, id)
	}
}

func (o *Object) destroy() {
	o.dead = true
	o.handlers = nil
	if o.id >= serverID {
		delete(o.conn.objects, o.id)
	}
}

// Request is used by generated bindings. A non-empty childName describes an
// XML new_id; version zero inherits the parent's version, capped by the child.
func (o *Object) Request(opcode uint16, since uint32, destructor bool, childName string, version uint32, encode func(*Encoder, uint32)) (*Object, error) {
	if o.dead || o.version < since {
		return nil, fmt.Errorf("%s request %d unavailable on object version %d", o.spec.Name, opcode, o.version)
	}
	c := o.conn
	var id uint32
	var spec *Interface
	if childName != "" {
		spec = c.interfaces[childName]
		if spec == nil {
			return nil, fmt.Errorf("unregistered Wayland interface %q", childName)
		}
		if version == 0 {
			version = childVersion(o.version, spec.Version)
		} else if version > spec.Version {
			return nil, fmt.Errorf("unsupported %s version %d", childName, version)
		}
		if n := len(c.free); n != 0 {
			id = c.free[n-1]
		} else if c.next < serverID {
			id = c.next
		} else {
			return nil, fmt.Errorf("Wayland object IDs exhausted")
		}
	}
	e := Encoder{conn: c, data: append(c.out[:0], 0, 0, 0, 0, 0, 0, 0, 0), fds: c.sendFDs[:0]}
	if encode != nil {
		encode(&e, id)
	}
	c.out, c.sendFDs = e.data, e.fds
	if e.err != nil {
		return nil, e.err
	}
	order.PutUint32(e.data, o.id)
	order.PutUint32(e.data[4:], uint32(len(e.data))<<16|uint32(opcode))
	var n int
	var err error
	if len(e.fds) != 0 {
		var on int
		oob := syscall.UnixRights(e.fds...)
		n, on, err = c.sock.WriteMsgUnix(e.data, oob, nil)
		if err == nil && on != len(oob) {
			err = io.ErrShortWrite
		}
		if err == nil && n < len(e.data) {
			var rest int
			rest, err = c.sock.Write(e.data[n:])
			n += rest
		}
	} else {
		n, err = c.sock.Write(e.data)
	}
	if err != nil || n != len(e.data) {
		_ = c.Close()
		if err == nil {
			err = io.ErrShortWrite
		}
		return nil, err
	}
	if c.debug && int(opcode) < len(o.spec.Requests) {
		o.trace("->", &o.spec.Requests[opcode], e.data[8:], e.fds, childName)
	}
	if destructor {
		o.destroy()
	}
	if spec == nil {
		return nil, nil
	}
	if n := len(c.free); n != 0 {
		c.free = c.free[:n-1]
	} else {
		c.next++
	}
	return c.add(id, spec, version), nil
}

func childVersion(parent, max uint32) uint32 {
	if parent < max {
		return parent
	}
	return max
}

func (c *Conn) receive() error {
	if c.readAt > 0 && cap(c.in)-len(c.in) < maxMessage {
		c.in = append(c.in[:0], c.in[c.readAt:]...)
		c.readAt = 0
	}
	if cap(c.in) == 0 {
		c.in = make([]byte, 0, 2*maxMessage)
	}
	if len(c.in) == cap(c.in) {
		return fmt.Errorf("Wayland message or descriptors out of sequence")
	}
	n, on, flags, _, err := c.sock.ReadMsgUnix(c.in[len(c.in):cap(c.in)], c.oob[:])
	if err != nil {
		return err
	}
	if on != 0 {
		msgs, err := syscall.ParseSocketControlMessage(c.oob[:on])
		if err != nil {
			return err
		}
		for _, msg := range msgs {
			if msg.Header.Level == syscall.SOL_SOCKET && msg.Header.Type == syscall.SCM_RIGHTS {
				fds, err := syscall.ParseUnixRights(&msg)
				if err != nil {
					return err
				}
				c.fds = append(c.fds, fds...)
			}
		}
	}
	if len(c.fds) > 256 {
		return fmt.Errorf("too many pending Wayland file descriptors")
	}
	if flags&syscall.MSG_CTRUNC != 0 {
		return fmt.Errorf("truncated Wayland ancillary data")
	}
	if n == 0 {
		return io.EOF
	}
	c.in = c.in[:len(c.in)+n]
	return nil
}

// Dispatch processes one event. A read or decode error closes the connection.
func (c *Conn) Dispatch() error {
	err := c.dispatch()
	if err != nil {
		_ = c.Close()
	}
	return err
}

func (c *Conn) dispatch() error {
	for len(c.in)-c.readAt < 8 {
		if err := c.receive(); err != nil {
			return err
		}
	}
	id, word := order.Uint32(c.in[c.readAt:]), order.Uint32(c.in[c.readAt+4:])
	size, opcode := int(word>>16), uint16(word)
	if size < 8 || size > maxMessage || size%4 != 0 {
		return fmt.Errorf("invalid Wayland message size %d", size)
	}
	o := c.objects[id]
	if o == nil || int(opcode) >= len(o.spec.Events) || o.spec.Events[opcode].Since > o.version {
		return fmt.Errorf("invalid Wayland event %d on object %d", opcode, id)
	}
	event := &o.spec.Events[opcode]
	for len(c.in)-c.readAt < size || len(c.fds) < event.FDs {
		if err := c.receive(); err != nil {
			return err
		}
	}
	d := Decoder{object: o, data: c.in[c.readAt+8 : c.readAt+size], discard: o.dead, destructor: event.Destructor}
	if c.debug {
		d.traceMessage = &event.Message
		d.traceData = d.data
	}
	if err := event.Decode(o, &d); err != nil {
		d.closeFDs()
		return fmt.Errorf("%s event %d: %w", o.spec.Name, opcode, err)
	}
	c.readAt += size
	if c.readAt == len(c.in) {
		c.in = c.in[:0]
		c.readAt = 0
	}
	return nil
}

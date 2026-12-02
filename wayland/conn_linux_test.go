// SPDX-FileCopyrightText: 2026 UnionTech Software Technology Co., Ltd.
//
// SPDX-License-Identifier: GPL-3.0-or-later

package wayland

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

func testSockets(t *testing.T) [2]*net.UnixConn {
	t.Helper()
	pair, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	var sockets [2]*net.UnixConn
	for i, fd := range pair {
		f := os.NewFile(uintptr(fd), "wayland-socket")
		sock, err := net.FileConn(f)
		_ = f.Close()
		if err != nil {
			t.Fatal(err)
		}
		sockets[i] = sock.(*net.UnixConn)
		t.Cleanup(func() { _ = sock.Close() })
		if err := sock.SetDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	return sockets
}

func TestDispatchQueuedFD(t *testing.T) {
	sockets := testSockets(t)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := w.WriteString("keymap"); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	var data [16]byte
	for i := 0; i < 2; i++ {
		order.PutUint32(data[8*i:], 1)
		order.PutUint32(data[8*i+4:], 8<<16|uint32(i))
	}
	if _, _, err := sockets[1].WriteMsgUnix(data[:1], syscall.UnixRights(int(r.Fd())), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := sockets[1].Write(data[1:]); err != nil {
		t.Fatal(err)
	}
	var payload string
	c, _ := NewConn(sockets[0], &Interface{Name: "test_display", Version: 1, Events: []Event{
		{Since: 1, Decode: func(_ *Object, d *Decoder) error { return d.Finish(false) }},
		{Since: 1, FDs: 1, Decode: func(_ *Object, d *Decoder) error {
			fd := d.FD()
			if err := d.Finish(true); err != nil {
				return err
			}
			file := os.NewFile(uintptr(fd), "keymap")
			defer file.Close()
			flags, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETFD, 0)
			if errno != 0 || flags&syscall.FD_CLOEXEC == 0 {
				return fmt.Errorf("received descriptor is not close-on-exec: flags=%d errno=%v", flags, errno)
			}
			b, err := io.ReadAll(file)
			payload = string(b)
			return err
		}},
	}})
	defer c.Close()
	for i := 0; i < 2; i++ {
		if err := c.Dispatch(); err != nil {
			t.Fatal(err)
		}
	}
	if payload != "keymap" {
		t.Fatalf("received fd contains %q, want keymap", payload)
	}
}

func sendEvent(t *testing.T, socket *net.UnixConn, id uint32, opcode uint16, encode func(*Encoder)) {
	t.Helper()
	e := Encoder{data: make([]byte, 8)}
	if encode != nil {
		encode(&e)
	}
	if e.err != nil {
		t.Fatal(e.err)
	}
	order.PutUint32(e.data, id)
	order.PutUint32(e.data[4:], uint32(len(e.data))<<16|uint32(opcode))
	if _, err := socket.Write(e.data); err != nil {
		t.Fatal(err)
	}
}

func TestEventArraySurvivesNextReceive(t *testing.T) {
	sockets := testSockets(t)
	var got [][]byte
	c, _ := NewConn(sockets[0], &Interface{Name: "test_display", Version: 1, Events: []Event{
		{Since: 1, Decode: func(_ *Object, d *Decoder) error {
			v := d.Array()
			if err := d.Finish(true); err != nil {
				return err
			}
			got = append(got, v)
			return nil
		}},
	}})
	defer c.Close()
	for _, value := range [][]byte{{1, 2, 3}, {4, 5, 6}} {
		sendEvent(t, sockets[1], 1, 0, func(e *Encoder) { e.Array(value) })
		if err := c.Dispatch(); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(got[0], []byte{1, 2, 3}) || !bytes.Equal(got[1], []byte{4, 5, 6}) {
		t.Fatalf("retained arrays changed after next receive: %v", got)
	}
}

func TestDestroyedObjectRejectsRequests(t *testing.T) {
	sockets := testSockets(t)
	spec := &Interface{Name: "test_object", Version: 1, Events: []Event{
		{Since: 1, Destructor: true, Decode: func(o *Object, d *Decoder) error {
			h := o.Handler(0).(func())
			if err := d.Finish(true); err != nil {
				return err
			}
			h()
			return nil
		}},
	}}
	c, root := NewConn(sockets[0], &Interface{Name: "test_display", Version: 1, Events: []Event{
		{Since: 1, Decode: func(_ *Object, d *Decoder) error {
			id := d.Uint()
			if err := d.Finish(true); err != nil {
				return err
			}
			c := d.object.conn
			c.DeleteID(id)
			return nil
		}},
	}})
	defer c.Close()
	c.Register(spec)
	makeObject := func() *Object {
		o, err := root.Request(0, 1, false, spec.Name, 0, func(e *Encoder, id uint32) { e.Uint(id) })
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	ended := makeObject()
	called := false
	ended.On(0, func() {
		called = true
		if _, err := ended.Request(0, 1, false, "", 0, nil); err == nil {
			t.Error("destructor callback was able to send a request on its destroyed object")
		}
	})
	sendEvent(t, sockets[1], ended.id, 0, nil)
	if err := c.Dispatch(); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("destructor callback not delivered")
	}
	live := makeObject()
	for _, id := range []uint32{ended.id, live.id, live.id} {
		sendEvent(t, sockets[1], 1, 0, func(e *Encoder) { e.Uint(id) })
		if err := c.Dispatch(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := live.Request(0, 1, false, "", 0, nil); err == nil {
		t.Fatal("server-deleted object was able to send a request")
	}
	if a, b := makeObject(), makeObject(); a.id != live.id || b.id != ended.id {
		t.Fatalf("deleted IDs were not recycled exactly once: %d, %d", a.id, b.id)
	}
}

func TestUnhandledConstructorEventFailsDispatch(t *testing.T) {
	sockets := testSockets(t)
	c, _ := NewConn(sockets[0], &Interface{Name: "test_display", Version: 1, Events: []Event{
		{Since: 1, Decode: func(_ *Object, d *Decoder) error {
			d.NewID("test_child")
			return d.Finish(false)
		}},
	}})
	defer c.Close()
	c.Register(&Interface{Name: "test_child", Version: 1})
	sendEvent(t, sockets[1], 1, 0, func(e *Encoder) { e.Uint(serverID) })
	if err := c.Dispatch(); err == nil || !strings.Contains(err.Error(), "unhandled Wayland event creating an object") {
		t.Fatalf("dispatch with no constructor listener: %v", err)
	}
}

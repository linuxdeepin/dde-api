// SPDX-FileCopyrightText: 2026 UnionTech Software Technology Co., Ltd.
//
// SPDX-License-Identifier: GPL-3.0-or-later

package core

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"github.com/linuxdeepin/dde-api/wayland"
)

func TestDisplayListenersPreserveBookkeeping(t *testing.T) {
	path := filepath.Join(t.TempDir(), "socket")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	t.Setenv("WAYLAND_DISPLAY", path)

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	d, err := Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	deadline, _ := ctx.Deadline()
	if err := d.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	if err := listener.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	peer, err := listener.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	if err := peer.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}

	var order binary.ByteOrder = binary.LittleEndian
	one := uint16(1)
	if *(*byte)(unsafe.Pointer(&one)) == 0 {
		order = binary.BigEndian
	}
	sendEvent := func(id uint32, opcode uint16, args ...uint32) {
		t.Helper()
		msg := make([]byte, 8+4*len(args))
		order.PutUint32(msg, id)
		order.PutUint32(msg[4:], uint32(len(msg))<<16|uint32(opcode))
		for i, arg := range args {
			order.PutUint32(msg[8+4*i:], arg)
		}
		if _, err := peer.Write(msg); err != nil {
			t.Fatal(err)
		}
	}
	syncID := func() uint32 {
		t.Helper()
		if _, err := d.Sync(); err != nil {
			t.Fatal(err)
		}
		var msg [12]byte
		if _, err := io.ReadFull(peer, msg[:]); err != nil {
			t.Fatal(err)
		}
		return order.Uint32(msg[8:])
	}

	var deleted uint32
	d.OnDeleteId(func(id uint32) { deleted = id })
	id := syncID()
	sendEvent(id, 0, 0) // wl_callback.done
	sendEvent(1, 1, id) // wl_display.delete_id
	for i := 0; i < 2; i++ {
		if err := d.Dispatch(); err != nil {
			t.Fatal(err)
		}
	}
	if deleted != id || syncID() != id {
		t.Fatal("delete_id must reach the listener and recycle the ID")
	}

	var callbackCode uint32
	var callbackMessage string
	d.OnError(func(_ *wayland.Object, code uint32, message string) {
		callbackCode, callbackMessage = code, message
	})
	sendEvent(1, 0, id, 1, 4, order.Uint32([]byte{'b', 'a', 'd', 0})) // wl_display.error
	if err := d.Dispatch(); err == nil || err.Error() != "Wayland protocol error 1: bad" {
		t.Fatalf("Dispatch() = %v, want server protocol error", err)
	}
	if callbackCode != 1 || callbackMessage != "bad" {
		t.Fatalf("error listener received %d %q", callbackCode, callbackMessage)
	}
}

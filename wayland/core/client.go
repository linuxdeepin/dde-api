// SPDX-FileCopyrightText: 2026 UnionTech Software Technology Co., Ltd.
//
// SPDX-License-Identifier: GPL-3.0-or-later

package core

import (
	"context"
	"fmt"

	"github.com/linuxdeepin/dde-api/wayland"
)

type Display struct {
	WlDisplay
	*wayland.Conn
	protocolError error
}

func Connect(ctx context.Context) (*Display, error) {
	conn, root, err := wayland.Dial(ctx, &WlDisplayInterface)
	if err != nil {
		return nil, err
	}
	Register(conn)
	d := &Display{WlDisplay: WlDisplay{root}, Conn: conn}
	d.OnError(nil)
	d.OnDeleteId(nil)
	return d, nil
}

// OnError sets the user listener without replacing protocol error reporting.
func (d *Display) OnError(h func(*wayland.Object, uint32, string)) {
	d.WlDisplay.OnError(func(obj *wayland.Object, code uint32, message string) {
		d.protocolError = fmt.Errorf("Wayland protocol error %d: %s", code, message)
		if h != nil {
			h(obj, code, message)
		}
	})
}

// OnDeleteId sets the user listener without replacing object ID recycling.
func (d *Display) OnDeleteId(h func(uint32)) {
	d.WlDisplay.OnDeleteId(func(id uint32) {
		d.Conn.DeleteID(id)
		if h != nil {
			h(id)
		}
	})
}

func (d *Display) Dispatch() error {
	if d.protocolError != nil {
		return d.protocolError
	}
	if err := d.Conn.Dispatch(); err != nil {
		return err
	}
	return d.protocolError
}

func (d *Display) Roundtrip() error {
	obj, err := d.Sync()
	if err != nil {
		return err
	}
	done := false
	WlCallback{obj}.OnDone(func(uint32) { done = true })
	for !done {
		if err := d.Dispatch(); err != nil {
			return err
		}
	}
	return nil
}

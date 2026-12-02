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
	d.OnError(func(_ *wayland.Object, code uint32, message string) {
		d.protocolError = fmt.Errorf("Wayland protocol error %d: %s", code, message)
	})
	d.OnDeleteId(conn.DeleteID)
	return d, nil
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

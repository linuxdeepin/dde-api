// SPDX-FileCopyrightText: 2026 UnionTech Software Technology Co., Ltd.
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"time"

	wl "github.com/linuxdeepin/dde-api/wayland"
	"github.com/linuxdeepin/dde-api/wayland/core"
)

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func expect(ok bool, what string) {
	if !ok {
		log.Fatalf("unexpected %s", what)
	}
}

func sendFD(send func(int) error) {
	r, w, err := os.Pipe()
	check(err)
	_, err = w.WriteString("from-go")
	check(err)
	check(w.Close())
	check(send(int(r.Fd())))
	check(r.Close())
}

func expectFD(fd int) {
	file := os.NewFile(uintptr(fd), "reply")
	data, err := io.ReadAll(file)
	check(err)
	check(file.Close())
	expect(string(data) == "from-c", "descriptor contents")
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	d, err := core.Connect(ctx)
	check(err)
	defer d.Close()
	deadline, _ := ctx.Deadline()
	check(d.SetDeadline(deadline))
	Register(d.Conn)
	obj, err := d.GetRegistry()
	check(err)
	registry := core.WlRegistry{Object: obj}
	var name, seatName uint32
	registry.OnGlobal(func(n uint32, iface string, version uint32) {
		if iface == DdeGoProbeInterface.Name && version == 2 {
			name = n
		}
		if iface == core.WlSeatInterface.Name && version >= 5 {
			seatName = n
		}
	})
	check(d.Roundtrip())
	expect(name != 0, "registry global event")
	expect(seatName != 0, "seat global event")
	obj, err = registry.Bind(seatName, core.WlSeatInterface.Name, 5)
	check(err)
	seat := core.WlSeat{Object: obj}
	_, err = seat.GetPointer()
	check(err)
	keyboard, err := seat.GetKeyboard()
	check(err)
	_, err = seat.GetTouch()
	check(err)
	var repeat bool
	core.WlKeyboard{Object: keyboard}.OnRepeatInfo(func(rate, delay int32) {
		repeat = rate == 25 && delay == 300
	})
	check(d.Roundtrip())
	expect(repeat, "keyboard repeat_info event")

	obj, err = registry.Bind(name, DdeGoProbeInterface.Name, 2)
	check(err)
	probe := DdeGoProbe{Object: obj}
	child, err := probe.MakeChild()
	check(err)
	expect(child.Version() == 1, "typed request new_id version")
	empty := ""
	flags := uint32(DdeGoProbeFlagsFirst | DdeGoProbeFlagsLast)
	pattern := []byte{0, 7, 255}
	legacyObj, err := registry.Bind(name, DdeGoProbeInterface.Name, 1)
	check(err)
	legacy := DdeGoProbe{Object: legacyObj}
	sendFD(func(fd int) error {
		expect(legacy.SendValues(-123, flags, -320, "布局!", nil, pattern, child, nil, fd) != nil, "v2 request accepted by v1 proxy")
		return nil
	})
	check(legacy.Destroy())
	var values, serverEvents int
	var arrays [][]byte
	var serverChild DdeGoProbeChild
	probe.OnValues(func(signed int32, mask uint32, fixed wl.Fixed, text string, optional *string,
		data []byte, required, maybe *wl.Object, fd int) {
		expectFD(fd)
		expect(signed == -456 && mask == flags && fixed.Float64() == 1.5 && text == "应答!", "event scalar values")
		expect(required == child && bytes.Equal(data, pattern), "event object or array")
		if values == 0 {
			expect(optional == nil && maybe == nil, "null event parameters")
			data[0] = 9
		} else {
			expect(optional != nil && *optional == "" && maybe == child, "present but empty string or object")
		}
		arrays = append(arrays, data)
		values++
	})
	probe.OnChildCreated(func(obj *wl.Object) {
		expect(obj != nil && obj.Version() == 1, "server-created new_id")
		serverChild = DdeGoProbeChild{Object: obj}
		serverChild.OnChildFile(func(fd int) {
			expectFD(fd)
			serverEvents++
		})
	})
	sendFD(func(fd int) error {
		return probe.SendValues(-123, flags, -320, "布局!", nil, pattern, child, nil, fd)
	})
	sendFD(func(fd int) error {
		return probe.SendValues(-123, flags, -320, "布局!", &empty, pattern, child, child, fd)
	})
	check(d.Roundtrip())
	expect(values == 2 && serverEvents == 1 && arrays[0][0] == 9, "ordered callbacks or array ownership")
	sendFD(serverChild.ExchangeFd)
	check(d.Roundtrip())
	expect(serverEvents == 2, "FD-only request or event")
	check(serverChild.Destroy())
	check(DdeGoProbeChild{Object: child}.Destroy())
	expect(DdeGoProbeChild{Object: child}.Destroy() != nil, "second destructor accepted")
	check(probe.Destroy())
	check(d.Roundtrip())
	fmt.Println("libwayland interop: requests, events, all wire argument types, v1/v2 and destruction passed")
}

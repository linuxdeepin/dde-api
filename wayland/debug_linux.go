// SPDX-FileCopyrightText: 2026 UnionTech Software Technology Co., Ltd.
//
// SPDX-License-Identifier: GPL-3.0-or-later

package wayland

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Message holds debug metadata in wire argument order.
type Message struct {
	Name string
	Args []Argument
}

// Argument uses the type names from the Wayland XML schema.
type Argument struct {
	Name      string
	Type      string
	Interface string
}

func clientDebugEnabled(value string) bool {
	for _, token := range strings.Split(value, ",") {
		if token == "1" || token == "client" {
			return true
		}
	}
	return false
}

func (o *Object) trace(direction string, msg *Message, data []byte, fds []int, childInterface string) {
	if msg.Name == "" {
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[wayland] %s %s@%d.%s(", direction, o.spec.Name, o.id, msg.Name)
	d := Decoder{data: data}
	for i, arg := range msg.Args {
		if i != 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%s=", arg.Name)
		switch arg.Type {
		case "int":
			fmt.Fprint(&b, d.Int())
		case "uint":
			fmt.Fprint(&b, d.Uint())
		case "fixed":
			fmt.Fprint(&b, d.Fixed().Float64())
		case "string":
			n := d.Uint()
			if n == 0 {
				b.WriteString("null")
			} else {
				b.WriteString(strconv.Quote(d.text(n)))
			}
		case "array":
			n := d.Uint()
			d.take(n)
			fmt.Fprintf(&b, "array[%d]", n)
		case "object", "new_id":
			id := d.Uint()
			iface := arg.Interface
			if arg.Type == "new_id" {
				b.WriteString("new ")
				if iface == "" {
					iface = childInterface
				}
			} else if found := o.conn.objects[id]; found != nil {
				iface = found.spec.Name
			}
			if id == 0 {
				b.WriteString("null")
			} else {
				fmt.Fprintf(&b, "%s@%d", iface, id)
			}
		case "fd":
			if len(fds) == 0 {
				return
			}
			fmt.Fprintf(&b, "fd %d", fds[0])
			fds = fds[1:]
		default:
			return
		}
	}
	if d.err == nil && len(d.data) == 0 && len(fds) == 0 {
		b.WriteString(")\n")
		_, _ = os.Stderr.WriteString(b.String())
	}
}
